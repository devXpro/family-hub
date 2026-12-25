package gateway

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
)

// The bundle lists each module's own tools/list (every page) and instructions (server/discover; a legacy initialize
// for a module that does not answer it), kept in memory per module version and per person: a module may tailor its
// tool list to who asks (MCP 2026-07-28 lets a server vary it by the authorization, and the bundle's requests carry
// sub = the person), so one person's definitions never reach another person or another family. A key is filled once
// at a time (concurrent requests wait for the one fetch), with the requesting person's identity.
//
// Definitions are kept defsTTL, even for the same version: a module that answered a short list once (while it
// started, or tailored to the person's state then) is asked again. Once they are older, a request still gets them at
// once and the cache asks the module again in the background; while that refresh fails, the old definitions are
// served, and the refresh is tried again after defsFailureTTL. A module the cache has nothing of costs a request at
// most defsTimeout (a module that hangs), once: a failure is kept defsFailureTTL, and the module is left out of the
// requests meanwhile. A new version or commit of a module replaces the person's entry of it, and the cache keeps at
// most defsMaxEntries, dropping the least recently used.

const (
	defsTTL        = 10 * time.Minute
	defsFailureTTL = 30 * time.Second
	defsMaxEntries = 1024
	defsTimeout    = 5 * time.Second
	// The most the bundle takes of one module's definitions, about ten times the largest of today's modules (a
	// tools/list of some 40 KiB in one page, instructions of 2.6 KiB; docs/CONTRACT.md, "The bundle"): a module over
	// them is left out of the bundle, so its definitions cannot grow the hub's memory, once per person.
	defsMaxPages        = 10
	defsMaxBytes        = 512 << 10 // a tools/list over all its pages, and a server/discover answer
	defsMaxInstructions = 32 << 10
)

// defsKey is one cached definition: a module version as one person of one account saw it through one assistant (the
// clt of the requests), as a module may tailor its tools to the assistant too.
type defsKey struct {
	module  core.ModuleID
	version string
	commit  string
	account core.AccountID
	person  core.PersonID
	client  string
}

// holder is who a key belongs to, whatever the version: a new version replaces the holder's entry.
func (k defsKey) holder() defsKey {
	return defsKey{module: k.module, account: k.account, person: k.person, client: k.client}
}

type defsEntry struct {
	key    defsKey
	defs   moduleDefs
	err    error     // a failure, with nothing to serve, kept until until
	until  time.Time // a failure's end; for definitions, when they go stale
	retry  time.Time // definitions whose refresh failed are not refreshed again before
	usedAt *list.Element
}

// defsFetch is a fetch in flight that other requests for its key wait on.
type defsFetch struct {
	done chan struct{}
	defs moduleDefs
	err  error
}

// defsCache is the cache of module definitions.
type defsCache struct {
	now     func() time.Time
	max     int
	timeout time.Duration        // of a fetch: defsTimeout
	warn    func(defsKey, error) // hears that a refresh in the background failed; nil: nobody

	mu       sync.Mutex
	entries  map[defsKey]*defsEntry
	holders  map[defsKey]defsKey // holder -> its one key
	lru      *list.List          // of defsKey, the most recently used first
	inFlight map[defsKey]*defsFetch
}

func newDefsCache(now func() time.Time, maxEntries int) *defsCache {
	return &defsCache{now: now, max: maxEntries, timeout: defsTimeout, entries: map[defsKey]*defsEntry{},
		holders: map[defsKey]defsKey{}, lru: list.New(), inFlight: map[defsKey]*defsFetch{}}
}

// peek returns the definitions kept of k, stale ones too, and never asks the module: a bundle call reads what the
// listing left (rewritesStructured), and nothing of the call path may wait on a module's listing.
func (c *defsCache) peek(k defsKey) (moduleDefs, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	if !ok || e.err != nil {
		return moduleDefs{}, false
	}
	return e.defs, true
}

// get returns the definitions of k, fetching them with fetch when none are kept: a failure is kept for
// defsFailureTTL and returned meanwhile without fetching; definitions older than defsTTL are returned at once and
// fetched again in the background.
func (c *defsCache) get(ctx context.Context, k defsKey, fetch func(context.Context) (moduleDefs, error)) (moduleDefs,
	error) {
	c.mu.Lock()
	now := c.now()
	if e, ok := c.entries[k]; ok {
		switch {
		case e.err == nil:
			c.lru.MoveToFront(e.usedAt)
			if !now.Before(e.until) && !now.Before(e.retry) && c.inFlight[k] == nil {
				f := &defsFetch{done: make(chan struct{})}
				c.inFlight[k] = f
				go c.refresh(ctx, k, f, fetch)
			}
			c.mu.Unlock()
			return e.defs, nil
		case now.Before(e.until):
			c.lru.MoveToFront(e.usedAt)
			c.mu.Unlock()
			return moduleDefs{}, e.err
		}
		c.dropLocked(k)
	}
	f, waiting := c.inFlight[k]
	if !waiting {
		f = &defsFetch{done: make(chan struct{})}
		c.inFlight[k] = f
	}
	c.mu.Unlock()

	if waiting {
		select {
		case <-f.done:
			return f.defs, f.err
		case <-ctx.Done():
			return moduleDefs{}, ctx.Err()
		}
	}
	c.run(ctx, f, fetch)
	c.mu.Lock()
	delete(c.inFlight, k)
	c.putLocked(k, f.defs, f.err)
	c.mu.Unlock()
	close(f.done)
	return f.defs, f.err
}

