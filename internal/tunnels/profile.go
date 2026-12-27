package tunnels

import (
	"cmp"
	"encoding/base64"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Problem codes of a profile (ParseProfile). A profile with any of the first group is refused; the warnings name what
// the hub dropped from a profile it takes.
const (
	CodeParse              = "conf_parse"               // not a profile: a line that is neither a section nor Key = Value, …
	CodeUnknownKey         = "conf_unknown_key"         // a key the hub does not take (PostUp, Table, FwMark, …)
	CodeDuplicateKey       = "conf_duplicate_key"       // a key that takes one value, set twice
	CodeMissingSection     = "conf_missing_section"     // no [Interface] or no [Peer]
	CodeMissingKey         = "conf_missing_key"         // PrivateKey, Address, PublicKey, Endpoint or AllowedIPs absent
	CodeMultipleInterfaces = "conf_multiple_interfaces" // a second [Interface]
	CodeMultiplePeers      = "conf_multiple_peers"      // a second [Peer]
	CodeNotFullTunnel      = "conf_not_full_tunnel"     // AllowedIPs without 0.0.0.0/0
	CodeBadEndpoint        = "conf_bad_endpoint"        // Endpoint is not host:port of a usable host
	CodeBadAddress         = "conf_bad_address"         // Address is not one usable IPv4 address
	CodeAddressTaken       = "conf_address_taken"       // Address is another tunnel's already
	CodeBadKey             = "conf_bad_key"             // a key that is not base64 of 32 bytes
	CodeBadValue           = "conf_bad_value"           // MTU or PersistentKeepalive out of range

	CodeIPv6Dropped       = "conf_ipv6_dropped"        // warning: IPv6 addresses or prefixes left out
	CodeDNSIgnored        = "conf_dns_ignored"         // warning: the DNS line is not used
	CodeListenPortIgnored = "conf_listen_port_ignored" // warning: the ListenPort line is not used
)

// Limits of a profile.
const (
	MaxProfileBytes = 8 << 10
	minMTU, maxMTU  = 1280, 1500
	maxKeepalive    = 65535
	maxProblems     = 20
	keyBytes        = 32
	fingerprintLen  = 8
)

// Problem is one finding of ParseProfile: the line it is about (0: the profile as a whole) and a short English message
// that never quotes a value of the profile.
type Problem struct {
	Code    string `json:"code"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
	Warning bool   `json:"warning,omitempty"`
}

// Profile is the hub's own reading of a WireGuard profile (a .conf, uploaded or scanned from a QR code): what the
// deployer needs and nothing else. PrivateKey and PresharedKey are secrets: a Profile is stored sealed only and never
// logged or answered, so it prints and marshals as "<redacted>".
type Profile struct {
	PrivateKey   string       // base64 of 32 bytes
	Address      netip.Prefix // the interface's IPv4 address as a /32
	MTU          int          // 0: the deployer's default
	PeerKey      string       // the peer's public key, base64 of 32 bytes
	PresharedKey string       // base64 of 32 bytes; "" for none
	EndpointHost string       // a lower-case host name or an IPv4 literal
	EndpointPort int
	Keepalive    int // seconds; 0: the deployer's default
}

// String keeps a Profile out of logs.
func (Profile) String() string { return "<redacted>" }

// GoString keeps a Profile out of %#v.
func (Profile) GoString() string { return "<redacted>" }

// MarshalJSON keeps a Profile out of JSON, a logger's included.
func (Profile) MarshalJSON() ([]byte, error) { return []byte(`"<redacted>"`), nil }

// Facts are what the hub shows of a profile: public, kept in clear next to the sealed profile.
type Facts struct {
	Address         string
	EndpointHost    string
	EndpointPort    int
	PeerFingerprint string // the first characters of the peer's public key, to compare with the router's
	PresharedKey    bool
	Keepalive       int
	MTU             int
	Warnings        []Problem // the warnings of the upload
}

// FactsOf returns the public facts of p, with the warnings of its upload.
func FactsOf(p Profile, warnings []Problem) Facts {
	return Facts{Address: p.Address.String(), EndpointHost: p.EndpointHost, EndpointPort: p.EndpointPort,
		PeerFingerprint: fingerprint(p.PeerKey), PresharedKey: p.PresharedKey != "", Keepalive: p.Keepalive,
		MTU: p.MTU, Warnings: warnings}
}

// fingerprint is the first characters of a public key, to compare with the router's; never a slice past its end.
func fingerprint(key string) string { return key[:min(len(key), fingerprintLen)] }

// Check reports whether p is a profile the deployer can take: its keys WireGuard keys in canonical standard base64,
// one IPv4 address a tunnel may have as a /32, an endpoint host (an IPv4 literal or a host name) and port, the MTU and
// the keepalive in range. ParseProfile returns no profile that fails it, the store keeps none, and one that fails it
// anyway when it is opened is left out of the desired state (BrokenInvalid).
func (p Profile) Check() error {
	a := p.Address.Addr()
	switch {
	case !validKey(p.PrivateKey) || !validKey(p.PeerKey) || p.PresharedKey != "" && !validKey(p.PresharedKey):
		return errors.New("tunnels: a key of the profile is not a WireGuard key")
	case !p.Address.IsValid() || !a.Is4() || p.Address.Bits() != 32 || inAny(a, unusable) || inAny(a, metadata):
		return errors.New("tunnels: the profile's address is not one IPv4 /32 a tunnel may have")
	case p.EndpointPort < 1 || p.EndpointPort > 65535 || !validHost(p.EndpointHost):
		return errors.New("tunnels: the profile's endpoint is not a host and a port")
	case p.MTU != 0 && (p.MTU < minMTU || p.MTU > maxMTU) || p.Keepalive < 0 || p.Keepalive > maxKeepalive:
		return errors.New("tunnels: the profile's MTU or keepalive is out of range")
	}
	return nil
}

// validKey reports whether s is a WireGuard key as the hub keeps one: 32 bytes, not all zero, in canonical standard
// base64.
func validKey(s string) bool {
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == keyBytes && slices.ContainsFunc(b, func(c byte) bool { return c != 0 }) &&
		base64.StdEncoding.EncodeToString(b) == s
}

// validHost reports whether h is an endpoint host as the hub keeps one: an IPv4 literal a router can have, in its
// canonical form, or a host name (hostName).
func validHost(h string) bool {
	if a, err := netip.ParseAddr(h); err == nil {
		return a.Is4() && !inAny(a, unusable) && a.String() == h
	}
	return hostName(h)
}

// ParseOptions say what a profile may point at.
type ParseOptions struct {
	// PublicEndpoint refuses an Endpoint that is an IPv4 literal outside the public internet. A family's profile has
	// it: its owner must not make the server send to the server's own private networks.
	PublicEndpoint bool
	// PrivateAddress keeps the interface address inside 10/8, 172.16/12, 192.168/16 or 100.64/10. Every profile the hub
	// stores has it, the hub's own too: the server makes the address its own, so an address of the internet would take
	// that address from everything on the server (and the deployer refuses one).
	PrivateAddress bool
	// Reserved are ranges the interface address must not be in: the server's module networks and edge network.
	Reserved []netip.Prefix
	// Taken are the addresses the other tunnels have: an address is one tunnel's only.
	Taken []netip.Addr
}

// The keys the hub takes, lower case → as written in the messages; DNS and ListenPort are taken and ignored. Anything
// else is refused: PostUp and its kind run commands, Table and FwMark change the host's routing, SaveConfig and the
// rest are wg-quick's business.
var (
	interfaceKeys = map[string]string{"privatekey": "PrivateKey", "address": "Address", "mtu": "MTU", "dns": "DNS",
		"listenport": "ListenPort"}
	peerKeys = map[string]string{"publickey": "PublicKey", "presharedkey": "PresharedKey",
		"endpoint": "Endpoint", "allowedips": "AllowedIPs", "persistentkeepalive": "PersistentKeepalive"}
	// listKeys may come on several lines: lists, and the keys the hub ignores.
	listKeys = map[string]bool{"address": true, "dns": true, "allowedips": true, "listenport": true}
)

// keyNamePattern is a key the messages may quote: anything else is "this key".
var keyNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,31}$`)

// ParseProfile reads a WireGuard profile strictly, with its own code (never wg-quick): one [Interface] with
// PrivateKey, Address (IPv4 kept, IPv6 dropped with a warning) and optionally MTU, DNS and ListenPort (both ignored,
// with a warning); one [Peer] with PublicKey, optionally PresharedKey, Endpoint host:port, AllowedIPs including
// 0.0.0.0/0 (a full tunnel) and optionally PersistentKeepalive. Every other key is refused. Section and key names are
// case-insensitive, "#" starts a comment.
//
// ok says whether the profile is taken, and only ok does: problems lists at most maxProblems refusals and one warning
// of each kind and key, so a refusal past the list's end still refuses. A profile that is taken passes Check.
func ParseProfile(text string, o ParseOptions) (prof Profile, problems []Problem, ok bool) {
	p := &parser{o: o, warned: map[string]bool{}}
	if p.read(text) {
		p.finish()
	}
	if !p.refused {
		if err := p.out.Check(); err != nil {
			p.add(CodeParse, 0, "the profile is incomplete") // a guard: every gap is a refusal above already
		}
	}
	slices.SortStableFunc(p.problems, func(a, b Problem) int { return cmp.Compare(a.Line, b.Line) })
	if p.refused {
		return Profile{}, p.problems, false
	}
	return p.out, p.problems, true
}

// section is one section of the profile as read.
type section struct {
	title string         // "Interface" or "Peer"
	line  int            // its header
	seen  map[string]int // lower-case key -> the line it was first set on
}

type parser struct {
	o        ParseOptions
	problems []Problem
	refused  bool            // a refusal was found, listed or not
	listed   int             // the refusals listed
	warned   map[string]bool // the warnings listed, by kind and key
	out      Profile

	iface, peer   *section
	cur           *section
	ignoring      bool // inside a section that was refused: its keys are skipped
	ifaces, peers int

	addrs      []netip.Addr // the IPv4 addresses of Address
	addrLine   int
	addrBad    bool // an Address entry did not parse: reported already
	allowedAll bool // AllowedIPs holds 0.0.0.0/0
	allowedAt  int  // the last AllowedIPs line
	allowedBad bool
}

// add refuses the profile, and lists the refusal while fewer than maxProblems are.
func (p *parser) add(code string, line int, msg string) {
	p.refused = true
	if p.listed < maxProblems {
		p.listed++
		p.problems = append(p.problems, Problem{Code: code, Line: line, Message: msg})
	}
}

// warn lists a warning of code about key once, at its first line: a profile of many such lines has one.
func (p *parser) warn(code, key string, line int, msg string) {
	if !p.warned[code+"|"+key] {
		p.warned[code+"|"+key] = true
		p.problems = append(p.problems, Problem{Code: code, Line: line, Message: msg, Warning: true})
	}
}

// read goes through the lines; false means the text is no profile at all.
func (p *parser) read(text string) bool {
	switch {
	case len(text) > MaxProfileBytes:
		p.add(CodeParse, 0, "the profile is larger than 8 KiB")
		return false
	case !utf8.ValidString(text) || strings.ContainsRune(text, 0):
		p.add(CodeParse, 0, "the profile is not text")
		return false
	}
	text = strings.TrimPrefix(text, "\xef\xbb\xbf") // the byte order mark an editor may write first
	for i, raw := range strings.Split(text, "\n") {
		line := raw
		if j := strings.IndexByte(line, '#'); j >= 0 {
			line = line[:j]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n := i + 1
		if strings.HasPrefix(line, "[") {
			p.header(n, line)
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		switch {
		case !ok:
			p.add(CodeParse, n, "a line must be a section such as [Peer] or Key = Value")
		case p.ignoring:
		case p.cur == nil:
			p.add(CodeParse, n, "Key = Value before the first section")
		default:
			p.key(n, strings.TrimSpace(key), strings.TrimSpace(value))
		}
	}
	return true
}

// header starts a section.
func (p *parser) header(n int, line string) {
	p.cur, p.ignoring = nil, true
	if !strings.HasSuffix(line, "]") {
		p.add(CodeParse, n, "a section header must end with ]")
		return
	}
	switch strings.ToLower(strings.TrimSpace(line[1 : len(line)-1])) {
	case "interface":
		p.ifaces++
		if p.ifaces > 1 {
			p.add(CodeMultipleInterfaces, n, "a profile has one [Interface] section")
			return
		}
		p.iface = &section{title: "Interface", line: n, seen: map[string]int{}}
		p.cur = p.iface
	case "peer":
		p.peers++
		if p.peers > 1 {
			p.add(CodeMultiplePeers, n, "a profile has one [Peer] section: the tunnel goes to one router")
			return
		}
		p.peer = &section{title: "Peer", line: n, seen: map[string]int{}}
		p.cur = p.peer
	default:
		p.add(CodeParse, n, "unknown section: a profile has [Interface] and [Peer] only")
		return
	}
	p.ignoring = false
}

// key takes one Key = Value of the current section.
func (p *parser) key(n int, key, value string) {
	lk := strings.ToLower(key)
	allowed, only := interfaceKeys, "PrivateKey, Address, MTU, DNS and ListenPort"
	if p.cur == p.peer {
		allowed, only = peerKeys, "PublicKey, PresharedKey, Endpoint, AllowedIPs and PersistentKeepalive"
	}
	name, ok := allowed[lk]
	if !ok {
		p.add(CodeUnknownKey, n, keyName(key)+" is not allowed in ["+p.cur.title+"]: only "+only)
		return
	}
	first, dup := p.cur.seen[lk]
	if dup && !listKeys[lk] {
		p.add(CodeDuplicateKey, n, name+" is set twice (first on line "+strconv.Itoa(first)+")")
		return
	}
	if !dup {
		p.cur.seen[lk] = n
	}
	switch lk {
	case "privatekey":
		p.out.PrivateKey = p.wgKey(n, name, value)
	case "publickey":
		p.out.PeerKey = p.wgKey(n, name, value)
	case "presharedkey":
		p.out.PresharedKey = p.wgKey(n, name, value)
	case "address":
		p.address(n, value)
	case "mtu":
		p.out.MTU = p.number(n, value, minMTU, maxMTU, "MTU must be a number from 1280 to 1500")
	case "dns":
		p.warn(CodeDNSIgnored, lk, n, "DNS is not used: the services keep the server's resolvers; a query to a public "+
			"one goes through the tunnel, one to the server's own network directly")
	case "listenport":
		p.warn(CodeListenPortIgnored, lk, n, "ListenPort is not used: the server's end of the tunnel picks its own port")
	case "endpoint":
		p.endpoint(n, value)
	case "allowedips":
		p.allowedIPs(n, value)
	case "persistentkeepalive":
		if strings.EqualFold(value, "off") {
			p.out.Keepalive = 0
			return
		}
		p.out.Keepalive = p.number(n, value, 0, maxKeepalive, "PersistentKeepalive must be off or a number of seconds "+
			"from 0 to 65535")
	}
}

// keyName is key as a message may quote it.
func keyName(key string) string {
	if keyNamePattern.MatchString(key) {
		return key
	}
	return "this key"
}

// wgKey checks a WireGuard key: standard base64 of 32 bytes that are not all zero.
func (p *parser) wgKey(n int, name, value string) string {
	if !validKey(value) {
		p.add(CodeBadKey, n, name+" must be a WireGuard key: base64 of 32 bytes")
		return ""
	}
	return value
}

func (p *parser) number(n int, value string, lo, hi int, msg string) int {
	v, err := strconv.Atoi(value)
	if err != nil || v < lo || v > hi {
		p.add(CodeBadValue, n, msg)
		return 0
	}
	return v
}

// prefix parses one entry of Address or AllowedIPs: a prefix, or an address alone (all its bits).
func prefix(s string) (netip.Prefix, bool) {
	if pf, err := netip.ParsePrefix(s); err == nil {
		return pf, true
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(a, a.BitLen()), true
}

func (p *parser) address(n int, value string) {
	p.addrLine = n
	dropped := false
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		pf, ok := prefix(item)
		switch {
		case !ok:
			p.addrBad = true
			p.add(CodeBadAddress, n, "Address must hold IP addresses, each with an optional /prefix")
		case !pf.Addr().Is4():
			dropped = true
		default:
			p.addrs = append(p.addrs, pf.Addr())
		}
	}
	if dropped {
		p.warn(CodeIPv6Dropped, "address", n, "the IPv6 address is left out: the services reach the tunnel over IPv4 only")
	}
}

func (p *parser) allowedIPs(n int, value string) {
	p.allowedAt = n
	dropped := false
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		pf, ok := prefix(item)
		switch {
		case !ok:
			p.allowedBad = true
			p.add(CodeParse, n, "AllowedIPs must be a list of IP prefixes such as 0.0.0.0/0")
		case !pf.Addr().Is4():
			dropped = true
		case pf.Masked() == netip.PrefixFrom(netip.IPv4Unspecified(), 0):
			p.allowedAll = true
		}
	}
	if dropped {
		p.warn(CodeIPv6Dropped, "allowedips", n, "the IPv6 prefixes of AllowedIPs are left out: the tunnel carries IPv4 only")
	}
}

// Special IPv4 ranges. An interface address must be in none of unusable, nor a cloud's metadata service (metadata,
// inside private: the deployer refuses it too); a family's Endpoint literal in none of private either (the server's
// own networks and the ones around it).
var (
	unusable = prefixes("0.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "224.0.0.0/4", "240.0.0.0/4")
	private  = prefixes("10.0.0.0/8", "100.64.0.0/10", "172.16.0.0/12", "192.168.0.0/16")
	metadata = prefixes("100.100.100.200/32")
)

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, s := range list {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

func inAny(a netip.Addr, list []netip.Prefix) bool {
	return slices.ContainsFunc(list, func(pf netip.Prefix) bool { return pf.Contains(a) })
}

// hostLabel is one label of a host name.
var hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func (p *parser) endpoint(n int, value string) {
	if strings.HasPrefix(value, "[") {
		p.add(CodeBadEndpoint, n, "Endpoint must be a host name or an IPv4 address: an IPv6 endpoint is not supported")
		return
	}
	host, port, err := net.SplitHostPort(value)
	if err != nil || host == "" {
		p.add(CodeBadEndpoint, n, "Endpoint must be host:port")
		return
	}
	num, err := strconv.Atoi(port)
	if err != nil || num < 1 || num > 65535 {
		p.add(CodeBadEndpoint, n, "the port of Endpoint must be a number from 1 to 65535")
		return
	}
	if a, err := netip.ParseAddr(host); err == nil {
		switch {
		case !a.Is4():
			p.add(CodeBadEndpoint, n, "Endpoint must be a host name or an IPv4 address: an IPv6 endpoint is not supported")
		case inAny(a, unusable):
			p.add(CodeBadEndpoint, n, "the address of Endpoint is not one a router can have")
		case p.o.PublicEndpoint && inAny(a, private):
			p.add(CodeBadEndpoint, n, "the address of Endpoint must be on the public internet")
		default:
			p.out.EndpointHost, p.out.EndpointPort = a.String(), num
		}
		return
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if !hostName(host) {
		p.add(CodeBadEndpoint, n, "the host of Endpoint must be a name on the internet, such as vpn.example.net")
		return
	}
	p.out.EndpointHost, p.out.EndpointPort = host, num
}

// hostName reports whether h is a lower-case DNS name of at least two labels on the internet: not a numeric name an
// address parser could read, not localhost or a name of the local network.
func hostName(h string) bool {
	if len(h) > 253 || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".lan") || strings.HasSuffix(h, ".home.arpa") {
		return false
	}
	labels := strings.Split(h, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if !hostLabel.MatchString(l) {
			return false
		}
	}
	_, err := strconv.Atoi(labels[len(labels)-1])
	return err != nil
}

// finish checks what must be there and the address.
func (p *parser) finish() {
	if p.iface == nil {
		p.add(CodeMissingSection, 0, "the profile has no [Interface] section")
	} else {
		p.require(p.iface, "privatekey", "[Interface] needs PrivateKey")
		if p.require(p.iface, "address", "[Interface] needs Address") && !p.addrBad {
			p.checkAddress()
		}
	}
	if p.peer == nil {
		p.add(CodeMissingSection, 0, "the profile has no [Peer] section")
		return
	}
	p.require(p.peer, "publickey", "[Peer] needs PublicKey")
	p.require(p.peer, "endpoint", "[Peer] needs Endpoint: the server dials the router")
	if p.require(p.peer, "allowedips", "[Peer] needs AllowedIPs = 0.0.0.0/0") && !p.allowedBad && !p.allowedAll {
		p.add(CodeNotFullTunnel, p.allowedAt, "AllowedIPs must include 0.0.0.0/0: only a full tunnel is supported")
	}
}

// require reports whether key was set in s, and adds a missing-key problem at s's header when it was not.
func (p *parser) require(s *section, key, msg string) bool {
	if _, ok := s.seen[key]; ok {
		return true
	}
	p.add(CodeMissingKey, s.line, msg)
	return false
}

func (p *parser) checkAddress() {
	switch {
	case len(p.addrs) == 0:
		p.add(CodeBadAddress, p.addrLine, "Address has no IPv4 address: the services are IPv4 only")
	case len(p.addrs) > 1:
		p.add(CodeBadAddress, p.addrLine, "Address has more than one IPv4 address: the tunnel takes one")
	case inAny(p.addrs[0], unusable):
		p.add(CodeBadAddress, p.addrLine, "Address must be a unicast address outside loopback, link-local and multicast")
	case inAny(p.addrs[0], metadata):
		p.add(CodeBadAddress, p.addrLine, "Address must not be a cloud's metadata service")
	case p.o.PrivateAddress && !inAny(p.addrs[0], private):
		p.add(CodeBadAddress, p.addrLine, "Address must be a private address: in 10.0.0.0/8, 172.16.0.0/12, "+
			"192.168.0.0/16 or 100.64.0.0/10")
	case inAny(p.addrs[0], p.o.Reserved):
		p.add(CodeBadAddress, p.addrLine, "Address is inside the server's own networks")
	case slices.Contains(p.o.Taken, p.addrs[0]):
		p.add(CodeAddressTaken, p.addrLine, "Address is another tunnel's on this server: give this one its own")
	default:
		p.out.Address = netip.PrefixFrom(p.addrs[0], 32)
	}
}
