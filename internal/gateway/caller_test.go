package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

func viewerOf(p core.Person, a core.AccountID) core.Viewer {
	return core.Viewer{Person: p, Account: core.Account{ID: a, Name: "Family"}}
}

func (h *harness) alice() core.Viewer { return viewerOf(h.people.people["per_alice"], "acc_a") }

// hubAPI answers the /hub/v1 endpoints like a module that keeps the setup of one account.
func hubAPI(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET " + contract.PathStatus:
			_, _ = io.WriteString(w, `{"configured":true,"healthy":true,"detail":"synced"}`)
		case "GET " + contract.PathSetup:
			_, _ = io.WriteString(w, `{"fields":{"login":true,"password":false},"configured":false}`)
		case "PUT " + contract.PathSetup:
			var req contract.SetupRequest
			if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&req)) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			state := contract.SetupState{Fields: map[string]bool{}}
			for k, v := range req.Values {
				state.Fields[k] = v != ""
			}
			state.Configured = state.Fields["login"] && state.Fields["password"]
			_ = json.NewEncoder(w).Encode(state)
		case "DELETE " + contract.PathAccount, "DELETE " + contract.PersonPath("per_bob"):
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func TestCallerStatusAndSetup(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.module.handle(hubAPI(t))
	ctx := context.Background()

	st, err := h.caller.Status(ctx, "hello", h.alice())
	require.NoError(t, err)
	assert.Equal(t, contract.Status{Configured: true, Healthy: true, Detail: "synced"}, st)

	setup, err := h.caller.GetSetup(ctx, "hello", h.alice())
	require.NoError(t, err)
	assert.Equal(t, contract.SetupState{Fields: map[string]bool{"login": true, "password": false}}, setup)

	setup, err = h.caller.PutSetup(ctx, "hello", h.alice(), map[string]string{"login": "alice", "password": "s3cret-pass"})
	require.NoError(t, err)
	assert.Equal(t, contract.SetupState{Fields: map[string]bool{"login": true, "password": true}, Configured: true}, setup)

	got := h.module.requests()
	require.Len(t, got, 3)
	for i, want := range []struct{ method, path, scope string }{
		{http.MethodGet, contract.PathStatus, contract.ScopeStatus},
		{http.MethodGet, contract.PathSetup, contract.ScopeSetup},
		{http.MethodPut, contract.PathSetup, contract.ScopeSetup},
	} {
		r := got[i]
		requireVerified(t, r)
		assert.Equal(t, want.method, r.method)
		assert.Equal(t, want.path, r.uri)
		c := r.claims
		assert.Equal(t, want.scope, c.Scope)
		assert.Equal(t, contract.ClientHub, c.Client)
		assert.Equal(t, "per_alice", c.Subject)
		assert.Equal(t, "acc_a", c.Account)
		assert.Equal(t, "Alice", c.Name)
		assert.Equal(t, "owner", c.Role)
		assert.Equal(t, "hello", c.Audience)
	}
	assert.Equal(t, []string{"Accept", "X-Hub-Identity", "X-Request-Id"}, headerNames(got[0].header))
	assert.Equal(t, []string{"Accept", "Content-Length", "Content-Type", "X-Hub-Identity", "X-Request-Id"},
		headerNames(got[2].header))
	assert.JSONEq(t, `{"values":{"login":"alice","password":"s3cret-pass"}}`, string(got[2].body))

	calls := h.logs.FilterMessage("hub call").All()
	require.Len(t, calls, 3)
	assert.Equal(t, zapcore.InfoLevel, calls[0].Level)
	assert.Equal(t, zapcore.DebugLevel, calls[1].Level, "a waiting setup sheet reads the setup every 3 s")
	assert.Equal(t, zapcore.InfoLevel, calls[2].Level)
	h.requireNoSecrets(t, "s3cret-pass", "Alice")
}

