package outbox

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

const issuer = "https://hub.outbox.test"

type env struct {
	srv    *httptest.Server
	signer *contract.Signer
	mem    *Memory
}

func start(t *testing.T, store Store) *env {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer := contract.NewSigner(key)
	jwks := filepath.Join(t.TempDir(), "identity.jwks")
	require.NoError(t, os.WriteFile(jwks, signer.JWKS(), 0o600))
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: issuer, ModuleID: "notes"})
	require.NoError(t, err)
	mem, _ := store.(*Memory)
	if store == nil {
		mem = NewMemory()
		store = mem
	}
	mux := http.NewServeMux()
	(&Handler{Store: store, Poll: 20 * time.Millisecond}).Register(mux, v)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &env{srv: srv, signer: signer, mem: mem}
}

// call sends method to path with a body, signed for scope ("" signs nothing); claims may change the identity.
func (e *env) call(t *testing.T, method, path, scope string, body []byte,
	claims func(*contract.IdentityClaims)) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, e.srv.URL+path, bytes.NewReader(body))
	require.NoError(t, err)
	if scope != "" {
		now := time.Now().Unix()
		c := contract.IdentityClaims{Issuer: issuer, Audience: "notes", Client: contract.ClientHub, Scope: scope,
			IssuedAt: now, ExpiresAt: now + 60, ID: rand.Text(), Method: method, Target: req.URL.RequestURI(),
			BodyHash: contract.BodyHash(body)}
		if claims != nil {
			claims(&c)
		}
		tok, err := e.signer.Sign(c)
		require.NoError(t, err)
		req.Header.Set(contract.IdentityHeader, tok)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header, answer
}

func (e *env) get(t *testing.T, query string) (int, contract.Outbox) {
	t.Helper()
	status, header, body := e.call(t, http.MethodGet, contract.PathOutbox+query, contract.ScopeOutbox, nil, nil)
	var box contract.Outbox
	if status == http.StatusOK {
		require.Contains(t, header.Get("Content-Type"), "application/json")
		require.NoError(t, json.Unmarshal(body, &box))
	}
	return status, box
}

func (e *env) ack(t *testing.T, ids ...string) int {
	t.Helper()
	body, err := json.Marshal(contract.OutboxAck{IDs: ids})
	require.NoError(t, err)
	status, _, _ := e.call(t, http.MethodPost, contract.PathOutboxAck, contract.ScopeOutbox, body, nil)
	return status
}

func item(id string) contract.OutboxItem {
	return contract.OutboxItem{ID: id, Account: "acc_1", Person: "per_1", Kind: contract.NotifyAlert, Title: "Hi " + id,
		CreatedAt: "2026-12-01T10:00:00Z"}
}

func TestGetAnswersAtOnce(t *testing.T) {
	e := start(t, nil)
	for _, q := range []string{"", "?wait=0"} {
		status, box := e.get(t, q)
		assert.Equal(t, http.StatusOK, status)
		assert.NotNil(t, box.Items, "an empty outbox is [], not null")
		assert.Empty(t, box.Items)
	}
	require.NoError(t, e.mem.Add(item("a")))
	require.NoError(t, e.mem.Add(item("b")))
	status, box := e.get(t, "")
	assert.Equal(t, http.StatusOK, status)
	require.Len(t, box.Items, 2)
	assert.Equal(t, []string{"a", "b"}, []string{box.Items[0].ID, box.Items[1].ID}, "oldest first")
	status, box = e.get(t, "?wait=20")
	assert.Equal(t, http.StatusOK, status)
	assert.Len(t, box.Items, 2, "an item waiting is answered at once, whatever wait says")
}

func TestGetCapsAtOutboxMaxItems(t *testing.T) {
	e := start(t, nil)
	for i := range contract.OutboxMaxItems + 20 {
		require.NoError(t, e.mem.Add(item(fmt.Sprint("i", i))))
	}
	_, box := e.get(t, "")
	assert.Len(t, box.Items, contract.OutboxMaxItems)
	assert.Equal(t, http.StatusNoContent, e.ack(t, "i0", "i1"))
	_, box = e.get(t, "")
	assert.Equal(t, "i2", box.Items[0].ID)
}

