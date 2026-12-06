package build

// registry reads the configs of base images straight from their registries, anonymously and over https only, to
// find ONBUILD triggers. buildx's imagetools cannot: it decodes configs as OCI image
// configs, which have no OnBuild field, so it shows none where the raw config has some.
//
// The deployer runs outside the module pool's firewall, so the client dials public addresses only: a FROM line, a
// redirect or a token realm cannot point it at the host, the LAN, the module pool or a metadata endpoint.

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

const (
	maxManifestBytes = 4 << 20
	maxConfigBytes   = 8 << 20
	maxTokenBytes    = 64 << 10
	maxPlatforms     = 64
	maxKnown         = 256
	requestTimeout   = 30 * time.Second
)

const (
	typeOCIIndex     = "application/vnd.oci.image.index.v1+json"
	typeDockerList   = "application/vnd.docker.distribution.manifest.list.v2+json"
	typeOCIManifest  = "application/vnd.oci.image.manifest.v1+json"
	typeDockerImage  = "application/vnd.docker.distribution.manifest.v2+json"
	acceptManifests  = typeOCIIndex + ", " + typeDockerList + ", " + typeOCIManifest + ", " + typeDockerImage
	dockerHub        = "docker.io"
	dockerHubAPIHost = "registry-1.docker.io"
)

