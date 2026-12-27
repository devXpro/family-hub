package conformance

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/devXpro/family-hub/pkg/contract"
)

// requestsFaults break one rule of the request channel each.
type requestsFaults struct {
	pollUnsigned   bool   // GET /hub/v1/requests takes any request
	pollBody       string // overrides the answer of the poll
	resultUnsigned bool
	resultStatus   int // overrides the 204 of a result
}

func requestsModule(q requestsFaults) faults {
	return faults{extra: func(mux *http.ServeMux, guard func(string, http.Handler) http.Handler) {
		poll := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			body := `{"requests":[{"id":"r-0123456789abcdef","op":"live.create","args":{"account":"acc_1"}}]}`
			if q.pollBody != "" {
				body = q.pollBody
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		})
		if q.pollUnsigned {
			mux.Handle("GET "+contract.PathRequests, poll)
		} else {
			mux.Handle("GET "+contract.PathRequests, guard(contract.ScopeRequests, poll))
		}
		result := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			code := http.StatusNoContent
			if q.resultStatus != 0 {
				code = q.resultStatus
			}
			w.WriteHeader(code)
		})
		if q.resultUnsigned {
			mux.Handle("POST "+contract.PathRequestResult, result)
		} else {
			mux.Handle("POST "+contract.PathRequestResult, guard(contract.ScopeRequests, result))
		}
	}}
}

func requestsManifest() contract.Manifest {
	m := manifest()
	m.Requests = true
	return m
}

func TestRunRequests(t *testing.T) {
	r := runWith(t, requestsModule(requestsFaults{}), requestsManifest())
	assert.True(t, r.OK(), r.String())
	assert.Len(t, r.Checks, 24+6)
	for _, name := range []string{"refuse: unsigned requests", "refuse: wrong scope on requests",
		"refuse: requests with a person", "requests: poll", "refuse: unsigned request result", "requests: result"} {
		assert.Contains(t, r.String(), "PASS "+name+"\n")
	}

	t.Run("an empty poll", func(t *testing.T) {
		r := runWith(t, requestsModule(requestsFaults{pollBody: `{"requests":[]}`}), requestsManifest())
		assert.True(t, r.OK(), r.String())
	})
	t.Run("not declared, not asked", func(t *testing.T) {
		r := runWith(t, requestsModule(requestsFaults{pollUnsigned: true}), manifest())
		assert.True(t, r.OK(), r.String())
		assert.NotContains(t, r.String(), "requests")
	})
}

func TestRunCatchesRequests(t *testing.T) {
	req := func(extra string) string {
		return `{"requests":[{"id":"r-0123456789abcdef","op":"live.create"` + extra + `}]}`
	}
	many := make([]string, contract.RequestsMaxBatch+1)
	for i := range many {
		many[i] = `{"id":"r-0123456789abcd` + string(rune('a'+i/16)) + string("0123456789abcdef"[i%16]) + `","op":"x.y"}`
	}
	tests := []struct {
		name string
		q    requestsFaults
		want []string
	}{
		{"poll unsigned", requestsFaults{pollUnsigned: true}, []string{"refuse: unsigned requests",
			"refuse: wrong scope on requests", "refuse: requests with a person"}},
		{"poll is not JSON", requestsFaults{pollBody: `nope`}, []string{"requests: poll"}},
		{"poll answers null", requestsFaults{pollBody: `{"requests":null}`}, []string{"requests: poll"}},
		{"a request with a bad id", requestsFaults{pollBody: req(`,"id":"req-1"`)}, []string{"requests: poll"}},
		{"a request without an op", requestsFaults{pollBody: req(`,"op":""`)}, []string{"requests: poll"}},
		{"args that are no object", requestsFaults{pollBody: req(`,"args":[1]`)}, []string{"requests: poll"}},
		{"args too long", requestsFaults{pollBody: req(`,"args":{"x":"` + strings.Repeat("a", contract.RequestMaxArgs) + `"}`)},
			[]string{"requests: poll"}},
		{"one id twice", requestsFaults{pollBody: `{"requests":[{"id":"r-0123456789abcdef","op":"x.y"},` +
			`{"id":"r-0123456789abcdef","op":"x.y"}]}`}, []string{"requests: poll"}},
		{"too many at once", requestsFaults{pollBody: `{"requests":[` + strings.Join(many, ",") + `]}`},
			[]string{"requests: poll"}},
		{"result unsigned", requestsFaults{resultUnsigned: true}, []string{"refuse: unsigned request result"}},
		{"result 404 for an unknown id", requestsFaults{resultStatus: http.StatusNotFound}, []string{"requests: result"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runWith(t, requestsModule(tt.q), requestsManifest())
			assert.False(t, r.OK())
			assert.Equal(t, tt.want, failed(r), r.String())
		})
	}
}

// TestCheckItemLive: an alert may name a live session, nothing else may, and never with a url.
func TestCheckItemLive(t *testing.T) {
	base := contract.OutboxItem{ID: "n-1", Account: "acc_1", Person: "per_1", Kind: contract.NotifyAlert,
		Title: "Help", CreatedAt: "2026-12-01T10:00:00Z", Live: &contract.LiveRef{Session: "l-0123456789abcdef"}}
	kinds := []string{contract.NotifyAlert, contract.NotifyCall}
	assert.NoError(t, checkItem(base, kinds))
	withURL := base
	withURL.URL = "https://example.com"
	assert.ErrorContains(t, checkItem(withURL, kinds), "not both")
	bad := base
	bad.Live = &contract.LiveRef{Session: "session-1"}
	assert.ErrorContains(t, checkItem(bad, kinds), "live.session")
	call := base
	call.Kind = contract.NotifyCall
	assert.ErrorContains(t, checkItem(call, kinds), "alerts only")
}
