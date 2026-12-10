package pushrelay

import (
	"crypto/ed25519"
	"math/bits"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// The relay's limits (docs/PUSH.md, "Limits"): pushes per hour, at once, and what a key that is new to the relay
// starts with.
const (
	addrPerHour, addrBurst, addrStart    = 3600, 300, 10 // per client address (an IPv6 address per /64)
	net48PerHour, net48Burst, net48Start = 7200, 600, 20 // per IPv6 /48 as well: one /48 holds 65536 /64s
	keyPerHour, keyBurst                 = 1800, 200     // per hub key, for each push type
	voipTokenPerHour, voipTokenBurst     = 60, 20        // per device token, VoIP pushes
	alertTokenPerHour, alertTokenBurst   = 120, 30       // per device token, alert pushes
	// Per hub key and device token, inside the device token's own bucket: one key spends at most half of a device's
	// budget, so another key cannot keep the device's own hub from it. A reminder rings at most 5 times in 10 minutes
	// (30 an hour), which fits.
	voipPairPerHour, voipPairBurst   = 30, 10
	alertPairPerHour, alertPairBurst = 60, 20

	// maxKeys bounds each table of buckets and verdicts: past it, a key the table does not hold yet is refused (429)
	// until a sweep makes room, while the keys it holds go on as before. A full table of buckets is a few MiB.
	maxKeys = 50_000
	// sweepEvery is how often a table forgets the keys it no longer needs, and so how long a key refused for a full
	// table waits.
	sweepEvery = time.Minute
)

// buckets is a token bucket per key (a client address, a hub's key, a device token's hash): rate tokens a second up
// to burst, one per push. A key new to the table starts with start tokens.
type buckets struct {
	rate, burst, start float64
	max                int
	now                func() time.Time

	mu    sync.Mutex
	m     map[string]*bucket
	swept time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

func newBuckets(perHour, burst, start int, now func() time.Time) *buckets {
	return &buckets{rate: float64(perHour) / 3600, burst: float64(burst), start: float64(start), max: maxKeys, now: now,
		m: map[string]*bucket{}, swept: now()}
}

// take spends one of key's tokens. When there is none, wait says how long until there is one; full says that the
// table holds max other keys and refuses this new one until the next sweep.
func (l *buckets) take(key string) (ok bool, wait time.Duration, full bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.swept) > sweepEvery { // forget the keys whose bucket is full again
		refill := time.Duration(l.burst / l.rate * float64(time.Second))
		for k, b := range l.m {
			if now.Sub(b.at) > refill {
				delete(l.m, k)
			}
		}
		l.swept = now
	}
	b := l.m[key]
	if b == nil {
		if len(l.m) >= l.max {
			return false, sweepEvery, true
		}
		b = &bucket{tokens: l.start, at: now}
		l.m[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.at).Seconds()*l.rate)
	b.at = now
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) / l.rate * float64(time.Second)), false
	}
	b.tokens--
	return true, 0, false
}

// give returns one token spent by take on key, up to the burst. It does nothing for a key the table forgot.
func (l *buckets) give(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b := l.m[key]; b != nil {
		b.tokens = min(l.burst, b.tokens+1)
	}
}

// The bad-token rule: a client address or a hub key more than badMost of whose last badWindow pushes Apple answered
// BadDeviceToken is refused for badBlock. Apple disconnects a provider that sends many such pushes, and the relay's
// connection is every hub's.
const (
	badWindow = 50
	badMost   = 25
	badBlock  = time.Hour
	// badIdle: a key without a push for this long starts its count again.
	badIdle = time.Hour
)

// verdicts counts, per key (a client address, a hub key), which of its last badWindow pushes named a bad device token,
// and blocks a key whose pushes are mostly bad.
type verdicts struct {
	max int
	now func() time.Time

	mu    sync.Mutex
	m     map[string]*verdict
	swept time.Time
}

type verdict struct {
	bad   uint64    // one bit per push, the newest in bit 0: 1 when Apple answered BadDeviceToken
	n     int       // how many of the bits count, at most badWindow
	at    time.Time // the last push
	until time.Time // blocked until then
}

func newVerdicts(now func() time.Time) *verdicts {
	return &verdicts{max: maxKeys, now: now, m: map[string]*verdict{}, swept: now()}
}

// admit says whether key may push: not when it is blocked (wait is how long it still is), nor when it is new to a full
// table (full).
func (v *verdicts) admit(key string) (ok bool, wait time.Duration, full bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	v.sweep(now)
	d := v.m[key]
	switch {
	case d == nil && len(v.m) >= v.max:
		return false, sweepEvery, true
	case d != nil && now.Before(d.until):
		return false, d.until.Sub(now), false
	}
	return true, 0, false
}