func TestCallerDeleteAccount(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.module.handle(hubAPI(t))
	// The superadmin, of account acc_a, erases account acc_b.
	require.NoError(t, h.caller.DeleteAccount(context.Background(), "hello", "acc_b", "per_alice"))
	got := h.module.only(t)
	assert.Equal(t, http.MethodDelete, got.method)
	assert.Equal(t, contract.PathAccount, got.uri)
	c := got.claims
	assert.Equal(t, contract.ScopeDelete, c.Scope)
	assert.Equal(t, contract.ClientHub, c.Client)
	assert.Equal(t, "acc_b", c.Account)
	assert.Equal(t, "per_alice", c.Subject)
	assert.Empty(t, c.Name, "no name or role: the actor need not belong to the account")
	assert.Empty(t, c.Role)
}

// TestCallerHubStatus: the alerts' background status call goes as the hub for account acc_b, with the owner as sub
// and no name or role, and the module's detail never comes back.
func TestCallerHubStatus(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.module.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"configured":true,"healthy":false,"detail":"status-secret"}`)
	})
	st, err := h.caller.HubStatus(context.Background(), "hello", "acc_b", "per_owner")
	require.NoError(t, err)
	assert.Equal(t, contract.Status{Configured: true}, st, "the detail is dropped")
	got := h.module.only(t)
	assert.Equal(t, http.MethodGet, got.method)
	assert.Equal(t, contract.PathStatus, got.uri)
	c := got.claims
	assert.Equal(t, contract.ScopeStatus, c.Scope)
	assert.Equal(t, contract.ClientHub, c.Client)
	assert.Equal(t, "acc_b", c.Account)
	assert.Equal(t, "per_owner", c.Subject)
	assert.Empty(t, c.Name)
	assert.Empty(t, c.Role)
	h.requireNoSecrets(t, "status-secret")
	calls := h.logs.FilterMessage("hub call").All()
	require.Len(t, calls, 1)
	assert.Equal(t, zapcore.DebugLevel, calls[0].Level, "a call every minute per account stays out of the Info log")

	_, err = h.caller.HubStatus(context.Background(), "hello", "", "per_owner")
	require.Error(t, err)
}

func TestCallerDeletePerson(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.module.handle(hubAPI(t))
	require.NoError(t, h.caller.DeletePerson(context.Background(), "hello", "acc_a", "per_bob"))
	got := h.module.only(t)
	assert.Equal(t, http.MethodDelete, got.method)
	assert.Equal(t, "/hub/v1/person/per_bob", got.uri)
	c := got.claims
	assert.Equal(t, contract.ScopeDelete, c.Scope)
	assert.Equal(t, contract.ClientHub, c.Client)
	assert.Equal(t, "acc_a", c.Account)
	assert.Equal(t, "per_bob", c.Subject, "sub is the person erased, the same as the path")
	assert.Equal(t, "/hub/v1/person/per_bob", c.Target)
	assert.Empty(t, c.Name, "no name or role: the person may be gone")
	assert.Empty(t, c.Role)
}

func TestCallerErrors(t *testing.T) {
	answer := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	tests := []struct {
		name       string
		setup      func(h *harness)
		call       func(h *harness) error
		upstream   bool // errors.Is(err, ErrUpstream)
		status     int  // the UpstreamError's status
		notFound   bool
		deadline   bool
		noRequests bool
	}{
		{
			name:     "an unknown module",
			call:     func(h *harness) error { _, err := h.caller.Status(context.Background(), "nope", h.alice()); return err },
			notFound: true, noRequests: true,
		},
		{
			name: "a stopped module",
			call: func(h *harness) error {
				_, err := h.caller.Status(context.Background(), "stopped", h.alice())
				return err
			},
			upstream: true, noRequests: true,
		},
		{
			name:  "a 500",
			setup: func(h *harness) { h.module.handle(answer(http.StatusInternalServerError, "")) },
			call: func(h *harness) error {
				_, err := h.caller.Status(context.Background(), "hello", h.alice())
				return err
			},
			upstream: true, status: 500,
		},
		{
			name:  "a refused identity",
			setup: func(h *harness) { h.module.handle(answer(http.StatusUnauthorized, "")) },
			call: func(h *harness) error {
				return h.caller.DeleteAccount(context.Background(), "hello", "acc_a", "per_alice")
			},
			upstream: true, status: 401,
		},
		{
			name:  "a refused setup",
			setup: func(h *harness) { h.module.handle(answer(http.StatusBadRequest, `{"error":"unknown field"}`)) },
			call: func(h *harness) error {
				_, err := h.caller.PutSetup(context.Background(), "hello", h.alice(), map[string]string{"x": "y"})
				return err
			},
			upstream: true, status: 400,
		},
		{
			name:  "an answer that is not JSON",
			setup: func(h *harness) { h.module.handle(answer(http.StatusOK, "<html>")) },
			call: func(h *harness) error {
				_, err := h.caller.GetSetup(context.Background(), "hello", h.alice())
				return err
			},
			upstream: true, status: 200,
		},
		{
			name: "a module that is down",
			setup: func(h *harness) {
				down := httptest.NewServer(http.NotFoundHandler())
				down.Close()
				h.registry.put(core.Module{ID: "hello", State: core.ModuleRunning, Upstream: down.URL}, helloManifest())
			},
			call: func(h *harness) error {
				_, err := h.caller.Status(context.Background(), "hello", h.alice())
				return err
			},
			upstream: true, noRequests: true,
		},
		{
			name: "a viewer without an account",
			call: func(h *harness) error {
				_, err := h.caller.Status(context.Background(), "hello", core.Viewer{Person: h.people.people["per_alice"]})
				return err
			},
			noRequests: true,
		},
		{
			name: "a viewer whose person is in another account",
			call: func(h *harness) error {
				_, err := h.caller.GetSetup(context.Background(), "hello", viewerOf(h.people.people["per_alice"], "acc_b"))
				return err
			},
			noRequests: true,
		},
		{
			name:  "a person delete the module refuses",
			setup: func(h *harness) { h.module.handle(answer(http.StatusServiceUnavailable, "")) },
			call: func(h *harness) error {
				return h.caller.DeletePerson(context.Background(), "hello", "acc_a", "per_bob")
			},
			upstream: true, status: 503,
		},
		{
			name:       "a person delete without a person",
			call:       func(h *harness) error { return h.caller.DeletePerson(context.Background(), "hello", "acc_a", "") },
			noRequests: true,
		},
		{
			name:       "a delete without an actor",
			call:       func(h *harness) error { return h.caller.DeleteAccount(context.Background(), "hello", "acc_a", "") },
			noRequests: true,
		},
		{
			name: "an answer whose header is above the cap",
			setup: func(h *harness) {
				h.module.handle(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("X-Padding", strings.Repeat("p", maxModuleHeaderBytes))
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"ok":true,"summary":"fine"}`)
				})
			},
			call: func(h *harness) error {
				_, err := h.caller.Status(context.Background(), "hello", h.alice())
				return err
			},
			upstream: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			if tt.setup != nil {
				tt.setup(h)
			}
			err := tt.call(h)
			require.Error(t, err)
			assert.Equal(t, tt.upstream, errors.Is(err, ErrUpstream), "ErrUpstream: %v", err)
			assert.Equal(t, tt.notFound, errors.Is(err, core.ErrNotFound), "ErrNotFound: %v", err)
			if tt.status != 0 {
				var ue *UpstreamError
				require.ErrorAs(t, err, &ue)
				assert.Equal(t, tt.status, ue.Status)
				assert.Equal(t, core.ModuleID("hello"), ue.Module)
			}
			if tt.noRequests {
				assert.Empty(t, h.module.requests())
			}
		})
	}
}

func TestCallerTimesOut(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{StatusTimeout: 50 * time.Millisecond})
	cancelled := make(chan struct{})
	h.module.handle(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		close(cancelled)
	})
	_, err := h.caller.Status(context.Background(), "hello", h.alice())
	require.ErrorIs(t, err, ErrUpstream)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	wait(t, cancelled, "the module's request to be cancelled")
}

func TestCallerOptionsDefaults(t *testing.T) {
	o := CallerOptions{}.withDefaults()
	assert.Equal(t, CallerOptions{StatusTimeout: 10 * time.Second, SetupTimeout: 90 * time.Second,
		DeleteTimeout: 130 * time.Second}, o)
}
