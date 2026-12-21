package contract

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const workersYAML = validYAML + `
requests: true
workers:
  browser:
    command: ["/app/worker", "--display", ":99"]
    max: 4
    limits: {memory: 1536m, cpus: 1.5, pids: 512}
    shm: 512m
    tmpfs: 2g
`

func workersManifest(t *testing.T) Manifest {
	t.Helper()
	m, err := Parse([]byte(workersYAML))
	require.NoError(t, err)
	return m
}

// The manifest's workers parse, validate and survive the JSON the deployer hands the hub.
func TestWorkersParse(t *testing.T) {
	m := workersManifest(t)
	require.Empty(t, Validate(m))
	w := m.Workers["browser"]
	assert.Equal(t, Worker{Command: []string{"/app/worker", "--display", ":99"}, Max: 4,
		Limits: Limits{Memory: "1536m", CPUs: 1.5, PIDs: 512}, Shm: "512m", Tmpfs: "2g"}, w)

	data, err := json.Marshal(m)
	require.NoError(t, err)
	var back Manifest
	require.NoError(t, json.Unmarshal(data, &back))
	assert.Equal(t, m.Workers, back.Workers)

	// A module without workers has none, and its JSON has no workers field.
	plain := validManifest(t)
	assert.Nil(t, plain.Workers)
	data, err = json.Marshal(plain)
	require.NoError(t, err)
	assert.NotContains(t, string(data), `"workers"`)

	_, err = Parse([]byte(validYAML + "workers:\n  browser:\n    command: [x]\n    max: 1\n    ports: [80]\n"))
	require.Error(t, err, "an unknown field of a worker is refused")
}

func TestWorkerSizes(t *testing.T) {
	got, err := Worker{Command: []string{"x"}, Max: 1}.Sizes()
	require.NoError(t, err)
	assert.Equal(t, WorkerSizes{MemoryBytes: 512 << 20, CPUs: 1, PIDs: 256, ShmBytes: 64 << 20, TmpfsBytes: 256 << 20},
		got, "the defaults")

	got, err = workersManifest(t).Workers["browser"].Sizes()
	require.NoError(t, err)
	assert.Equal(t, WorkerSizes{MemoryBytes: 1536 << 20, CPUs: 1.5, PIDs: 512, ShmBytes: 512 << 20, TmpfsBytes: 2 << 30}, got)

	got, err = Worker{Limits: Limits{Memory: "4g", CPUs: 2, PIDs: 2048}, Shm: "2g", Tmpfs: "8g"}.Sizes()
	require.NoError(t, err)
	assert.Equal(t, WorkerSizes{MemoryBytes: 4 << 30, CPUs: 2, PIDs: 2048, ShmBytes: 2 << 30, TmpfsBytes: 8 << 30}, got,
		"every cap is allowed")

	for _, w := range []Worker{
		{Limits: Limits{Memory: "5g"}}, {Limits: Limits{Memory: "0"}}, {Limits: Limits{Memory: "1.5g"}},
		{Limits: Limits{CPUs: 2.5}}, {Limits: Limits{CPUs: -1}}, {Limits: Limits{PIDs: 2049}}, {Limits: Limits{PIDs: -1}},
		{Shm: "32m"}, {Shm: "3g"}, {Shm: "big"}, {Tmpfs: "63m"}, {Tmpfs: "9g"},
	} {
		_, err := w.Sizes()
		assert.Error(t, err, "%+v", w)
	}
}

