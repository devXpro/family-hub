package httpx

import (
	"net/netip"
	"strings"
	"sync/atomic"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/httpsec"
)

// forwardedFor runs in proxy mode (FH_CLIENT_IP=x-forwarded-for), after PeerGuard. It leaves a request with
// one X-Forwarded-For value: the right-most address of the header's last line, the one the trusted proxy appended
// itself. A proxy that adds a line of its own (HAProxy's option forwardfor) or appends to the client's header (nginx's
// $proxy_add_x_forwarded_for) keeps what the client sent in front of that address, and core.ClientIP reads the first
// line. A last hop that is not an IP address is dropped, so the request counts as the proxy's own. A request from the
// proxy without the header is logged once: every such request shares the proxy's address.
func forwardedFor(trusted []netip.Prefix, log *zap.Logger) gin.HandlerFunc {
	var warned atomic.Bool
	return func(c *gin.Context) {
		h := c.Request.Header
		lines := h.Values("X-Forwarded-For")
		if len(lines) == 0 {
			if c.FullPath() != httpsec.HealthPath && isTrusted(trusted, c.Request.RemoteAddr) && !warned.Swap(true) {
				log.Warn("httpx: the proxy sent a request without X-Forwarded-For; such requests share the proxy's " +
					"address in the rate limits and the audit (docs/INSTALL.md, Proxy mode)")
			}
			return
		}
		hops := strings.Split(lines[len(lines)-1], ",")
		if a, ok := hopAddr(strings.TrimSpace(hops[len(hops)-1])); ok {
			h.Set("X-Forwarded-For", a.String())
			return
		}
		h.Del("X-Forwarded-For")
	}
}

// hopAddr is the address of one X-Forwarded-For hop: an IP address, or one with a port ("203.0.113.7:4000",
// "[2001:db8::7]:4000"), as some proxies write it. An IPv4-mapped address is its IPv4 address.
func hopAddr(s string) (netip.Addr, bool) {
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().WithZone(""), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap().WithZone(""), true
	}
	return netip.Addr{}, false
}

// isTrusted reports whether the TCP peer remote ("host:port") is in trusted.
func isTrusted(trusted []netip.Prefix, remote string) bool {
	ap, err := netip.ParseAddrPort(remote)
	if err != nil {
		return false
	}
	for _, p := range trusted {
		if p.Contains(ap.Addr().Unmap()) {
			return true
		}
	}
	return false
}