// run fetches k into f. The fetch is the key's, not the first caller's: a caller that goes away does not fail the
// others.
func (c *defsCache) run(ctx context.Context, f *defsFetch, fetch func(context.Context) (moduleDefs, error)) {
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
	defer cancel()
	f.defs, f.err = fetch(fctx)
}

// refresh fetches k again in the background: new definitions replace the old ones, unless the entry went meanwhile
// (a new version replaced it, or it was dropped); on a failure the old ones stay and are not refreshed again for
// defsFailureTTL.
func (c *defsCache) refresh(ctx context.Context, k defsKey, f *defsFetch, fetch func(context.Context) (moduleDefs,
	error)) {
	c.run(ctx, f, fetch)
	c.mu.Lock()
	delete(c.inFlight, k)
	if e, ok := c.entries[k]; ok && e.err == nil {
		if f.err == nil {
			c.putLocked(k, f.defs, nil)
		} else {
			e.retry = c.now().Add(defsFailureTTL)
		}
	}
	c.mu.Unlock()
	close(f.done)
	if f.err != nil && c.warn != nil {
		c.warn(k, f.err)
	}
}

func (c *defsCache) putLocked(k defsKey, defs moduleDefs, err error) {
	if old, ok := c.holders[k.holder()]; ok {
		c.dropLocked(old)
	}
	e := &defsEntry{key: k, defs: defs, err: err, until: c.now().Add(defsTTL)}
	if err != nil {
		e.until = c.now().Add(defsFailureTTL)
	}
	e.usedAt = c.lru.PushFront(k)
	c.entries[k] = e
	c.holders[k.holder()] = k
	for c.lru.Len() > c.max {
		c.dropLocked(c.lru.Back().Value.(defsKey))
	}
}

func (c *defsCache) dropLocked(k defsKey) {
	e, ok := c.entries[k]
	if !ok {
		return
	}
	c.lru.Remove(e.usedAt)
	delete(c.entries, k)
	if c.holders[k.holder()] == k {
		delete(c.holders, k.holder())
	}
}

