package tunnel

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"
)

// MaxTraceBytes caps what the exit check reads of the answer.
const MaxTraceBytes = 4 << 10

var (
	reCountry = regexp.MustCompile(`^[A-Z]{2}$`)
	reColo    = regexp.MustCompile(`^[A-Z0-9]{3,4}$`)
)

// ParseTrace reads the answer of Cloudflare's /cdn-cgi/trace, key=value lines, into a check: ip is the exit address,
// loc the country and colo Cloudflare's data centre. A value that is not what Cloudflare sends is left out; an answer
// without an address is an error.
func ParseTrace(body string) (Check, error) {
	var c Check
	for line := range strings.Lines(body) {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "ip":
			if a, err := netip.ParseAddr(v); err == nil {
				c.ExitIP = a.String()
			}
		case "loc":
			if reCountry.MatchString(v) {
				c.Country = v
			}
		case "colo":
			if reColo.MatchString(v) {
				c.Colo = v
			}
		}
	}
	if c.ExitIP == "" {
		return Check{}, errors.New("the answer names no exit address")
	}
	c.OK = true
	return c, nil
}