func TestValidateWorkers(t *testing.T) {
	one := func(w Worker) func(m *Manifest) {
		return func(m *Manifest) { m.Workers = map[string]Worker{"browser": w} }
	}
	ok := Worker{Command: []string{"/app/worker"}, Max: 2}
	with := func(edit func(w *Worker)) Worker {
		w := ok
		edit(&w)
		return w
	}
	tests := []struct {
		name   string
		mutate func(m *Manifest)
		code   string
		field  string
	}{
		{"name upper case", func(m *Manifest) { m.Workers = map[string]Worker{"Browser": ok} }, "worker.name", "workers.Browser"},
		{"name underscore", func(m *Manifest) { m.Workers = map[string]Worker{"web_browser": ok} }, "worker.name", "workers.web_browser"},
		{"name of 22 characters", func(m *Manifest) { m.Workers = map[string]Worker{"babcdefghijklmnopqrstu": ok} },
			"worker.name", "workers.babcdefghijklmnopqrstu"},
		{"no command", one(with(func(w *Worker) { w.Command = nil })), "worker.command", "workers.browser.command"},
		{"empty argv0", one(with(func(w *Worker) { w.Command = []string{""} })), "worker.command", "workers.browser.command"},
		{"max zero", one(with(func(w *Worker) { w.Max = 0 })), "worker.max", "workers.browser.max"},
		{"max above 16", one(with(func(w *Worker) { w.Max = 17 })), "worker.max", "workers.browser.max"},
		{"max negative", one(with(func(w *Worker) { w.Max = -1 })), "worker.max", "workers.browser.max"},
		{"memory above 4g", one(with(func(w *Worker) { w.Limits.Memory = "4097m" })), "worker.limits", "workers.browser.limits.memory"},
		{"memory zero", one(with(func(w *Worker) { w.Limits.Memory = "0" })), "worker.limits", "workers.browser.limits.memory"},
		{"memory format", one(with(func(w *Worker) { w.Limits.Memory = "1.5g" })), "worker.limits", "workers.browser.limits.memory"},
		{"cpus above 2", one(with(func(w *Worker) { w.Limits.CPUs = 2.01 })), "worker.limits", "workers.browser.limits.cpus"},
		{"cpus negative", one(with(func(w *Worker) { w.Limits.CPUs = -0.5 })), "worker.limits", "workers.browser.limits.cpus"},
		{"pids above 2048", one(with(func(w *Worker) { w.Limits.PIDs = 2049 })), "worker.limits", "workers.browser.limits.pids"},
		{"shm below 64m", one(with(func(w *Worker) { w.Shm = "32m" })), "worker.shm", "workers.browser.shm"},
		{"shm above 2g", one(with(func(w *Worker) { w.Shm = "2049m" })), "worker.shm", "workers.browser.shm"},
		{"shm format", one(with(func(w *Worker) { w.Shm = "half" })), "worker.shm", "workers.browser.shm"},
		{"tmpfs below 64m", one(with(func(w *Worker) { w.Tmpfs = "1m" })), "worker.tmpfs", "workers.browser.tmpfs"},
		{"tmpfs above 8g", one(with(func(w *Worker) { w.Tmpfs = "9g" })), "worker.tmpfs", "workers.browser.tmpfs"},
		{"five kinds", func(m *Manifest) {
			m.Workers = map[string]Worker{}
			for i := range 5 {
				m.Workers["w"+strconv.Itoa(i)] = ok
			}
		}, "workers", "workers"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := validManifest(t)
			m.Requests = true
			tt.mutate(&m)
			ps := Validate(m)
			require.Len(t, ps, 1, "problems: %v", ps)
			assert.Equal(t, tt.code, ps[0].Code)
			assert.Equal(t, tt.field, ps[0].Field)
			assert.NotEmpty(t, ps[0].Message)
		})
	}

	accepts := []struct {
		name   string
		mutate func(m *Manifest)
	}{
		{"one of each bound", one(Worker{Command: []string{"x"}, Max: 16,
			Limits: Limits{Memory: "4g", CPUs: 2, PIDs: 2048}, Shm: "64m", Tmpfs: "8g"})},
		{"the lower bounds", one(Worker{Command: []string{"x"}, Max: 1, Shm: "2g", Tmpfs: "64m"})},
		{"the name of a process too", func(m *Manifest) {
			// Workers and processes are named apart: a worker's container is fh-mod-<id>.<worker id>.
			m.Workers = map[string]Worker{"worker": ok}
		}},
		{"four kinds", func(m *Manifest) {
			m.Workers = map[string]Worker{"a": ok, "b": ok, "c": ok, "d": ok}
		}},
		{"none", func(m *Manifest) { m.Workers = map[string]Worker{} }},
	}
	for _, tt := range accepts {
		t.Run("accepts "+tt.name, func(t *testing.T) {
			m := validManifest(t)
			m.Requests = true
			tt.mutate(&m)
			assert.Empty(t, Validate(m))
		})
	}
}

// A module asks for its workers over the request channel: workers need requests: true, and requests alone is fine.
func TestWorkersNeedRequests(t *testing.T) {
	m := validManifest(t)
	m.Workers = map[string]Worker{"browser": {Command: []string{"/app/worker"}, Max: 2}}
	ps := Validate(m)
	require.Len(t, ps, 1, "problems: %v", ps)
	assert.Equal(t, Problem{Code: "workers.requests", Field: "requests",
		Message: "must be true with workers: a module asks for its workers over the request channel"}, ps[0])

	m.Requests = true
	assert.Empty(t, Validate(m))
	m.Workers = nil
	assert.Empty(t, Validate(m), "the request channel without workers (live sessions)")

	_, err := Parse([]byte(validYAML + "workers:\n  browser:\n    command: [x]\n    max: 1\n"))
	require.NoError(t, err, "Parse reads it; Validate refuses it")
}

// One manifest with every kind of bad worker reports each of them, in the order of the kinds' names.
func TestValidateWorkersCollectsEverything(t *testing.T) {
	m := validManifest(t)
	m.Requests = true
	m.Workers = map[string]Worker{
		"a": {Max: 0, Shm: "1m", Tmpfs: "1m", Limits: Limits{Memory: "9g", CPUs: 3, PIDs: 4096}},
		"B": {Command: []string{"x"}, Max: 1},
	}
	var got []string
	for _, p := range Validate(m) {
		got = append(got, p.Code+" "+p.Field)
	}
	assert.Equal(t, []string{
		"worker.name workers.B",
		"worker.command workers.a.command",
		"worker.max workers.a.max",
		"worker.limits workers.a.limits.memory",
		"worker.limits workers.a.limits.cpus",
		"worker.limits workers.a.limits.pids",
		"worker.shm workers.a.shm",
		"worker.tmpfs workers.a.tmpfs",
	}, got)
}

func TestWorkerReleasePath(t *testing.T) {
	assert.Equal(t, "/hub/v1/workers/w-0123456789abcdef/release", WorkerReleasePath("w-0123456789abcdef"))
}
