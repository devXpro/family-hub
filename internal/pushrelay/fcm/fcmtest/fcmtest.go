// Package fcmtest is a fake of Google's token endpoint and of FCM's HTTP v1 API for tests: it checks the relay's signed
// assertion against the service account's public key, hands out access tokens, records every message and answers
// what a test tells it to. Only tests import it.
package fcmtest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/devXpro/family-hub/internal/pushrelay/fcm"
)

// Project is the fake's Firebase project.
const Project = "family-hub-test"

// Message is one message the fake took.
type Message struct {
	Path    string
	Auth    string // the Authorization header
	Token   string
	Data    map[string]string
	Android struct {
		Priority              string `json:"priority"`
		TTL                   string `json:"ttl"`
		RestrictedPackageName string `json:"restricted_package_name"`
	}
	Raw []byte // the body as it came
}

// Reply is one answer of the fake to a message.
type Reply struct {
	Status    int
	ErrorCode string // FCM's errorCode in an FcmError detail; "" for none
	Status2   string // google.rpc status ("PERMISSION_DENIED"); "" for none
}

// Server is the fake. It answers 200 unless a test says otherwise.
type Server struct {
	srv *httptest.Server
	key *rsa.PrivateKey

	mu       sync.Mutex
	msgs     []Message
	queue    []Reply
	tokens   int    // access tokens handed out
	asked    int    // token requests, refused ones included
	tokenErr int    // the next token requests answered with this status, while tokenN > 0
	tokenN   int    //
	lastAud  string // the aud of the last assertion
	lastIat  int64  // the iat and exp of the last assertion taken
	lastExp  int64  //
	revoked  int    // the access tokens up to this one are no longer taken
}

// New starts a fake with a fresh service account key; the test stops it.
func New(t testing.TB) *Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", s.token)
	mux.HandleFunc("POST /v1/projects/"+Project+"/messages:send", s.send)
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

// URL is the fake's base URL.
func (s *Server) URL() string { return s.srv.URL }

// Credentials are the service account the fake trusts.
func (s *Server) Credentials() fcm.Credentials {
	return fcm.Credentials{ProjectID: Project, ClientEmail: "relay@" + Project + ".iam.gserviceaccount.com",
		KeyID: "0123456789abcdef", Key: s.key}
}

// KeyFile writes the service account as Google's JSON key file into dir, mode 0600, and returns its path.
func (s *Server) KeyFile(t testing.TB, dir string) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(s.key)
	if err != nil {
		t.Fatal(err)
	}
	c := s.Credentials()
	raw, err := json.Marshal(map[string]string{"type": "service_account", "project_id": c.ProjectID, //nolint:gosec // G101: the fake's own key, made in the test
		"private_key_id": c.KeyID, "client_email": c.ClientEmail,
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":   "https://oauth2.googleapis.com/token"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "fcm.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Client is an fcm.Client of the fake.
func (s *Server) Client() *fcm.Client {
	c := fcm.New(s.Credentials())
	c.BaseURL, c.TokenURL, c.HTTP = s.srv.URL, s.srv.URL+"/token", s.srv.Client()
	return c
}

// Answer queues replies to the next messages, in order.
func (s *Server) Answer(r ...Reply) {
	s.mu.Lock()
	s.queue = append(s.queue, r...)
	s.mu.Unlock()
}

// RefuseTokens answers the next n token requests with status.
func (s *Server) RefuseTokens(status, n int) {
	s.mu.Lock()
	s.tokenErr, s.tokenN = status, n
	s.mu.Unlock()
}

// Revoke makes FCM refuse every access token handed out so far (401), as when one expires early.
func (s *Server) Revoke() {
	s.mu.Lock()
	s.revoked = s.tokens
	s.mu.Unlock()
}

// Messages are the messages taken so far.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.msgs...)
}

// Tokens counts the access tokens handed out.
func (s *Server) Tokens() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokens
}

// TokenRequests counts the token requests the fake got, the refused ones too.
func (s *Server) TokenRequests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked
}

// IssuedAt is the iat and exp of the last assertion the fake took, in Unix seconds.
func (s *Server) IssuedAt() (iat, exp int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastIat, s.lastExp
}

// Audience is the aud of the last assertion the fake took.
func (s *Server) Audience() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastAud
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		http.Error(w, `{"error":"unsupported_grant_type"}`, http.StatusBadRequest)
		return
	}
	claims, err := s.verify(r.PostForm.Get("assertion"))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked++
	if s.tokenN > 0 {
		s.tokenN--
		w.WriteHeader(s.tokenErr)
		_, _ = io.WriteString(w, `{"error":"invalid_grant","error_description":"Invalid JWT Signature."}`)
		return
	}
	if err != nil || claims.Scope != fcm.Scope || claims.Exp-claims.Iat > 3600 || claims.Iss == "" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
		return
	}
	s.lastAud, s.lastIat, s.lastExp = claims.Aud, claims.Iat, claims.Exp
	s.tokens++
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"access_token":"ya29.fake-%d","expires_in":3599,"token_type":"Bearer"}`, s.tokens)
}

type claimSet struct {
	Iss   string `json:"iss"`
	Scope string `json:"scope"`
	Aud   string `json:"aud"`
	Iat   int64  `json:"iat"`
	Exp   int64  `json:"exp"`
}

// verify checks an assertion's RS256 signature with the account's key and returns its claims.
func (s *Server) verify(jwt string) (claimSet, error) {
	var c claimSet
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return c, fmt.Errorf("not a JWT")
	}
	enc := base64.RawURLEncoding
	var header map[string]string
	raw, err := enc.DecodeString(parts[0])
	if err != nil || json.Unmarshal(raw, &header) != nil || header["alg"] != "RS256" || header["typ"] != "JWT" {
		return c, fmt.Errorf("bad header")
	}
	sig, err := enc.DecodeString(parts[2])
	if err != nil {
		return c, err
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&s.key.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
		return c, err
	}
	raw, err = enc.DecodeString(parts[1])
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

func (s *Server) send(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body struct {
		Message struct {
			Token   string            `json:"token"`
			Data    map[string]string `json:"data"`
			Android json.RawMessage   `json:"android"`
		} `json:"message"`
	}
	m := Message{Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Raw: raw}
	if json.Unmarshal(raw, &body) == nil {
		m.Token, m.Data = body.Message.Token, body.Message.Data
		_ = json.Unmarshal(body.Message.Android, &m.Android)
	}
	s.mu.Lock()
	known := false // an access token the fake handed out, and not revoked
	for i := s.revoked + 1; i <= s.tokens; i++ {
		known = known || m.Auth == fmt.Sprintf("Bearer ya29.fake-%d", i)
	}
	s.msgs = append(s.msgs, m)
	reply := Reply{Status: http.StatusOK}
	if len(s.queue) > 0 {
		reply, s.queue = s.queue[0], s.queue[1:]
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if !known {
		reply = Reply{Status: http.StatusUnauthorized, Status2: "UNAUTHENTICATED"}
	}
	if reply.Status == http.StatusOK {
		_, _ = io.WriteString(w, `{"name":"projects/`+Project+`/messages/0:1500415314455276%31bd1c9631bd1c96"}`)
		return
	}
	w.WriteHeader(reply.Status)
	detail := ""
	if reply.ErrorCode != "" {
		detail = `,"details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"` +
			reply.ErrorCode + `"}]`
	}
	_, _ = fmt.Fprintf(w, `{"error":{"code":%d,"message":"Requested entity was not found.","status":%q%s}}`,
		reply.Status, reply.Status2, detail)
}
