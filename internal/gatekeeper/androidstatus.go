package gatekeeper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/auth"

	"github.com/devXpro/family-hub/internal/core"
)

// GoogleStatusURL is Google's attestation status list, the revocation list of Android Key Attestation: the serial
// numbers of attestation certificates Google revoked or suspended, leaked factory keys ("keyboxes") among them. The
// hub fetches it only while it serves an Android app (core.AndroidApp) with app connect on.
const GoogleStatusURL = "https://android.googleapis.com/attestation/status"

// The refresh policy of the status list (docs/SECURITY.md, "App connect"). Google says the list's Cache-Control tells
// how often to fetch it, and that it revokes a leaked key within several days of finding it.
const (
	// statusFloor is the soonest the hub fetches a list again after a good answer, whatever Cache-Control says (no
	// max-age, max-age=0, no-cache): Google's own minutes would not make the hub safer, only busier.
	statusFloor = time.Hour
	// statusCeiling is the latest: a longer max-age would let a day-old revocation wait longer than Google takes to
	// publish one.
	statusCeiling = 24 * time.Hour
	// statusDefault is the wait when the answer has no usable max-age.
	statusDefault = 6 * time.Hour
	// statusRetryFirst and statusRetryCap bound the wait after a failed fetch, doubling from the first to the second,
	// so a hub that never loaded the list tries again soon and an outage of Google's costs few requests.
	statusRetryFirst = 30 * time.Second
	statusRetryCap   = 15 * time.Minute
	// statusStale is the age past which a list that cannot be refreshed is logged as an error, not a warning: two
	// ceilings, so at least one more revocation round of Google's may be missing.
	statusStale = 48 * time.Hour
	// statusTimeout bounds one fetch, statusMaxBytes the list (tens of times what Google serves today).
	statusTimeout  = time.Minute
	statusMaxBytes = 32 << 20
	// refusedLogEvery throttles the log line of an attestation refused because no list has loaded yet.
	refusedLogEvery = time.Minute
)

// AndroidStatusSource is where the hub fetches the status list; the zero value is Google's (GoogleStatusURL). Tests
// point it at a fake server: the hub's tests never call Google.
type AndroidStatusSource struct {
	URL    string
	Client *http.Client
}

// androidStatus keeps Google's status list fresh and answers auth.AndroidAttest.Revoked from it. It fails closed:
// until a list has loaded, every certificate counts as revoked, so Android app connect is refused. A failed refresh
// keeps the last list.
type androidStatus struct {
	url    string
	client *http.Client
	log    *zap.Logger
	now    func() time.Time

	cur        atomic.Pointer[statusSnapshot] // nil until the first list loads
	lastErr    atomic.Pointer[string]         // the last failure, for the refusal's log line
	refusedLog atomic.Int64                   // when a refusal was last logged, in Unix nanoseconds

	// The refresh loop's own.
	etag, lastModified string
	failures           int
	cancel             context.CancelFunc
	done               chan struct{}
}

// statusSnapshot is a loaded list and when the hub last got it, or Google last confirmed it (304).
type statusSnapshot struct {
	list *auth.AndroidStatusList
	at   time.Time
}

func newAndroidStatus(src AndroidStatusSource, log *zap.Logger, clock core.Clock) *androidStatus {
	if src.URL == "" {
		src.URL = GoogleStatusURL
	}
	if src.Client == nil {
		src.Client = &http.Client{Timeout: statusTimeout}
	}
	now := time.Now
	if clock != nil {
		now = clock
	}
	return &androidStatus{url: src.URL, client: src.Client, log: log, now: now}
}

// Revoked is auth.AndroidAttest.Revoked: whether the list names the serial; true for every serial until a list has
// loaded. Safe for concurrent use.
func (a *androidStatus) Revoked(serial string) bool {
	s := a.cur.Load()
	if s == nil {
		a.logRefused()
		return true
	}
	return s.list.Revoked(serial)
}

// logRefused says, at most once a minute, why an Android attestation is refused although its chain may be sound.
func (a *androidStatus) logRefused() {
	now := a.now().UnixNano()
	last := a.refusedLog.Load()
	if now-last < int64(refusedLogEvery) || !a.refusedLog.CompareAndSwap(last, now) {
		return
	}
	reason := "the first fetch has not finished"
	if e := a.lastErr.Load(); e != nil {
		reason = *e
	}
	a.log.Warn("android app connect refused: Google's attestation status list has not loaded yet, so the hub "+
		"cannot tell a revoked attestation key from a good one", zap.String("url", a.url), zap.String("why", reason))
}