var (
	reDigest  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	reRepo    = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)
	reTag     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	reDomain  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?(:[0-9]{1,5})?$`)
	nonPublic = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("64:ff9b::/96"), // NAT64 holds any IPv4 address
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2002::/16"), // 6to4 holds any IPv4 address
	}
)

// publicAddr reports whether the client may dial ip: a global unicast address that is not private, shared or
// reserved.
func publicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	return !slices.ContainsFunc(nonPublic, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// imageRef is a base image as Docker normalizes it.
type imageRef struct {
	domain string // as written, docker.io for none
	repo   string // library/ added on Docker Hub
	ref    string // a tag or a digest
	digest bool
}

// host is where the registry's API answers.
func (r imageRef) host() string {
	if r.domain == dockerHub {
		return dockerHubAPIHost
	}
	return r.domain
}

// parseImageRef reads a FROM image the way Docker does: docker.io/library/ for a bare name, the tag latest for none,
// and the digest over the tag.
func parseImageRef(s string) (imageRef, error) {
	name, digest, hasDigest := strings.Cut(s, "@")
	if hasDigest && !reDigest.MatchString(digest) {
		return imageRef{}, fmt.Errorf("%q: only sha256 digests are read", s)
	}
	r := imageRef{domain: dockerHub, repo: name}
	if first, rest, ok := strings.Cut(name, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		if !reDomain.MatchString(first) {
			return imageRef{}, fmt.Errorf("%q: a bad registry", s)
		}
		r.domain, r.repo = strings.ToLower(first), rest
	}
	if r.domain == "index.docker.io" {
		r.domain = dockerHub
	}
	tag := ""
	if i := strings.LastIndexByte(r.repo, ':'); i >= 0 {
		r.repo, tag = r.repo[:i], r.repo[i+1:]
		if !reTag.MatchString(tag) {
			return imageRef{}, fmt.Errorf("%q: a bad tag", s)
		}
	}
	if r.domain == dockerHub && !strings.Contains(r.repo, "/") {
		r.repo = "library/" + r.repo
	}
	if !reRepo.MatchString(r.repo) {
		return imageRef{}, fmt.Errorf("%q: a bad repository name", s)
	}
	switch {
	case hasDigest:
		r.ref, r.digest = digest, true
	case tag != "":
		r.ref = tag
	default:
		r.ref = "latest"
	}
	return r, nil
}

// registry is the client, shared by all builds; it remembers what it found per manifest digest, which never changes.
type registry struct {
	client *http.Client

	mu    sync.Mutex
	known map[string][]string // the digest of a checked manifest or index -> its triggers
}

// newRegistry returns a client that dials only the addresses allow accepts; roots are the CAs it trusts, the
// system's when nil.
func newRegistry(allow func(netip.Addr) bool, roots *x509.CertPool) *registry {
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            guardedDialer(func(ap netip.AddrPort) bool { return allow(ap.Addr()) }),
		ForceAttemptHTTP2:      true,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  20 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		IdleConnTimeout:        30 * time.Second,
	}
	return &registry{
		client: &http.Client{Transport: transport, Timeout: requestTimeout, CheckRedirect: httpsOnly},
		known:  map[string][]string{},
	}
}

// guardedDialer dials only what allow accepts, checked on the address actually dialed, after DNS: a name that
// resolves to a private address is refused like the address itself.
func guardedDialer(allow func(netip.AddrPort) bool) func(ctx context.Context, network, address string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !allow(ap) {
			return fmt.Errorf("refused to dial %s: not a public address", address)
		}
		return nil
	}}
	return d.DialContext
}

func httpsOnly(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("a redirect to %s, which is not https", req.URL.Redacted())
	}
	return nil
}

// OnBuild returns the ONBUILD triggers of image, a line per platform that has some. Every platform of an index is
// read, since a FROM may pick any of them.
func (r *registry) OnBuild(ctx context.Context, image string) ([]string, error) {
	ref, err := parseImageRef(image)
	if err != nil {
		return nil, err
	}
	p := &pull{r: r, ref: ref}
	body, mediaType, err := p.manifest(ctx, ref.ref)
	if err != nil {
		return nil, err
	}
	digest := digestOf(body)
	if ref.digest && digest != ref.ref {
		return nil, fmt.Errorf("the registry answered another manifest than %s", ref.ref)
	}
	if triggers, ok := r.lookup(digest); ok {
		return triggers, nil
	}
	var triggers []string
	switch mediaType {
	case typeOCIIndex, typeDockerList:
		var index struct {
			Manifests []struct {
				MediaType string `json:"mediaType"`
				Digest    string `json:"digest"`
				Platform  *struct {
					OS           string `json:"os"`
					Architecture string `json:"architecture"`
					Variant      string `json:"variant"`
				} `json:"platform"`
			} `json:"manifests"`
		}
		if err := json.Unmarshal(body, &index); err != nil {
			return nil, fmt.Errorf("the index: %w", err)
		}
		if len(index.Manifests) > maxPlatforms {
			return nil, fmt.Errorf("the index lists %d manifests, more than %d", len(index.Manifests), maxPlatforms)
		}
		for _, m := range index.Manifests {
			if m.Platform != nil && m.Platform.OS == "unknown" {
				continue // an attestation, never a base
			}
			if m.MediaType != typeOCIManifest && m.MediaType != typeDockerImage {
				return nil, fmt.Errorf("the index lists a %q, which the deployer does not read", m.MediaType)
			}
			platform := "an unnamed platform"
			if m.Platform != nil {
				platform = strings.TrimSuffix(m.Platform.OS+"/"+m.Platform.Architecture+"/"+m.Platform.Variant, "/")
			}
			t, err := p.platform(ctx, m.Digest, m.MediaType)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", platform, err)
			}
			if len(t) > 0 {
				triggers = append(triggers, platform+": "+describe(t))
			}
		}
	case typeOCIManifest, typeDockerImage:
		t, err := p.config(ctx, body)
		if err != nil {
			return nil, err
		}
		if len(t) > 0 {
			triggers = append(triggers, describe(t))
		}
	}
	r.remember(digest, triggers)
	return triggers, nil
}

func (r *registry) lookup(digest string) ([]string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.known[digest]
	return t, ok
}

func (r *registry) remember(digest string, triggers []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.known) >= maxKnown {
		clear(r.known)
	}
	r.known[digest] = triggers
}

// pull is the reading of one image: its repository and the pull token it got.
type pull struct {
	r     *registry
	ref   imageRef
	token string
}

// platform reads the triggers of one platform's manifest, which must be the one its digest names.
func (p *pull) platform(ctx context.Context, digest, mediaType string) ([]string, error) {
	if !reDigest.MatchString(digest) {
		return nil, fmt.Errorf("a manifest digest %q", digest)
	}
	body, got, err := p.manifest(ctx, digest)
	if err != nil {
		return nil, err
	}
	if digestOf(body) != digest {
		return nil, fmt.Errorf("the registry answered another manifest than %s", digest)
	}
	if got != mediaType {
		return nil, fmt.Errorf("the manifest %s is a %q, the index says %q", digest, got, mediaType)
	}
	return p.config(ctx, body)
}

// manifest fetches a manifest or an index by tag or digest. Its Content-Type, its own mediaType and its fields must
// agree, as containerd, which BuildKit pulls with, makes them.
func (p *pull) manifest(ctx context.Context, tagOrDigest string) ([]byte, string, error) {
	body, contentType, err := p.get(ctx, "manifests/"+tagOrDigest, acceptManifests, maxManifestBytes)
	if err != nil {
		return nil, "", err
	}
	var doc struct {
		MediaType string          `json:"mediaType"`
		Manifests json.RawMessage `json:"manifests"`
		Config    json.RawMessage `json:"config"`
		Layers    json.RawMessage `json:"layers"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, "", fmt.Errorf("the manifest %s is not JSON: %w", tagOrDigest, err)
	}
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch mediaType {
	case typeOCIIndex, typeDockerList:
		if doc.Config != nil || doc.Layers != nil {
			return nil, "", fmt.Errorf("the index %s also holds a config or layers", tagOrDigest)
		}
	case typeOCIManifest, typeDockerImage:
		if doc.Manifests != nil {
			return nil, "", fmt.Errorf("the manifest %s also holds manifests", tagOrDigest)
		}
	default:
		return nil, "", fmt.Errorf("the registry answered %s with a %q, which is not an image", tagOrDigest, contentType)
	}
	if doc.MediaType != "" && doc.MediaType != mediaType {
		return nil, "", fmt.Errorf("the manifest %s says it is a %q, the registry a %q", tagOrDigest, doc.MediaType, mediaType)
	}
	return body, mediaType, nil
}

