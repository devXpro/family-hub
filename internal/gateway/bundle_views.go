package gateway

import (
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
)

// The bundle's MCP server of a person (its tools under their bundle names, rewritten, and the merged instructions) is
// built once for what it is made of, and kept: the members in their order, each with its version, the name the bundle
// shows it by, its tools' bundle names and the definitions it listed (one fetch of the definitions cache, defsGen).
// While none of that changes, a request of the person's assistant is served by the same server, so no request
// rewrites, merges or measures anything again. Each person's assistant keeps one server (a new one replaces it), and
// the cache keeps at most viewsMaxEntries, dropping the least recently used.

const viewsMaxEntries = 1024

// viewKey is what a person's bundle server is made of, hashed.
type viewKey [sha256.Size]byte

// viewHolder is whose bundle server it is.
type viewHolder struct {
	account core.AccountID
	person  core.PersonID
	client  string
}

// keyOfView is the viewKey of bundle b with the members' definitions listed (nil: not this request).
func keyOfView(b modules.Bundle, listed []*moduleDefs) viewKey {
	h := sha256.New()
	field := func(s string) {
		_ = binary.Write(h, binary.BigEndian, uint64(len(s))) // a hash.Hash never fails
		h.Write([]byte(s))
	}
	for i, m := range b.Members {
		field(string(m.Module.ID))
		field(m.Module.Version)
		field(m.Module.Commit)
		field(m.Name())
		field(m.Description())
		gen := uint64(0)
		if listed[i] != nil {
			gen = listed[i].gen
		}
		_ = binary.Write(h, binary.BigEndian, gen)
		for _, t := range b.Tools {
			if t.Member == i {
				field(t.Tool.Name)
				field(t.Name)
			}
		}
		field("")
	}
	var k viewKey
	h.Sum(k[:0])
	return k
}

type viewEntry struct {
	key    viewKey
	holder viewHolder
	srv    *mcp.Server
	usedAt *list.Element
}

// viewBuild is a build in flight that other requests for its key wait on.
type viewBuild struct {
	done chan struct{}
	srv  *mcp.Server
}

// viewCache keeps the bundle servers. It is safe for concurrent use.
type viewCache struct {
	max int

	mu       sync.Mutex
	entries  map[viewKey]*viewEntry
	holders  map[viewHolder]viewKey
	lru      *list.List // of viewKey, the most recently used first
	inFlight map[viewKey]*viewBuild
}

func newViewCache(maxEntries int) *viewCache {
	return &viewCache{max: maxEntries, entries: map[viewKey]*viewEntry{}, holders: map[viewHolder]viewKey{},
		lru: list.New(), inFlight: map[viewKey]*viewBuild{}}
}

// get returns the server of k, building it with build once when none is kept: requests for k meanwhile wait for that
// one build. A build that panics leaves nothing behind: the requests that waited for it, and later ones, build again.
func (c *viewCache) get(k viewKey, holder viewHolder, build func() *mcp.Server) *mcp.Server {
	c.mu.Lock()
	if e, ok := c.entries[k]; ok {
		c.lru.MoveToFront(e.usedAt)
		c.mu.Unlock()
		return e.srv
	}
	if f, ok := c.inFlight[k]; ok {
		c.mu.Unlock()
		<-f.done
		if f.srv == nil { // the build panicked
			return c.get(k, holder, build)
		}
		return f.srv
	}
	f := &viewBuild{done: make(chan struct{})}
	c.inFlight[k] = f
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.inFlight, k)
		c.mu.Unlock()
		close(f.done)
	}()
	srv := build()
	c.mu.Lock()
	defer c.mu.Unlock()
	f.srv = srv
	if old, ok := c.holders[holder]; ok {
		c.dropLocked(old)
	}
	e := &viewEntry{key: k, holder: holder, srv: srv, usedAt: c.lru.PushFront(k)}
	c.entries[k] = e
	c.holders[holder] = k
	for c.lru.Len() > c.max {
		c.dropLocked(c.lru.Back().Value.(viewKey))
	}
	return srv
}

func (c *viewCache) dropLocked(k viewKey) {
	e, ok := c.entries[k]
	if !ok {
		return
	}
	c.lru.Remove(e.usedAt)
	delete(c.entries, k)
	if c.holders[e.holder] == k {
		delete(c.holders, e.holder)
	}
}

// len is the number of servers kept, for tests.
func (c *viewCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