// len is the number of entries kept, for tests.
func (c *defsCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// memberDefsKey is the cache key of member m's definitions for person p and assistant client.
func memberDefsKey(m modules.BundleMember, p core.Person, client string) defsKey {
	return defsKey{module: m.Module.ID, version: m.Module.Version, commit: m.Module.Commit, account: p.AccountID,
		person: p.ID, client: client}
}

// memberDefs returns the definitions of member m for person p, asked with client as the assistant.
func (g *Gateway) memberDefs(ctx context.Context, m modules.BundleMember, p core.Person, client,
	requestID string) (moduleDefs, error) {
	k := memberDefsKey(m, p, client)
	return g.defs.get(ctx, k, func(ctx context.Context) (moduleDefs, error) {
		d, err := g.fetchDefs(ctx, moduleRequest{member: m, person: p, client: client, requestID: requestID})
		d.gen = defsGen.Add(1)
		return d, err
	})
}

// defsGen numbers the fetches of module definitions, so that the bundle servers built of them (bundle_views.go) know
// one fetch from the next.
var defsGen atomic.Uint64

// fetchDefs asks module r.member for its instructions and every page of its tools: server/discover first, and, when
// the module does not answer that, a legacy initialize, after which the bundle speaks the legacy era to it. It keeps
// only the tools the manifest declares (the module door would refuse any other), and fails with errDefsTooLarge for
// a module whose tools/list is longer than defsMaxBytes over all its pages or defsMaxPages pages, or whose
// instructions are longer than defsMaxInstructions.
func (g *Gateway) fetchDefs(ctx context.Context, r moduleRequest) (moduleDefs, error) {
	defs := moduleDefs{era: eraCurrent}
	r.era, r.method, r.params, r.limit = eraCurrent, "server/discover", map[string]any{}, defsMaxBytes
	a, err := g.moduleRPC(ctx, r)
	if err != nil {
		return moduleDefs{}, defsError(err)
	}
	if a.result == nil || a.status >= 300 {
		defs.era = eraLegacy
		r.era, r.method = eraLegacy, "initialize"
		r.params = map[string]any{"protocolVersion": eraLegacy, "capabilities": map[string]any{},
			"clientInfo": bundleClientInfo}
		if a, err = g.moduleRPC(ctx, r); err != nil {
			return moduleDefs{}, defsError(err)
		}
		if err := answerError(a); err != nil {
			return moduleDefs{}, fmt.Errorf("initialize: %w", err)
		}
	}
	var info struct {
		Instructions string `json:"instructions"`
	}
	if err := json.Unmarshal(a.result, &info); err != nil {
		return moduleDefs{}, unreadable(r.method, err)
	}
	if len(info.Instructions) > defsMaxInstructions {
		return moduleDefs{}, fmt.Errorf("%s: instructions of %d bytes: %w", r.method, len(info.Instructions),
			errDefsTooLarge)
	}
	defs.instructions = info.Instructions

	declared := make(map[string]bool, len(r.member.Manifest.Tools))
	for _, t := range r.member.Manifest.Tools {
		declared[t.Name] = true
	}
	r.era, r.method = defs.era, "tools/list"
	cursor, left := "", defsMaxBytes
	for range defsMaxPages {
		r.params, r.limit = map[string]any{}, left
		if cursor != "" {
			r.params["cursor"] = cursor
		}
		a, err := g.moduleRPC(ctx, r)
		if err != nil {
			return moduleDefs{}, defsError(err)
		}
		if err := answerError(a); err != nil {
			return moduleDefs{}, fmt.Errorf("tools/list: %w", err)
		}
		if left -= len(a.result); left <= 0 {
			return moduleDefs{}, fmt.Errorf("tools/list: more than %d bytes: %w", defsMaxBytes, errDefsTooLarge)
		}
		var page struct {
			Tools      []moduleTool `json:"tools"`
			NextCursor string       `json:"nextCursor"`
		}
		if err := json.Unmarshal(a.result, &page); err != nil {
			return moduleDefs{}, unreadable("tools/list", err)
		}
		for _, t := range page.Tools {
			if declared[t.Name] {
				defs.tools = append(defs.tools, t)
			}
		}
		if cursor = page.NextCursor; cursor == "" {
			return defs, nil
		}
	}
	return moduleDefs{}, fmt.Errorf("tools/list: more than %d pages: %w", defsMaxPages, errDefsTooLarge)
}

// errDefsTooLarge is a module whose definitions are larger than the bundle takes (fetchDefs).
var errDefsTooLarge = errors.New("the module's definitions are larger than the bundle takes")

// defsError is err of a definitions request, errDefsTooLarge for an answer past its limit.
func defsError(err error) error {
	if errors.Is(err, errAnswerTooLarge) {
		return fmt.Errorf("%w: %w", errDefsTooLarge, err)
	}
	return err
}

// answerError is the failure of an answer that holds no result.
func answerError(a moduleAnswer) error {
	switch {
	case a.rpcErr != nil && a.rpcErr.Code >= -32768 && a.rpcErr.Code <= -32000:
		return fmt.Errorf("JSON-RPC error %d", a.rpcErr.Code) // a code of the protocol, never the module's own words
	case a.rpcErr != nil:
		return errors.New("a JSON-RPC error of the module's own")
	case a.status >= 300:
		return fmt.Errorf("HTTP %d", a.status)
	case a.result == nil:
		return errors.New("no result")
	}
	return nil
}

// warnRefresh logs a refresh of module definitions in the background that failed: the old definitions are served.
func (g *Gateway) warnRefresh(k defsKey, err error) {
	g.warnModule("bundle: a module's definitions could not be fetched again; the ones kept are served", k.module,
		zap.Error(withoutURL(err)))
}

// moduleWarnEvery is how often the bundle logs one warning about one module while it holds: a module that is down
// is met by every request of every person whose bundle has it, and by every refresh.
const moduleWarnEvery = 10 * time.Minute

// moduleWarning is when a warning about a module was last logged, and how many times it was held back since.
type moduleWarning struct {
	at   time.Time
	held int
}

// warnModule logs msg about module at warn, at most once per moduleWarnEvery for the pair; the next line says how
// many it held back meanwhile ("repeated").
func (g *Gateway) warnModule(msg string, module core.ModuleID, fields ...zap.Field) {
	key, now := msg+"|"+string(module), g.deps.Now()
	g.warnedMu.Lock()
	w, seen := g.warned[key]
	if seen && now.Sub(w.at) < moduleWarnEvery {
		w.held++
		g.warned[key] = w
		g.warnedMu.Unlock()
		return
	}
	g.warned[key] = moduleWarning{at: now}
	g.warnedMu.Unlock()
	fields = append([]zap.Field{zap.String("module", string(module))}, fields...)
	if w.held > 0 {
		fields = append(fields, zap.Int("repeated", w.held))
	}
	g.log.Warn(msg, fields...)
}