// config reads the image config a manifest names and returns its ONBUILD triggers. Its keys are matched the way
// BuildKit reads them, with encoding/json: OnBuild in any case.
func (p *pull) config(ctx context.Context, manifest []byte) ([]string, error) {
	var m struct {
		Config struct {
			Digest string `json:"digest"`
			Size   int64  `json:"size"`
		} `json:"config"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		return nil, fmt.Errorf("the manifest: %w", err)
	}
	if !reDigest.MatchString(m.Config.Digest) || m.Config.Size < 0 || m.Config.Size > maxConfigBytes {
		return nil, fmt.Errorf("the manifest names a config %q of %d bytes", m.Config.Digest, m.Config.Size)
	}
	blob, _, err := p.get(ctx, "blobs/"+m.Config.Digest, "", maxConfigBytes)
	if err != nil {
		return nil, err
	}
	if digestOf(blob) != m.Config.Digest {
		return nil, fmt.Errorf("the registry answered another config than %s", m.Config.Digest)
	}
	var cfg struct {
		Config *struct {
			OnBuild []string
		} `json:"config"`
	}
	if err := json.Unmarshal(blob, &cfg); err != nil {
		return nil, fmt.Errorf("the config %s: %w", m.Config.Digest, err)
	}
	if cfg.Config == nil {
		return nil, nil
	}
	return cfg.Config.OnBuild, nil
}

// get fetches path under the image's repository. On a Bearer challenge it asks the realm for an anonymous pull
// token and tries once more; the token serves the rest of the pull.
func (p *pull) get(ctx context.Context, path, accept string, limit int64) ([]byte, string, error) {
	u := "https://" + p.ref.host() + "/v2/" + p.ref.repo + "/" + path
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, "", err
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if p.token != "" {
			req.Header.Set("Authorization", "Bearer "+p.token)
		}
		a, err := p.r.fetch(req, limit)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", p.ref.host(), err)
		}
		if a.code == http.StatusUnauthorized && attempt == 0 {
			if err := p.authorize(ctx, a.header.Get("WWW-Authenticate")); err != nil {
				return nil, "", err
			}
			continue
		}
		if a.code != http.StatusOK {
			return nil, "", fmt.Errorf("%s answered %s for %s", p.ref.host(), a.status, path)
		}
		return a.body, a.header.Get("Content-Type"), nil
	}
}

// answer is a registry's answer, read.
type answer struct {
	code   int
	status string
	header http.Header
	body   []byte // only of a 200
}

// fetch sends req and reads the answer's body, at most limit bytes of it; the body of a refusal is dropped.
func (r *registry) fetch(req *http.Request, limit int64) (answer, error) {
	resp, err := r.client.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	a := answer{code: resp.StatusCode, status: resp.Status, header: resp.Header}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxTokenBytes))
		return a, nil
	}
	if a.body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1)); err != nil {
		return answer{}, err
	}
	if int64(len(a.body)) > limit {
		return answer{}, fmt.Errorf("an answer larger than %d KiB", limit>>10)
	}
	return a, nil
}

// authorize gets an anonymous pull token from the realm of a Bearer challenge. The deployer has no registry
// credentials, so any other challenge means the image cannot be read.
func (p *pull) authorize(ctx context.Context, challenge string) error {
	scheme, params := parseChallenge(challenge)
	if !strings.EqualFold(scheme, "Bearer") {
		return fmt.Errorf("%s wants credentials to pull %s; the deployer pulls anonymously", p.ref.host(), p.ref.repo)
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" || realm.Host == "" {
		return fmt.Errorf("%s names a token realm that is not https", p.ref.host())
	}
	q := realm.Query()
	if s := params["service"]; s != "" {
		q.Set("service", s)
	}
	q.Set("scope", "repository:"+p.ref.repo+":pull")
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return err
	}
	a, err := p.r.fetch(req, maxTokenBytes)
	if err != nil {
		return fmt.Errorf("the token realm of %s: %w", p.ref.host(), err)
	}
	if a.code != http.StatusOK {
		return fmt.Errorf("the token realm of %s answered %s", p.ref.host(), a.status)
	}
	var t struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(a.body, &t); err != nil {
		return fmt.Errorf("the token realm of %s: %w", p.ref.host(), err)
	}
	p.token = t.Token
	if p.token == "" {
		p.token = t.AccessToken
	}
	if p.token == "" {
		return fmt.Errorf("the token realm of %s gave no token", p.ref.host())
	}
	return nil
}

// parseChallenge splits a WWW-Authenticate value: its scheme and its key="value" parameters.
func parseChallenge(h string) (string, map[string]string) {
	scheme, rest, _ := strings.Cut(strings.TrimSpace(h), " ")
	params := map[string]string{}
	for rest = strings.TrimSpace(rest); rest != ""; {
		key, after, ok := strings.Cut(rest, "=")
		if !ok {
			break
		}
		key = strings.ToLower(strings.TrimSpace(key))
		var value strings.Builder
		i := 0
		if strings.HasPrefix(after, `"`) {
			for i = 1; i < len(after) && after[i] != '"'; i++ {
				if after[i] == '\\' && i+1 < len(after) {
					i++
				}
				value.WriteByte(after[i])
			}
			i++ // the closing quote
		} else {
			for ; i < len(after) && after[i] != ','; i++ {
				value.WriteByte(after[i])
			}
		}
		params[key] = strings.TrimSpace(value.String())
		if i >= len(after) {
			break
		}
		rest = strings.TrimLeft(after[i:], ", ")
	}
	return scheme, params
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// describe shows the first trigger, made printable and short: the text comes from the image's author.
func describe(triggers []string) string {
	first := strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, triggers[0])
	if len([]rune(first)) > 80 {
		first = string([]rune(first)[:80]) + "…"
	}
	if len(triggers) > 1 {
		return fmt.Sprintf("ONBUILD %s and %d more", first, len(triggers)-1)
	}
	return "ONBUILD " + first
}
