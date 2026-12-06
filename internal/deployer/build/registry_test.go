package build

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeRegistry is a registry over TLS with Docker Hub's anonymous token flow: manifests need a pull token from
// /token, and blobs are redirected to /cdn/, as Docker Hub sends them to its CDN.
type fakeRegistry struct {
	srv *httptest.Server

	mu        sync.Mutex
	manifests map[string]served // "<repo>/<tag or digest>"
	blobs     map[string][]byte // digest -> content
	requests  []string
	challenge string // the WWW-Authenticate of a 401; Bearer with /token when empty
	token     string // what /token answers; {"token":"tok"} when empty
	cdn       string // where blobs are sent; this server's /cdn/ when empty
}

type served struct {
	body  []byte
	ctype string
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	t.Helper()
	f := &fakeRegistry{manifests: map[string]served{}, blobs: map[string][]byte{}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRegistry) host() string { return f.srv.Listener.Addr().String() }

func (f *fakeRegistry) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.URL.Path)
	switch {
	case r.URL.Path == "/token":
		if !strings.HasPrefix(r.URL.Query().Get("scope"), "repository:") {
			http.Error(w, "no scope", http.StatusBadRequest)
			return
		}
		if f.token != "" {
			_, _ = w.Write([]byte(f.token))
			return
		}
		_, _ = w.Write([]byte(`{"token":"tok"}`))
	case strings.HasPrefix(r.URL.Path, "/cdn/"):
		blob, ok := f.blobs[strings.TrimPrefix(r.URL.Path, "/cdn/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(blob)
	case strings.HasPrefix(r.URL.Path, "/v2/"):
		if r.Header.Get("Authorization") != "Bearer tok" {
			challenge := f.challenge
			if challenge == "" {
				challenge = fmt.Sprintf(`Bearer realm="%s/token",service="fake",scope="repository:x:pull"`, f.srv.URL)
			}
			w.Header().Set("WWW-Authenticate", challenge)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		repo, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v2/"), "/manifests/")
		if rest != "" {
			m, ok := f.manifests[repo+"/"+rest]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", m.ctype)
			_, _ = w.Write(m.body)
			return
		}
		_, digest, ok := strings.Cut(r.URL.Path, "/blobs/")
		if !ok {
			http.NotFound(w, r)
			return
		}
		cdn := f.cdn
		if cdn == "" {
			cdn = f.srv.URL + "/cdn/"
		}
		http.Redirect(w, r, cdn+digest, http.StatusTemporaryRedirect) //nolint:gosec // G710: the fake's own CDN
	default:
		http.NotFound(w, r)
	}
}

// config stores an image config with the triggers under the key and returns its digest.
func (f *fakeRegistry) config(key string, triggers ...string) string {
	cfg := map[string]any{"Env": []string{"PATH=/bin"}}
	if len(triggers) > 0 {
		cfg[key] = triggers
	}
	body, _ := json.Marshal(map[string]any{"architecture": "amd64", "os": "linux", "config": cfg})
	f.mu.Lock()
	defer f.mu.Unlock()
	d := digestOf(body)
	f.blobs[d] = body
	return d
}

// manifest stores a manifest of the config under repo, by digest and under the tags, and returns its digest.
func (f *fakeRegistry) manifest(repo, config string, tags ...string) string {
	body, _ := json.Marshal(map[string]any{
		"schemaVersion": 2, "mediaType": typeOCIManifest,
		"config": map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": config, "size": 100},
		"layers": []any{},
	})
	return f.put(repo, body, typeOCIManifest, tags...)
}

func (f *fakeRegistry) put(repo string, body []byte, ctype string, tags ...string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := digestOf(body)
	for _, ref := range append(tags, d) {
		f.manifests[repo+"/"+ref] = served{body: body, ctype: ctype}
	}
	return d
}

type entry struct{ digest, mediaType, os, arch string }

// index stores an index of the entries under repo and the tags.
func (f *fakeRegistry) index(repo string, entries []entry, tags ...string) string {
	var ms []any
	for _, e := range entries {
		ms = append(ms, map[string]any{"mediaType": e.mediaType, "digest": e.digest, "size": 100,
			"platform": map[string]any{"os": e.os, "architecture": e.arch}})
	}
	body, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": typeOCIIndex, "manifests": ms})
	return f.put(repo, body, typeOCIIndex, tags...)
}

func (f *fakeRegistry) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.requests
	f.requests = nil
	return r
}

// client trusts the fake's certificate and dials loopback, which publicAddr never allows.
func (f *fakeRegistry) client() *registry {
	pool := x509.NewCertPool()
	pool.AddCert(f.srv.Certificate())
	return newRegistry(func(netip.Addr) bool { return true }, pool)
}

func TestRegistryReadsTriggers(t *testing.T) {
	f := newFakeRegistry(t)
	plain := f.manifest("acme/plain", f.config("OnBuild"), "1")
	f.manifest("acme/trig", f.config("OnBuild", "RUN --mount=type=cache,target=/go/pkg/mod sh plant.sh", "COPY . /src"), "1")
	f.manifest("acme/lower", f.config("onbuild", "ADD http://169.254.169.254/ /m"), "1")
	amd := f.manifest("acme/multi", f.config("OnBuild"))
	arm := f.manifest("acme/multi", f.config("OnBuild", "RUN --device=gpu true"))
	f.index("acme/multi", []entry{
		{amd, typeOCIManifest, "linux", "amd64"},
		{arm, typeOCIManifest, "linux", "arm64"},
		{"sha256:" + strings.Repeat("0", 64), typeOCIManifest, "unknown", "unknown"}, // an attestation, never read
	}, "1")
	r := f.client()
	tests := []struct {
		image    string
		triggers []string
	}{
		{f.host() + "/acme/plain:1", nil},
		{f.host() + "/acme/plain@" + plain, nil},
		{f.host() + "/acme/plain:ignored@" + plain, nil},
		{f.host() + "/acme/trig:1", []string{"ONBUILD RUN --mount=type=cache,target=/go/pkg/mod sh plant.sh and 1 more"}},
		{f.host() + "/acme/lower:1", []string{"ONBUILD ADD http://169.254.169.254/ /m"}},
		{f.host() + "/acme/multi:1", []string{"linux/arm64: ONBUILD RUN --device=gpu true"}},
	}
	for _, tt := range tests {
		t.Run(tt.image, func(t *testing.T) {
			triggers, err := r.OnBuild(t.Context(), tt.image)
			require.NoError(t, err)
			assert.Equal(t, tt.triggers, triggers)
		})
	}
}

// What it found is kept per manifest digest: the next build of the same tag reads only the tag.
func TestRegistryRemembersByDigest(t *testing.T) {
	f := newFakeRegistry(t)
	amd := f.manifest("acme/multi", f.config("OnBuild"))
	f.index("acme/multi", []entry{{amd, typeOCIManifest, "linux", "amd64"}}, "1")
	r := f.client()
	_, err := r.OnBuild(t.Context(), f.host()+"/acme/multi:1")
	require.NoError(t, err)
	assert.Len(t, f.took(), 6, "tag (401), token, tag, the platform's manifest, its config (redirected)")
	_, err = r.OnBuild(t.Context(), f.host()+"/acme/multi:1")
	require.NoError(t, err)
	assert.Equal(t, []string{"/v2/acme/multi/manifests/1", "/token", "/v2/acme/multi/manifests/1"}, f.took())
}

func TestRegistryRefuses(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *fakeRegistry) string // returns the image
		err   string
	}{
		{"an unknown tag", func(f *fakeRegistry) string { return f.host() + "/acme/none:1" }, "404"},
		{"another manifest under the digest", func(f *fakeRegistry) string {
			d := f.manifest("acme/x", f.config("OnBuild"))
			f.manifests["acme/x/"+d] = served{body: []byte(`{"schemaVersion":2,"mediaType":"` + typeOCIManifest + `","config":{}}`), ctype: typeOCIManifest}
			return f.host() + "/acme/x@" + d
		}, "another manifest"},
		{"another config under the digest", func(f *fakeRegistry) string {
			c := f.config("OnBuild", "RUN evil")
			f.blobs[c] = []byte(`{"config":{}}`)
			f.manifest("acme/x", c, "1")
			return f.host() + "/acme/x:1"
		}, "another config"},
		{"another platform manifest under the digest", func(f *fakeRegistry) string {
			d := f.manifest("acme/x", f.config("OnBuild"))
			f.index("acme/x", []entry{{d, typeOCIManifest, "linux", "amd64"}}, "1")
			f.manifests["acme/x/"+d] = served{body: []byte(`{"mediaType":"` + typeOCIManifest + `","config":{}}`), ctype: typeOCIManifest}
			return f.host() + "/acme/x:1"
		}, "another manifest"},
		{"a manifest that says it is an index", func(f *fakeRegistry) string {
			f.put("acme/x", []byte(`{"mediaType":"`+typeOCIIndex+`","config":{"digest":"x"}}`), typeOCIManifest, "1")
			return f.host() + "/acme/x:1"
		}, "says it is"},
		{"an index with a config", func(f *fakeRegistry) string {
			f.put("acme/x", []byte(`{"manifests":[],"config":{"digest":"x"}}`), typeOCIIndex, "1")
			return f.host() + "/acme/x:1"
		}, "also holds"},
		{"a manifest with manifests", func(f *fakeRegistry) string {
			f.put("acme/x", []byte(`{"manifests":[],"config":{"digest":"x"}}`), typeDockerImage, "1")
			return f.host() + "/acme/x:1"
		}, "also holds"},
		{"not an image", func(f *fakeRegistry) string {
			f.put("acme/x", []byte(`{}`), "application/json", "1")
			return f.host() + "/acme/x:1"
		}, "not an image"},
		{"a nested index", func(f *fakeRegistry) string {
			inner := f.index("acme/x", nil)
			f.index("acme/x", []entry{{inner, typeOCIIndex, "linux", "amd64"}}, "1")
			return f.host() + "/acme/x:1"
		}, "does not read"},
		{"too many platforms", func(f *fakeRegistry) string {
			d := f.manifest("acme/x", f.config("OnBuild"))
			var es []entry
			for range maxPlatforms + 1 {
				es = append(es, entry{d, typeOCIManifest, "linux", "amd64"})
			}
			f.index("acme/x", es, "1")
			return f.host() + "/acme/x:1"
		}, "more than"},
		{"a huge config", func(f *fakeRegistry) string {
			body, _ := json.Marshal(map[string]any{"mediaType": typeOCIManifest,
				"config": map[string]any{"digest": "sha256:" + strings.Repeat("1", 64), "size": maxConfigBytes + 1}})
			f.put("acme/x", body, typeOCIManifest, "1")
			return f.host() + "/acme/x:1"
		}, "of 8388609 bytes"},
		{"a huge manifest", func(f *fakeRegistry) string {
			f.put("acme/x", []byte(`{"pad":"`+strings.Repeat("x", maxManifestBytes)+`"}`), typeOCIManifest, "1")
			return f.host() + "/acme/x:1"
		}, "larger than"},
		{"credentials wanted", func(f *fakeRegistry) string {
			f.challenge = `Basic realm="registry"`
			return f.host() + "/acme/x:1"
		}, "wants credentials"},
		{"a realm over http", func(f *fakeRegistry) string {
			f.challenge = `Bearer realm="http://169.254.169.254/latest/meta-data/",service="x"`
			return f.host() + "/acme/x:1"
		}, "not https"},
		{"no token", func(f *fakeRegistry) string {
			f.token = `{"expires_in":300}`
			return f.host() + "/acme/x:1"
		}, "gave no token"},
		{"a blob sent to http", func(f *fakeRegistry) string {
			f.cdn = "http://" + f.host() + "/cdn/"
			f.manifest("acme/x", f.config("OnBuild"), "1")
			return f.host() + "/acme/x:1"
		}, "not https"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeRegistry(t)
			image := tt.setup(f)
			_, err := f.client().OnBuild(t.Context(), image)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.err)
		})
	}
}

