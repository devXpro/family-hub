package contract

// docs/snippets/requests-vector.json holds the shapes of the request channel that the Python and Ruby snippets
// (requests.py, requests.rb) test themselves against: request ids of the contract's form and not, a request, a poll's
// answer and results, all written by the Go types. TestRequestsVector checks that the file is exactly what they make.
// After a change of the types: go test ./pkg/contract -run TestRequestsVector -update-requests

import (
	"encoding/json"
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateRequestsVector = flag.Bool("update-requests", false, "write docs/snippets/requests-vector.json")

const requestsVectorPath = "../../docs/snippets/requests-vector.json"

func requestsVector(t *testing.T) []byte {
	t.Helper()
	raw := func(v any) json.RawMessage {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		return b
	}
	args := LiveCreate{Account: "acc_aaaaaaaaaaaaaaaa", Person: "per_aaaaaaaaaaaaaaaa", TTL: 900, Title: "Shop: captcha"}
	session := "l-0123456789abcdef"
	doc := map[string]any{
		"comment": "Shapes of the request channel for requests.py and requests.rb, written by pkg/contract's Go types; " +
			"TestRequestsVector makes this file and checks it.",
		"ids": map[string][]string{
			"valid":   {"r-0123456789abcdef", "r-ffffffffffffffff"},
			"invalid": {"r-0123456789ABCDEF", "r-0123", "x-0123456789abcdef", "r-0123456789abcdef0", "../status"},
		},
		"request": map[string]any{"op": OpLiveCreate, "args": args},
		"poll": Requests{Requests: []Request{{ID: "r-0123456789abcdef", Op: OpLiveCreate, Args: raw(args)},
			{ID: "r-ffffffffffffffff", Op: OpLiveDelete, Args: raw(LiveDelete{Session: session})}}},
		"created": RequestResult{Status: 201, Result: raw(LiveCreated{Session: session,
			ExpiresAt: "2026-12-21T21:15:00Z", Path: LiveViewerPath("browser", session)})},
		"unknown_op": RequestResult{Status: 400, Error: RequestUnknownOp},
		"too_many":   RequestResult{Status: 429, Error: LiveErrTooMany, Result: raw(LiveLimit{Limit: LivePerPerson})},
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	require.NoError(t, err)
	return append(out, '\n')
}

func TestRequestsVector(t *testing.T) {
	want := requestsVector(t)
	if *updateRequestsVector {
		require.NoError(t, os.WriteFile(requestsVectorPath, want, 0o644)) //nolint:gosec // G306: a published test vector
	}
	got, err := os.ReadFile(requestsVectorPath)
	require.NoError(t, err)
	require.Equal(t, string(want), string(got), "docs/snippets/requests-vector.json is not what the Go types make; "+
		"run go test ./pkg/contract -run TestRequestsVector -update-requests")

	var v struct {
		IDs struct {
			Valid   []string `json:"valid"`
			Invalid []string `json:"invalid"`
		} `json:"ids"`
		Poll    Requests      `json:"poll"`
		Created RequestResult `json:"created"`
	}
	require.NoError(t, json.Unmarshal(got, &v))
	for _, id := range v.IDs.Valid {
		assert.Regexp(t, RequestIDPattern, id)
	}
	for _, id := range v.IDs.Invalid {
		assert.NotRegexp(t, RequestIDPattern, id)
	}
	require.Len(t, v.Poll.Requests, 2)
	assert.LessOrEqual(t, len(v.Poll.Requests), RequestsMaxBatch)
	var created LiveCreated
	require.NoError(t, json.Unmarshal(v.Created.Result, &created))
	assert.Regexp(t, LiveSessionPattern, created.Session)
	assert.True(t, v.Created.OK())
}
