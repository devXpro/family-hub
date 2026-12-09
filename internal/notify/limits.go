package notify

import (
	"net"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// The limits of delivery (docs/CONTRACT.md, "Notifications") and of the hub's test pushes (docs/PUSH.md), each a count
// in a sliding window. They live in memory: a restart forgets them.
const (
	limitWindow       = 10 * time.Minute
	limitCallsPerson  = 12  // calls per person per module
	limitAlertsPerson = 30  // alerts per person per module
	limitModule       = 600 // items per module
	limitTests        = 5   // test pushes per person
	// urgentWindow and limitUrgent: urgent alerts per person per module (SR1-22); past them an alert goes as an
	// ordinary (active) one.
	urgentWindow = time.Hour
	limitUrgent  = 10
)

// windows counts events per key in a sliding window of span.
type windows struct {
	mu   sync.Mutex
	m    map[string][]time.Time
	span time.Duration
}

func newWindows(span time.Duration) *windows {
	return &windows{m: map[string][]time.Time{}, span: span}
}

// allow reports whether every key has fewer than its limit of events in the window before now, and if so counts one
// event for each. The keys and limits come in pairs.
func (w *windows) allow(now time.Time, keys []string, limits []int) (bool, time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var wait time.Duration
	for i, k := range keys {
		ts := w.prune(k, now)
		if len(ts) >= limits[i] {
			wait = max(wait, ts[len(ts)-limits[i]].Add(w.span).Sub(now))
		}
	}
	if wait > 0 {
		return false, wait
	}
	for _, k := range keys {
		w.m[k] = append(w.m[k], now)
	}
	return true, 0
}

// prune drops the events of k that left the window; w.mu is held.
func (w *windows) prune(k string, now time.Time) []time.Time {
	ts := w.m[k]
	i := 0
	for i < len(ts) && !ts[i].After(now.Add(-w.span)) {
		i++
	}
	ts = ts[i:]
	if len(ts) == 0 {
		delete(w.m, k)
		return nil
	}
	w.m[k] = ts
	return ts
}

// sweep drops every key without events in the window.
func (w *windows) sweep(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for k := range w.m {
		w.prune(k, now)
	}
}

// The public routes' limits, as the hub's public sub-path of a module's app API (internal/gateway, publicLimits): per
// client address (IPv6 per /64) a GET bucket and a separate POST bucket (writes: POST and DELETE), so a ringing
// device's polling never starves its answer.
const (
	publicGetPerMinute  = 120
	publicGetBurst      = 30
	publicPostPerMinute = 30
	publicPostBurst     = 10
	publicAddressIdle   = time.Minute
	maxPublicAddresses  = 4096
)

type publicLimits struct {
	mu      sync.Mutex
	address map[string]*addressBucket
	pruned  time.Time
}

type addressBucket struct {
	get, post *rate.Limiter
	seen      time.Time
}

func newPublicLimits() *publicLimits { return &publicLimits{address: map[string]*addressBucket{}} }

// allow takes one request of addr at now from its write bucket (write) or its GET bucket, or says how long until
// there is one. With maxPublicAddresses addresses seen in the last minute, a new one takes the place of the one seen
// longest ago.
func (l *publicLimits) allow(addr string, write bool, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.pruned) > publicAddressIdle/4 {
		for k, b := range l.address {
			if now.Sub(b.seen) > publicAddressIdle {
				delete(l.address, k)
			}
		}
		l.pruned = now
	}
	key := addressKey(addr)
	b, ok := l.address[key]
	if !ok {
		if len(l.address) >= maxPublicAddresses {
			l.evictOldest()
		}
		b = &addressBucket{
			get:  rate.NewLimiter(rate.Limit(publicGetPerMinute)/60, publicGetBurst),
			post: rate.NewLimiter(rate.Limit(publicPostPerMinute)/60, publicPostBurst),
		}
		l.address[key] = b
	}
	b.seen = now
	lim := b.get
	if write {
		lim = b.post
	}
	r := lim.ReserveN(now, 1)
	if d := r.DelayFrom(now); d > 0 {
		r.CancelAt(now)
		return false, d
	}
	return true, 0
}

// addressKey is the bucket of a client address: an IPv4 address, or the /64 of an IPv6 one; anything else is cut to
// 64 bytes.
func addressKey(addr string) string {
	ip := net.ParseIP(addr)
	switch {
	case ip == nil:
		return addr[:min(len(addr), 64)]
	case ip.To4() != nil:
		return ip.To4().String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// evictOldest forgets the address seen longest ago (SR1-12): a full table makes room, and never refuses everyone.
// l.mu is held.
func (l *publicLimits) evictOldest() {
	var oldest string
	var at time.Time
	for k, b := range l.address {
		if oldest == "" || b.seen.Before(at) {
			oldest, at = k, b.seen
		}
	}
	delete(l.address, oldest)
}
