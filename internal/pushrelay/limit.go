package pushrelay

import (
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// The relay's limits (docs/PUSH.md, "Limits"): pushes per hour and at once.
const (
	addrPerHour, addrBurst             = 3600, 300 // per client address (an IPv6 address per /64)
	keyPerHour, keyBurst               = 1800, 200 // per hub key
	voipTokenPerHour, voipTokenBurst   = 60, 20    // per device token, VoIP pushes
	alertTokenPerHour, alertTokenBurst = 120, 30   // per device token, alert pushes
)

// buckets is a token bucket per key (a client address, a hub's key, a device token's hash): rate tokens a second up
// to burst, one per push.
type buckets struct {
	rate, burst float64
	now         func() time.Time

	mu    sync.Mutex
	m     map[string]*bucket
	swept time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

func newBuckets(perHour, burst int, now func() time.Time) *buckets {
	return &buckets{rate: float64(perHour) / 3600, burst: float64(burst), now: now, m: map[string]*bucket{}, swept: now()}
}

// take spends one of key's tokens, or says how long until there is one.
func (l *buckets) take(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.swept) > time.Minute { // forget the keys whose bucket is full again
		full := time.Duration(l.burst / l.rate * float64(time.Second))
		for k, b := range l.m {
			if now.Sub(b.at) > full {
				delete(l.m, k)
			}
		}
		l.swept = now
	}
	b := l.m[key]
	if b == nil {
		b = &bucket{tokens: l.burst, at: now}
		l.m[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.at).Seconds()*l.rate)
	b.at = now
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
	}
	b.tokens--
	return true, 0
}

// clientKey is the key of a request's client in the per-address limit. A peer in trusted (the relay's own proxy,
// cloudflared) names the client in CF-Connecting-IP, else in X-Forwarded-For (the right-most hop that is not one of
// trusted); anyone else is their own peer address. An IPv6 client counts by its /64, which one subscriber usually
// holds whole.
func clientKey(r *http.Request, trusted []netip.Prefix) string {
	ip := clientIP(r, trusted)
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip.String()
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
