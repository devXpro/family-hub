package conformance

import (
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/devXpro/family-hub/pkg/contract"
)

func usageModule(body string, unguarded bool) faults {
	return faults{extra: func(mux *http.ServeMux, guard func(string, http.Handler) http.Handler) {
		h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		})
		if unguarded {
			mux.Handle("GET "+contract.PathUsage, h)
		} else {
			mux.Handle("GET "+contract.PathUsage, guard(contract.ScopeUsage, h))
		}
	}}
}

func usageManifest() contract.Manifest {
	m := manifest()
	m.Usage = true
	return m
}

const goodUsage = `{"accounts":[{"account":"acc_1","bytes":1200000},{"account":"acc_2","bytes":0}],"shared":4096}`

func TestRunUsage(t *testing.T) {
	r := runWith(t, usageModule(goodUsage, false), usageManifest())
	assert.True(t, r.OK(), r.String())
	for _, name := range []string{"refuse: unsigned usage", "refuse: wrong scope on usage",
		"refuse: usage with a person", "usage: report"} {
		assert.Contains(t, r.String(), "PASS "+name+"\n")
	}
	t.Run("nothing kept", func(t *testing.T) {
		r := runWith(t, usageModule(`{"accounts":[],"shared":0}`, false), usageManifest())
		assert.True(t, r.OK(), r.String())
	})
	t.Run("not declared, not asked", func(t *testing.T) {
		r := runWith(t, usageModule(goodUsage, true), manifest())
		assert.True(t, r.OK(), r.String())
		assert.NotContains(t, r.String(), "usage")
	})
}

func TestRunCatchesUsage(t *testing.T) {
	tests := []struct {
		name, body string
		unguarded  bool
		want       []string
	}{
		{"unguarded", goodUsage, true, []string{"refuse: unsigned usage", "refuse: wrong scope on usage",
			"refuse: usage with a person"}},
		{"null accounts", `{"accounts":null,"shared":0}`, false, []string{"usage: report"}},
		{"no accounts", `{"shared":0}`, false, []string{"usage: report"}},
		{"no account id", `{"accounts":[{"bytes":1}],"shared":0}`, false, []string{"usage: report"}},
		{"an account twice", `{"accounts":[{"account":"a","bytes":1},{"account":"a","bytes":2}],"shared":0}`, false,
			[]string{"usage: report"}},
		{"negative bytes", `{"accounts":[{"account":"a","bytes":-1}],"shared":0}`, false, []string{"usage: report"}},
		{"negative shared", `{"accounts":[],"shared":-5}`, false, []string{"usage: report"}},
		{"not JSON", `nope`, false, []string{"usage: report"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runWith(t, usageModule(tt.body, tt.unguarded), usageManifest())
			assert.Equal(t, tt.want, failed(r), r.String())
		})
	}
}