// start fetches the list now and then keeps it fresh until stop. It does not wait for the first fetch: the hub
// starts without Google, and Android app connect is refused until the list is in.
func (a *androidStatus) start(context.Context) error {
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel, a.done = cancel, make(chan struct{})
	go func() {
		defer close(a.done)
		for {
			t := time.NewTimer(a.refresh(ctx))
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
	}()
	return nil
}

func (a *androidStatus) stop(ctx context.Context) error {
	a.cancel()
	select {
	case <-a.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// refresh fetches the list once and returns the wait before the next fetch.
func (a *androidStatus) refresh(ctx context.Context) time.Duration {
	wait, err := a.fetch(ctx)
	if err == nil {
		a.failures = 0
		a.lastErr.Store(nil)
		return wait
	}
	if ctx.Err() != nil {
		return 0 // stopping
	}
	msg := err.Error()
	a.lastErr.Store(&msg)
	a.failures++
	retry := statusRetryCap
	if a.failures <= 6 { // 30 s · 2⁵ = 16 min: past the cap anyway
		retry = min(statusRetryFirst<<(a.failures-1), statusRetryCap)
	}
	fields := []zap.Field{zap.String("url", a.url), zap.Error(err), zap.Duration("retry_in", retry)}
	cur := a.cur.Load()
	switch {
	case cur == nil:
		a.log.Warn("Google's attestation status list did not load: Android app connect is refused until it does",
			fields...)
	case a.now().Sub(cur.at) > statusStale:
		a.log.Error("Google's attestation status list could not be refreshed and is stale: revocations Google "+
			"published since are not applied", append(fields, zap.Duration("age", a.now().Sub(cur.at)))...)
	default:
		a.log.Warn("Google's attestation status list could not be refreshed: the last one stays",
			append(fields, zap.Duration("age", a.now().Sub(cur.at)))...)
	}
	return retry
}

// fetch gets the list, conditionally once one is loaded, and stores it.
func (a *androidStatus) fetch(ctx context.Context) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	cur := a.cur.Load()
	if cur != nil && a.etag != "" {
		req.Header.Set("If-None-Match", a.etag)
	}
	if cur != nil && a.lastModified != "" {
		req.Header.Set("If-Modified-Since", a.lastModified)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotModified && cur != nil:
		a.cur.Store(&statusSnapshot{list: cur.list, at: a.now()})
		wait := freshness(resp.Header)
		a.log.Debug("Google's attestation status list is unchanged", zap.Duration("next_in", wait))
		return wait, nil
	case resp.StatusCode != http.StatusOK:
		return 0, fmt.Errorf("the list answered %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, statusMaxBytes+1))
	if err != nil {
		return 0, err
	}
	if len(body) > statusMaxBytes {
		return 0, fmt.Errorf("the list is larger than %d MiB", statusMaxBytes>>20)
	}
	list, err := auth.ParseAndroidStatusList(body)
	if err != nil {
		return 0, err
	}
	a.etag, a.lastModified = resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")
	a.cur.Store(&statusSnapshot{list: list, at: a.now()})
	wait := freshness(resp.Header)
	a.log.Info("Google's attestation status list loaded", zap.Int("entries", list.Len()),
		zap.Duration("next_in", wait))
	return wait, nil
}

// freshness is how long an answer stays fresh by its Cache-Control (max-age less Age), between statusFloor and
// statusCeiling; statusDefault without a max-age.
func freshness(h http.Header) time.Duration {
	maxAge, ok := cacheMaxAge(h.Get("Cache-Control"))
	if !ok {
		return statusDefault
	}
	d := maxAge
	if age, err := strconv.ParseInt(strings.TrimSpace(h.Get("Age")), 10, 64); err == nil && age > 0 {
		d -= time.Duration(min(age, 1<<31)) * time.Second
	}
	return min(max(d, statusFloor), statusCeiling)
}

// cacheMaxAge reads max-age from a Cache-Control value; no-store and no-cache count as 0.
func cacheMaxAge(cc string) (time.Duration, bool) {
	var maxAge time.Duration
	found := false
	for _, dir := range strings.Split(cc, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(dir), "=")
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "no-store", "no-cache":
			return 0, true
		case "max-age":
			s, err := strconv.ParseInt(strings.Trim(strings.TrimSpace(value), `"`), 10, 64)
			if err != nil || s < 0 {
				return 0, false
			}
			maxAge, found = time.Duration(min(s, 1<<31))*time.Second, true
		}
	}
	return maxAge, found
}

// errNoAppleWithAndroid stops the start of a hub that serves an Android app while FH_APP_ATTEST_APP_IDS is none.
var errNoAppleWithAndroid = errors.New("auth: FH_APP_ATTEST_APP_IDS=none cannot go with an Android app " +
	"(FH_APP_ANDROID_CERT_DIGESTS): with Android Key Attestation on, every app connect exchange needs an attestation, " +
	"so the iPhone app, which `none` tells not to attest, could not connect. Leave FH_APP_ATTEST_APP_IDS empty (the " +
	"official iPhone app) or list your iPhone apps")