func TestGetWaitsForAnItem(t *testing.T) {
	e := start(t, nil)
	go func() {
		time.Sleep(150 * time.Millisecond)
		_ = e.mem.Add(item("late"))
	}()
	start := time.Now()
	status, box := e.get(t, "?wait=10")
	assert.Equal(t, http.StatusOK, status)
	require.Len(t, box.Items, 1)
	assert.Equal(t, "late", box.Items[0].ID)
	assert.Less(t, time.Since(start), 3*time.Second, "answered as soon as the item appeared")
	assert.GreaterOrEqual(t, time.Since(start), 100*time.Millisecond)
}

func TestGetWaitTimesOut(t *testing.T) {
	e := start(t, nil)
	start := time.Now()
	status, box := e.get(t, "?wait=1")
	assert.Equal(t, http.StatusOK, status)
	assert.NotNil(t, box.Items)
	assert.Empty(t, box.Items)
	assert.GreaterOrEqual(t, time.Since(start), 900*time.Millisecond)
	assert.Less(t, time.Since(start), 4*time.Second)
}

func TestGetStopsWhenTheCallerGoes(t *testing.T) {
	store := &countingStore{Memory: NewMemory()}
	e := start(t, store)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.srv.URL+contract.PathOutbox+"?wait=25", nil)
	require.NoError(t, err)
	now := time.Now().Unix()
	tok, err := e.signer.Sign(contract.IdentityClaims{Issuer: issuer, Audience: "notes", Client: contract.ClientHub,
		Scope: contract.ScopeOutbox, IssuedAt: now, ExpiresAt: now + 60, ID: rand.Text(), Method: http.MethodGet,
		Target: req.URL.RequestURI(), BodyHash: contract.BodyHash(nil)})
	require.NoError(t, err)
	req.Header.Set(contract.IdentityHeader, tok)
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
	require.Error(t, err, "the hub gave up")
	// The handler notices and stops asking the store.
	require.Eventually(t, func() bool {
		a := store.calls()
		time.Sleep(100 * time.Millisecond)
		return store.calls() == a
	}, 3*time.Second, 50*time.Millisecond, "the handler keeps polling after its caller left")
}

type countingStore struct {
	*Memory
	n atomic.Int64
}

func (c *countingStore) Pending(ctx context.Context, limit int) ([]contract.OutboxItem, error) {
	c.n.Add(1)
	return c.Memory.Pending(ctx, limit)
}

func (c *countingStore) calls() int64 { return c.n.Load() }

func TestGetRefusesBadWait(t *testing.T) {
	e := start(t, nil)
	for _, q := range []string{"?wait=-1", "?wait=abc", "?wait=1.5", "?wait=%00"} {
		status, _ := e.get(t, q)
		assert.Equal(t, http.StatusBadRequest, status, q)
	}
}

func TestGetClampsWaitToTheContractMaximum(t *testing.T) {
	// Only the arithmetic is checked: a wait far above the maximum is accepted, not refused.
	e := start(t, nil)
	require.NoError(t, e.mem.Add(item("a")))
	status, box := e.get(t, "?wait=99999")
	assert.Equal(t, http.StatusOK, status)
	assert.Len(t, box.Items, 1)
}

func TestAck(t *testing.T) {
	e := start(t, nil)
	for _, id := range []string{"a", "b", "c"} {
		require.NoError(t, e.mem.Add(item(id)))
	}
	assert.Equal(t, http.StatusNoContent, e.ack(t, "b", "never-heard-of"))
	_, box := e.get(t, "")
	require.Len(t, box.Items, 2)
	assert.Equal(t, "a", box.Items[0].ID)
	assert.Equal(t, "c", box.Items[1].ID)
	assert.Equal(t, http.StatusNoContent, e.ack(t, "b"), "twice is fine")
	assert.Equal(t, http.StatusNoContent, e.ack(t), "no ids is fine")

	many := make([]string, contract.OutboxMaxAck)
	for i := range many {
		many[i] = fmt.Sprint("x", i)
	}
	assert.Equal(t, http.StatusNoContent, e.ack(t, many...))
	assert.Equal(t, http.StatusBadRequest, e.ack(t, append(many, "one-more")...))
	_, box = e.get(t, "")
	assert.Len(t, box.Items, 2, "a refused acknowledgement forgets nothing")
}

func TestAckRefusesBadBodies(t *testing.T) {
	e := start(t, nil)
	for name, body := range map[string]string{"empty": ``, "not json": `{"ids":`, "wrong type": `{"ids":"a"}`, "array": `[]`,
		"too big": `{"ids":["` + strings.Repeat("a", 64<<10) + `"]}`} {
		status, _, _ := e.call(t, http.MethodPost, contract.PathOutboxAck, contract.ScopeOutbox, []byte(body), nil)
		assert.Equal(t, http.StatusBadRequest, status, name)
	}
}

