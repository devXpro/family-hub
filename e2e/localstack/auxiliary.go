//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cgi" //nolint:gosec // G504: git http-backend for the test git server; Go is far past 1.6.3
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/devXpro/family-hub/internal/pushrelay"
)

// cmdAux is the aux container's process (never run on the Mac): three servers on the test host names.
//   - The front door, https://hub.example.test:18443: TLS with the test CA's certificate, every request to the hub on
//     its fixed fh-edge address, plain HTTP, as a reverse proxy of proxy mode does (X-Forwarded-For, no buffering,
//     WebSocket upgrades).
//   - The git server, https://git.example.test/<owner>/<name>.git: git http-backend over the bare repos in /git,
//     read-only (no receive-pack).
//   - The push relay, https://relay.example.test:8090 (the hub takes https only, so it trusts the test CA through
//     SSL_CERT_FILE): /v1/info, and /v1/send checked with the hub's signature and kept, one JSON line each, in
//     /relay/pushes.jsonl for the simulated phone.
func cmdAux(ctx context.Context, _ []string) error {
	cert, err := tls.LoadX509KeyPair("/ca/server.pem", "/ca/server.key")
	if err != nil {
		return err
	}
	tc := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	up, err := url.Parse("http://" + hubEdgeIP + ":8080")
	if err != nil {
		return err
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(up)
			r.Out.Host = r.In.Host // the hub sees its public host
			r.SetXForwarded()
		},
		FlushInterval: -1,
		ErrorLog:      log.New(os.Stderr, "front door: ", 0),
	}
	git := &cgi.Handler{Path: "/usr/bin/git", Args: []string{"http-backend"}, Env: []string{
		"GIT_PROJECT_ROOT=/git", "GIT_HTTP_EXPORT_ALL=1", "HOME=/tmp",
		"GIT_CONFIG_COUNT=3",
		"GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0=*",
		"GIT_CONFIG_KEY_1=uploadpack.allowFilter", "GIT_CONFIG_VALUE_1=true",
		"GIT_CONFIG_KEY_2=http.receivepack", "GIT_CONFIG_VALUE_2=false",
	}}
	gitOnly := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "git-receive-pack") || strings.Contains(r.URL.RawQuery, "git-receive-pack") {
			http.Error(w, "read-only", http.StatusForbidden)
			return
		}
		git.ServeHTTP(w, r)
	})
	relay := &relayServer{file: "/relay/pushes.jsonl"}
	servers := []*http.Server{
		{Addr: ":" + strconv.Itoa(frontPort), Handler: proxy, TLSConfig: tc, ReadHeaderTimeout: 10 * time.Second},
		{Addr: ":443", Handler: gitOnly, TLSConfig: tc, ReadHeaderTimeout: 10 * time.Second},
		{Addr: ":" + strconv.Itoa(relayPort), Handler: relay, TLSConfig: tc, ReadHeaderTimeout: 10 * time.Second},
	}
	errc := make(chan error, len(servers))
	for _, srv := range servers {
		go func() { errc <- srv.ListenAndServeTLS("", "") }()
	}
	log.Printf("aux: front door :%d → %s, git :443, relay :%d", frontPort, up, relayPort)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, srv := range servers {
		_ = srv.Shutdown(sctx)
	}
	return nil
}

// relayServer is a push relay that answers 200 for Apple and keeps every push it got.
type relayServer struct {
	mu   sync.Mutex
	file string
}

func (r *relayServer) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method == http.MethodGet && req.URL.Path == pushrelay.InfoPath {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(pushrelay.Info{Version: "localstack", Topics: []string{appBundle, appBundle + ".voip"},
			Envs: []string{pushrelay.EnvProduction}})
		return
	}
	if req.Method != http.MethodPost || req.URL.Path != pushrelay.SendPath {
		http.NotFound(w, req)
		return
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, 64<<10))
	if err != nil {
		http.Error(w, "read", http.StatusBadRequest)
		return
	}
	if _, err := pushrelay.Verify(req.Header.Get("Authorization"), req.Method, req.URL.Path, body, time.Now()); err != nil {
		log.Printf("relay: a push without the hub's signature: %v", err)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var s pushrelay.SendRequest
	if err := json.Unmarshal(body, &s); err != nil {
		http.Error(w, "json", http.StatusBadRequest)
		return
	}
	line, err := json.Marshal(struct {
		At time.Time `json:"at"`
		pushrelay.SendRequest
	}{time.Now().UTC(), s})
	if err == nil {
		err = r.keep(append(line, '\n'))
	}
	if err != nil {
		log.Printf("relay: %v", err)
		http.Error(w, "keep", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(pushrelay.Answer{Status: http.StatusOK, APNsID: apnsID()})
}

func (r *relayServer) keep(line []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, err := os.OpenFile(r.file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(line)
	return errors.Join(werr, f.Close())
}

func apnsID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