// record counts one push of key that Apple answered; bad: with BadDeviceToken. It reports whether that blocked key.
func (v *verdicts) record(key string, bad bool) (blocked bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	v.sweep(now)
	d := v.m[key]
	if d == nil {
		if len(v.m) >= v.max {
			return false // admitted while there was room; it is counted from its next push
		}
		d = &verdict{}
		v.m[key] = d
	}
	d.bad <<= 1
	if bad {
		d.bad |= 1
	}
	d.n = min(d.n+1, badWindow)
	d.at = now
	if d.n == badWindow && bits.OnesCount64(d.bad&(1<<badWindow-1)) > badMost {
		d.until, d.bad, d.n = now.Add(badBlock), 0, 0
		return true
	}
	return false
}

// sweep forgets, once every sweepEvery, the keys that are neither blocked nor pushed within badIdle.
func (v *verdicts) sweep(now time.Time) {
	if now.Sub(v.swept) <= sweepEvery {
		return
	}
	for k, d := range v.m {
		if !now.Before(d.until) && now.Sub(d.at) > badIdle {
			delete(v.m, k)
		}
	}
	v.swept = now
}

// replayKeep is how long the relay remembers a signature it sent a push for: a signed request is good for Skew either
// side of its time, so a signature accepted now cannot be good later than 2 × Skew from now.
const (
	replayKeep = 2 * Skew
	// maxReplays bounds the signatures remembered: past it, pushes are refused (429) until the oldest are forgotten.
	maxReplays = 100_000
)

// replays remembers the signatures of the pushes the relay sent, for at least replayKeep, so that a request sent again
// as it was (by anyone who saw it on the way) is refused. Two generations: a signature lives in cur, then in prev, and
// is forgotten replayKeep to 2 × replayKeep after it came.
type replays struct {
	max int
	now func() time.Time

	mu        sync.Mutex
	cur, prev map[[ed25519.SignatureSize]byte]struct{}
	rotated   time.Time
}

func newReplays(now func() time.Time) *replays {
	return &replays{max: maxReplays, now: now, cur: map[[ed25519.SignatureSize]byte]struct{}{},
		prev: map[[ed25519.SignatureSize]byte]struct{}{}, rotated: now()}
}

func (c *replays) rotate(now time.Time) {
	switch age := now.Sub(c.rotated); {
	case age >= 2*replayKeep:
		c.cur, c.prev, c.rotated = map[[ed25519.SignatureSize]byte]struct{}{}, map[[ed25519.SignatureSize]byte]struct{}{}, now
	case age >= replayKeep:
		c.cur, c.prev, c.rotated = map[[ed25519.SignatureSize]byte]struct{}{}, c.cur, now
	}
}

// seen reports whether sig was claimed before.
func (c *replays) seen(sig [ed25519.SignatureSize]byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rotate(c.now())
	_, inCur := c.cur[sig]
	_, inPrev := c.prev[sig]
	return inCur || inPrev
}

// claim remembers sig: ok unless it was claimed before; full when there is no room left, and sig is not remembered.
func (c *replays) claim(sig [ed25519.SignatureSize]byte) (ok, full bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rotate(c.now())
	_, inCur := c.cur[sig]
	_, inPrev := c.prev[sig]
	switch {
	case inCur || inPrev:
		return false, false
	case len(c.cur)+len(c.prev) >= c.max:
		return false, true
	}
	c.cur[sig] = struct{}{}
	return true, false
}

// clientKey is the key of a request's client in the per-address limit. A peer in trusted (the relay's own proxy,
// cloudflared) names the client in CF-Connecting-IP, else in X-Forwarded-For (the right-most hop that is not one of
// trusted); anyone else is their own peer address. An IPv6 client counts by its /64, which one subscriber usually
// holds whole.
func clientKey(r *http.Request, trusted []netip.Prefix) string {
	addr, _ := addrKeys(clientIP(r, trusted))
	return addr
}

// addrKeys are the keys of a client's address in the per-address limit and, for IPv6, in the per-/48 one ("" for
// IPv4): whoever holds a /48 holds 65536 /64s.
func addrKeys(ip netip.Addr) (addr, net48 string) {
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String(), netip.PrefixFrom(ip, 48).Masked().String()
	}
	return ip.String(), ""
}

func clientIP(r *http.Request, trusted []netip.Prefix) netip.Addr {
	peer := netip.Addr{}
	if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		peer = ap.Addr().Unmap().WithZone("")
	}
	if !inAny(trusted, peer) {
		return peer
	}
	if a, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); err == nil {
		return a.Unmap().WithZone("")
	}
	ip := peer
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return ip
		}
		if a = a.Unmap().WithZone(""); !inAny(trusted, a) {
			return a
		}
		ip = a
	}
	return ip
}

func inAny(prefixes []netip.Prefix, ip netip.Addr) bool {
	for _, p := range prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
