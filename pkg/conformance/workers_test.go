package conformance

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/devXpro/family-hub/pkg/contract"
)

// releaseRoute adds POST /hub/v1/workers/{id}/release to the module under test: guarded by scope, answering status;
// the body must be the hub's.
func releaseRoute(scope string, status int) faults {
	return faults{extra: func(mux *http.ServeMux, guard func(string, http.Handler) http.Handler) {
		h := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body contract.WorkerRelease
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Reason == "" || r.PathValue("id") == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(status)
		}))
		if scope != "" {
			h = guard(scope, h)
		}
		mux.Handle("POST "+contract.PathWorkerRelease, h)
	}}
}

// withRequests adds the request channel to the module under test besides f's faults: a module with workers asks for
// them over it.
func withRequests(f faults) faults {
	channel := requestsModule(requestsFaults{})
	return faults{extra: func(mux *http.ServeMux, guard func(string, http.Handler) http.Handler) {
		channel.extra(mux, guard)
		if f.extra != nil {
			f.extra(mux, guard)
		}
	}}
}

// TestRunWithWorkers: the worker release checks run only when the manifest declares workers, and a manifest with
// workers declares requests too.
func TestRunWithWorkers(t *testing.T) {
	assert.True(t, run(t, faults{}).OK(), "not declared: not checked")

	m := requestsManifest()
	m.Workers = map[string]contract.Worker{"browser": {Command: []string{"/app/worker"}, Max: 2}}
	r := runWith(t, withRequests(releaseRoute(contract.ScopeWorkers, http.StatusAccepted)), m)
	assert.True(t, r.OK(), r.String())
	names := map[string]bool{}
	for _, c := range r.Checks {
		names[c.Name] = true
	}
	for _, n := range []string{"manifest: workers", "refuse: unsigned worker release",
		"refuse: wrong scope on worker release", "worker release"} {
		assert.True(t, names[n], "%s runs", n)
	}
	assert.True(t, runWith(t, withRequests(releaseRoute(contract.ScopeWorkers, http.StatusNotFound)), m).OK(),
		"404 for a worker the module does not know passes")

	// Workers without requests: the module could not ask for one.
	plain := manifest()
	plain.Workers = m.Workers
	assert.Equal(t, []string{"manifest: workers"}, failed(runWith(t, releaseRoute(contract.ScopeWorkers,
		http.StatusAccepted), plain)))

	tests := []struct {
		name string
		f    faults
		want []string
	}{
		{"release takes anything", releaseRoute("", http.StatusAccepted), []string{
			"refuse: unsigned worker release", "refuse: wrong scope on worker release",
		}},
		{"release takes the status scope", releaseRoute(contract.ScopeStatus, http.StatusAccepted), []string{
			"refuse: wrong scope on worker release", "worker release",
		}},
		{"release answers 200", releaseRoute(contract.ScopeWorkers, http.StatusOK), []string{"worker release"}},
		// Without the endpoint every release is 404: the refusals catch it, since a hub-only path refuses before it routes.
		{"no release endpoint", faults{}, []string{
			"refuse: unsigned worker release", "refuse: wrong scope on worker release",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runWith(t, withRequests(tt.f), m)
			assert.Equal(t, tt.want, failed(r), r.String())
		})
	}
}