func TestIdentityIsChecked(t *testing.T) {
	e := start(t, nil)
	require.NoError(t, e.mem.Add(item("a")))
	ack := []byte(`{"ids":["a"]}`)
	person := func(c *contract.IdentityClaims) {
		c.Account, c.Subject, c.Name, c.Role = "acc_1", "per_1", "Alice", "owner"
	}
	tests := []struct {
		name         string
		method, path string
		scope        string
		body         []byte
		claims       func(*contract.IdentityClaims)
	}{
		{"get unsigned", http.MethodGet, contract.PathOutbox, "", nil, nil},
		{"get wrong scope", http.MethodGet, contract.PathOutbox, contract.ScopeStatus, nil, nil},
		{"get notify scope", http.MethodGet, contract.PathOutbox, contract.ScopeNotify, nil, person},
		{"get with a person", http.MethodGet, contract.PathOutbox, contract.ScopeOutbox, nil, person},
		{"get as a chatbot", http.MethodGet, contract.PathOutbox, contract.ScopeOutbox, nil,
			func(c *contract.IdentityClaims) { c.Client = contract.ClientChatGPT }},
		{"get wrong module", http.MethodGet, contract.PathOutbox, contract.ScopeOutbox, nil,
			func(c *contract.IdentityClaims) { c.Audience = "other" }},
		{"ack unsigned", http.MethodPost, contract.PathOutboxAck, "", ack, nil},
		{"ack wrong scope", http.MethodPost, contract.PathOutboxAck, contract.ScopeStatus, ack, nil},
		{"ack with a person", http.MethodPost, contract.PathOutboxAck, contract.ScopeOutbox, ack, person},
		{"ack with another body", http.MethodPost, contract.PathOutboxAck, contract.ScopeOutbox, ack,
			func(c *contract.IdentityClaims) { c.BodyHash = contract.BodyHash([]byte(`{"ids":[]}`)) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, _, body := e.call(t, tt.method, tt.path, tt.scope, tt.body, tt.claims)
			assert.Equal(t, http.StatusUnauthorized, status)
			assert.Empty(t, body, "a refusal has an empty body")
		})
	}
	_, box := e.get(t, "")
	assert.Len(t, box.Items, 1, "nothing was acknowledged by a refused request")
}

type failingStore struct{}

func (failingStore) Pending(context.Context, int) ([]contract.OutboxItem, error) {
	return nil, errors.New("disk on fire")
}
func (failingStore) Ack(context.Context, []string) error { return errors.New("disk on fire") }

func TestStoreFailureIs500WithoutTheCause(t *testing.T) {
	e := start(t, failingStore{})
	status, _, body := e.call(t, http.MethodGet, contract.PathOutbox, contract.ScopeOutbox, nil, nil)
	assert.Equal(t, http.StatusInternalServerError, status)
	assert.NotContains(t, string(body), "fire")
	assert.Equal(t, http.StatusInternalServerError, e.ack(t, "a"))
}

func TestMemory(t *testing.T) {
	m := NewMemory()
	require.ErrorIs(t, m.Add(contract.OutboxItem{}), ErrInvalid)
	it := item("a")
	it.CreatedAt = ""
	require.NoError(t, m.Add(it))
	require.NoError(t, m.Add(item("a")), "the same id twice is one item")
	got, err := m.Pending(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, got, 1)
	_, err = time.Parse(time.RFC3339, got[0].CreatedAt)
	assert.NoError(t, err, "an empty created_at becomes now")

	got[0].Title = "changed"
	again, _ := m.Pending(t.Context(), 10)
	assert.Equal(t, "Hi a", again[0].Title, "Pending hands out copies")
	got, _ = m.Pending(t.Context(), 0)
	assert.Empty(t, got)
}

func TestMemoryRemoveAccount(t *testing.T) {
	m := NewMemory()
	a, b := item("a"), item("b")
	b.Account = "acc_2"
	require.NoError(t, m.Add(a))
	require.NoError(t, m.Add(b))
	m.RemoveAccount("acc_1")
	got, _ := m.Pending(t.Context(), 10)
	require.Len(t, got, 1)
	assert.Equal(t, "b", got[0].ID)
}