// The client dials public addresses only, the token realm's too: a FROM line, a redirect or a realm cannot point the
// deployer at the host, the LAN or a metadata endpoint.
func TestRegistryDialsPublicAddressesOnly(t *testing.T) {
	f := newFakeRegistry(t)
	f.manifest("acme/x", f.config("OnBuild"), "1")
	pool := x509.NewCertPool()
	pool.AddCert(f.srv.Certificate())
	_, err := newRegistry(publicAddr, pool).OnBuild(t.Context(), f.host()+"/acme/x:1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a public address")

	realm := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"token":"tok"}`))
	}))
	defer realm.Close()
	f.challenge = `Bearer realm="` + realm.URL + `/token"`
	_, port, _ := strings.Cut(realm.Listener.Addr().String(), ":")
	var dialed []string
	var mu sync.Mutex
	r := newRegistry(func(netip.Addr) bool { return true }, pool)
	r.client.Transport.(*http.Transport).DialContext = guardedDialer(func(ap netip.AddrPort) bool {
		mu.Lock()
		defer mu.Unlock()
		dialed = append(dialed, ap.String())
		return fmt.Sprint(ap.Port()) != port // the realm is "private"
	})
	_, err = r.OnBuild(t.Context(), f.host()+"/acme/x:1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "token realm")
	assert.Contains(t, err.Error(), "not a public address")
	assert.Len(t, dialed, 2, "the registry, then the realm")
}

func TestPublicAddr(t *testing.T) {
	for addr, public := range map[string]bool{
		"8.8.8.8": true, "1.1.1.1": true, "140.82.112.3": true, "2001:4860:4860::8888": true,
		"127.0.0.1": false, "10.0.0.5": false, "10.231.0.1": false, "172.17.0.1": false, "192.168.68.1": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false, "0.1.2.3": false, "255.255.255.255": false,
		"224.0.0.1": false, "198.18.0.1": false, "240.0.0.1": false, "::1": false, "::": false, "fe80::1": false,
		"fc00::1": false, "fd00:ec2::254": false, "::ffff:10.0.0.1": false, "::ffff:8.8.8.8": true,
		"64:ff9b::a00:5": false, "2002:a00:5::1": false, "2001:db8::1": false,
	} {
		assert.Equal(t, public, publicAddr(netip.MustParseAddr(addr)), addr)
	}
}

func TestParseImageRef(t *testing.T) {
	d := "sha256:" + strings.Repeat("a", 64)
	for in, want := range map[string]imageRef{
		"alpine":                            {domain: "docker.io", repo: "library/alpine", ref: "latest"},
		"alpine:3.21":                       {domain: "docker.io", repo: "library/alpine", ref: "3.21"},
		"alpine:3.21@" + d:                  {domain: "docker.io", repo: "library/alpine", ref: d, digest: true},
		"moby/buildkit:v0.35.1":             {domain: "docker.io", repo: "moby/buildkit", ref: "v0.35.1"},
		"docker.io/library/python:3.12":     {domain: "docker.io", repo: "library/python", ref: "3.12"},
		"index.docker.io/library/python":    {domain: "docker.io", repo: "library/python", ref: "latest"},
		"gcr.io/distroless/static:nonroot":  {domain: "gcr.io", repo: "distroless/static", ref: "nonroot"},
		"ghcr.io/o/r/x:1@" + d:              {domain: "ghcr.io", repo: "o/r/x", ref: d, digest: true},
		"localhost:5000/x":                  {domain: "localhost:5000", repo: "x", ref: "latest"},
		"10.0.0.5:5000/x:y":                 {domain: "10.0.0.5:5000", repo: "x", ref: "y"},
		"Registry.Example.COM/a/b_c.d--e:t": {domain: "registry.example.com", repo: "a/b_c.d--e", ref: "t"},
		"localhost/x":                       {domain: "localhost", repo: "x", ref: "latest"},
		"my-host/x":                         {domain: "docker.io", repo: "my-host/x", ref: "latest"},
	} {
		got, err := parseImageRef(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	assert.Equal(t, "registry-1.docker.io", imageRef{domain: "docker.io"}.host())
	for _, bad := range []string{"", "Alpine", "alpine@sha512:" + strings.Repeat("a", 128), "alpine@sha256:abc", "a:b:c",
		"alpine:-x", "[::1]:5000/x", "a b", "ghcr.io/", "ghcr.io//x", "x/Y"} {
		_, err := parseImageRef(bad)
		assert.Error(t, err, bad)
	}
}

func TestParseChallenge(t *testing.T) {
	scheme, params := parseChallenge(`Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/golang:pull,push"`)
	assert.Equal(t, "Bearer", scheme)
	assert.Equal(t, map[string]string{"realm": "https://auth.docker.io/token", "service": "registry.docker.io",
		"scope": "repository:library/golang:pull,push"}, params)
	scheme, params = parseChallenge(`Bearer realm=https://x/token, service=y, error="a \"quoted\" one"`)
	assert.Equal(t, "Bearer", scheme)
	assert.Equal(t, map[string]string{"realm": "https://x/token", "service": "y", "error": `a "quoted" one`}, params)
	scheme, params = parseChallenge(`Basic`)
	assert.Equal(t, "Basic", scheme)
	assert.Empty(t, params)
}

func TestDescribe(t *testing.T) {
	assert.Equal(t, "ONBUILD RUN x", describe([]string{"RUN x"}))
	assert.Equal(t, "ONBUILD RUN ?[31mred and 2 more", describe([]string{"RUN \x1b[31mred", "a", "b"}))
	long := describe([]string{strings.Repeat("é", 100)})
	assert.Equal(t, 8+80+1, len([]rune(long)))
}
