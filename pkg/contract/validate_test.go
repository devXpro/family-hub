package contract

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const validYAML = `
contract: 1
id: school
name: School
description: The school e-diary.
version: "1.2.0"
http:
  port: 8080
  health: /healthz
  mcp: /mcp
tools:
  - name: messages_list
    title: List messages
    access: read
  - name: message_send
    title: Send a message
    description: Sends a message to a teacher.
    access: write
processes:
  worker:
    command: ["/app", "worker"]
storage:
  volume: true
  database: mongo
egress: [portal.example.org, "*.example.org"]
setup:
  - key: login
    label: {en: Login, ru: Login (ru)}
    type: text
    required: true
  - key: password
    label: {en: Password}
    type: secret
secrets: [CAPTCHA_KEY]
limits:
  memory: 1g
  cpus: 1.5
  pids: 512
legacy_rest: true
`

func validManifest(t *testing.T) Manifest {
	t.Helper()
	m, err := Parse([]byte(validYAML))
	require.NoError(t, err)
	return m
}

func TestParse(t *testing.T) {
	m := validManifest(t)
	assert.Equal(t, 1, m.Contract)
	assert.Equal(t, "school", m.ID)
	assert.Equal(t, HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"}, m.HTTP)
	assert.Len(t, m.Tools, 2)
	assert.Equal(t, []string{"/app", "worker"}, m.Processes["worker"].Command)
	assert.Equal(t, Storage{Volume: true, Database: DatabaseMongo}, m.Storage)
	assert.Equal(t, "Login (ru)", m.Setup[0].Label["ru"])
	assert.Equal(t, Limits{Memory: "1g", CPUs: 1.5, PIDs: 512}, m.Limits)
	assert.True(t, m.LegacyREST, "legacy_rest still parses (ignored)")
	assert.Empty(t, Validate(m))
	m, err := Parse([]byte(strings.Replace(validYAML, "legacy_rest: true", "legacy_rest: false", 1)))
	require.NoError(t, err)
	assert.False(t, m.LegacyREST)
	assert.Empty(t, Validate(m))

	m, err = Parse([]byte(strings.Replace(validYAML, "  mcp: /mcp", "  mcp: /mcp\n  api: /app", 1)))
	require.NoError(t, err)
	assert.Equal(t, HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp", API: "/app"}, m.HTTP)
	assert.Empty(t, Validate(m))
	assert.False(t, m.PersonDelete, "person_delete is optional")

	m, err = Parse([]byte(validYAML + "person_delete: true\n"))
	require.NoError(t, err)
	assert.True(t, m.PersonDelete)
	assert.Empty(t, Validate(m))
	_, err = Parse([]byte(validYAML + "person_delete: [true]\n"))
	assert.Error(t, err, "person_delete is a bool")
}

func TestPersonPath(t *testing.T) {
	assert.Equal(t, "/hub/v1/person/per_1", PersonPath("per_1"))
	mux := http.NewServeMux()
	var got string
	mux.HandleFunc("DELETE "+PathPerson, func(w http.ResponseWriter, r *http.Request) {
		got = r.PathValue("person")
		w.WriteHeader(http.StatusNoContent)
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, PersonPath("per_1"), nil))
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, "per_1", got, "PathPerson is a ServeMux pattern")
}

func TestParseRefuses(t *testing.T) {
	tests := []struct {
		name, yaml, want string
	}{
		{"empty", "", "empty document"},
		{"unknown top-level field", validYAML + "extra: 1\n", "field extra not found"},
		{"unknown nested field", strings.Replace(validYAML, "  port: 8080", "  port: 8080\n  host: x", 1), "field host not found"},
		{"wrong type", strings.Replace(validYAML, "contract: 1", "contract: one", 1), "cannot unmarshal"},
		{"string as bool", strings.Replace(validYAML, "volume: true", "volume: \"true\"", 1), "cannot unmarshal"},
		{"list as map", strings.Replace(validYAML, "secrets: [CAPTCHA_KEY]", "secrets: {a: b}", 1), "cannot unmarshal"},
		{"duplicate key", validYAML + "id: other\n", "already defined"},
		{"two documents", validYAML + "---\nid: x\n", "more than one YAML document"},
		{"too big", strings.Repeat("#", MaxManifestBytes+1), "larger than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(m *Manifest)
		code   string
		field  string
	}{
		{"contract version", func(m *Manifest) { m.Contract = 2 }, "contract", "contract"},
		{"id too short", func(m *Manifest) { m.ID = "a" }, "id", "id"},
		{"id upper case", func(m *Manifest) { m.ID = "School" }, "id", "id"},
		{"id starts with digit", func(m *Manifest) { m.ID = "1school" }, "id", "id"},
		{"id reserved db suffix", func(m *Manifest) { m.ID = "notes-db" }, "id", "id"},
		{"id is only the db suffix", func(m *Manifest) { m.ID = "a-db" }, "id", "id"},
		{"id too long", func(m *Manifest) { m.ID = "a" + strings.Repeat("b", 31) }, "id", "id"},
		{"name empty", func(m *Manifest) { m.Name = " " }, "name", "name"},
		{"name too long", func(m *Manifest) { m.Name = strings.Repeat("é", 41) }, "name", "name"},
		{"description too long", func(m *Manifest) { m.Description = strings.Repeat("x", 201) }, "description", "description"},
		{"port too low", func(m *Manifest) { m.HTTP.Port = 80 }, "http.port", "http.port"},
		{"port too high", func(m *Manifest) { m.HTTP.Port = 70000 }, "http.port", "http.port"},
		{"health relative", func(m *Manifest) { m.HTTP.Health = "healthz" }, "http.health", "http.health"},
		{"health empty", func(m *Manifest) { m.HTTP.Health = "" }, "http.health", "http.health"},
		{"health with query", func(m *Manifest) { m.HTTP.Health = "/h?x=1" }, "http.health", "http.health"},
		{"mcp dot segment", func(m *Manifest) { m.HTTP.MCP = "/a/../mcp" }, "http.mcp", "http.mcp"},
		{"mcp double slash", func(m *Manifest) { m.HTTP.MCP = "//mcp" }, "http.mcp", "http.mcp"},
		{"mcp under hub", func(m *Manifest) { m.HTTP.MCP = "/hub/mcp" }, "http.mcp", "http.mcp"},
		{"health is hub", func(m *Manifest) { m.HTTP.Health = "/hub" }, "http.health", "http.health"},
		{"mcp equals health", func(m *Manifest) { m.HTTP.MCP = "/healthz" }, "http.mcp", "http.mcp"},
		{"no tools", func(m *Manifest) { m.Tools = nil }, "tools", "tools"},
		{"too many tools", func(m *Manifest) {
			m.Tools = make([]Tool, 201)
			for i := range m.Tools {
				m.Tools[i] = Tool{Name: "t" + strings.Repeat("a", i%50) + string(rune('a'+i/50)), Access: AccessRead}
			}
		}, "tools", "tools"},
		{"tool name", func(m *Manifest) { m.Tools[0].Name = "Messages" }, "tool.name", "tools[0].name"},
		{"tool name dash", func(m *Manifest) { m.Tools[0].Name = "messages-list" }, "tool.name", "tools[0].name"},
		{"tool duplicate", func(m *Manifest) { m.Tools[1].Name = m.Tools[0].Name }, "tool.duplicate", "tools[1].name"},
		{"tool access", func(m *Manifest) { m.Tools[1].Access = "admin" }, "tool.access", "tools[1].access"},
		{"id is the bundle's", func(m *Manifest) { m.ID = BundleID }, "id", "id"},
		{"namespace upper case", func(m *Manifest) { m.Namespace = "School" }, "namespace", "namespace"},
		{"namespace too short", func(m *Manifest) { m.Namespace = "s" }, "namespace", "namespace"},
		{"namespace underscore", func(m *Manifest) { m.Namespace = "my_school" }, "namespace", "namespace"},
		{"namespace dash", func(m *Manifest) { m.Namespace = "my-school" }, "namespace", "namespace"},
		{"namespace too long", func(m *Manifest) { m.Namespace = "s" + strings.Repeat("x", 21) }, "namespace", "namespace"},
		{"bundle name too long", func(m *Manifest) { m.Tools[1].Name = "m" + strings.Repeat("x", 57) },
			"tool.bundle_name", "tools[1].name"},
		{"process name", func(m *Manifest) { m.Processes = map[string]Process{"Worker": {Command: []string{"x"}}} }, "process.name", "processes.Worker"},
		{"process command", func(m *Manifest) { m.Processes = map[string]Process{"worker": {}} }, "process.command", "processes.worker.command"},
		{"process empty argv0", func(m *Manifest) { m.Processes = map[string]Process{"worker": {Command: []string{""}}} }, "process.command", "processes.worker.command"},
		{"database", func(m *Manifest) { m.Storage.Database = "mysql" }, "storage.database", "storage.database"},
		{"egress ip", func(m *Manifest) { m.Egress = []string{"10.0.0.1"} }, "egress", "egress[0]"},
		{"egress url", func(m *Manifest) { m.Egress = []string{"https://x.pl"} }, "egress", "egress[0]"},
		{"egress upper", func(m *Manifest) { m.Egress = []string{"X.pl"} }, "egress", "egress[0]"},
		{"egress bare star", func(m *Manifest) { m.Egress = []string{"*"} }, "egress", "egress[0]"},
		{"egress inner star", func(m *Manifest) { m.Egress = []string{"a.*.pl"} }, "egress", "egress[0]"},
		{"setup key", func(m *Manifest) { m.Setup[0].Key = "Login" }, "setup.key", "setup[0].key"},
		{"setup duplicate", func(m *Manifest) { m.Setup[1].Key = "login" }, "setup.duplicate", "setup[1].key"},
		{"setup type", func(m *Manifest) { m.Setup[0].Type = "password" }, "setup.type", "setup[0].type"},
		{"setup label en", func(m *Manifest) { m.Setup[0].Label = map[string]string{"ru": "Login (ru)"} }, "setup.label", "setup[0].label"},
		{"secret name", func(m *Manifest) { m.Secrets = []string{"captcha"} }, "secret.name", "secrets[0]"},
		{"secret kek", func(m *Manifest) { m.Secrets = []string{"HUB_KEK"} }, "secret.reserved", "secrets[0]"},
		{"secret db url", func(m *Manifest) { m.Secrets = []string{"HUB_DB_URL"} }, "secret.reserved", "secrets[0]"},
		{"secret duplicate", func(m *Manifest) { m.Secrets = []string{"A", "A"} }, "secret.duplicate", "secrets[1]"},
		{"memory format", func(m *Manifest) { m.Limits.Memory = "1.5g" }, "limits.memory", "limits.memory"},
		{"memory cap", func(m *Manifest) { m.Limits.Memory = "3g" }, "limits.memory", "limits.memory"},
		{"memory zero", func(m *Manifest) { m.Limits.Memory = "0" }, "limits.memory", "limits.memory"},
		{"cpus cap", func(m *Manifest) { m.Limits.CPUs = 2.5 }, "limits.cpus", "limits.cpus"},
		{"cpus negative", func(m *Manifest) { m.Limits.CPUs = -1 }, "limits.cpus", "limits.cpus"},
		{"pids cap", func(m *Manifest) { m.Limits.PIDs = 1025 }, "limits.pids", "limits.pids"},
		{"api relative", func(m *Manifest) { m.HTTP.API = "api" }, "http.api", "http.api"},
		{"api root", func(m *Manifest) { m.HTTP.API = "/" }, "http.api", "http.api"},
		{"api trailing slash", func(m *Manifest) { m.HTTP.API = "/app/" }, "http.api", "http.api"},
		{"api dot segment", func(m *Manifest) { m.HTTP.API = "/app/.." }, "http.api", "http.api"},
		{"api under hub", func(m *Manifest) { m.HTTP.API = "/hub/api" }, "http.api", "http.api"},
		{"api is mcp", func(m *Manifest) { m.HTTP.API = "/mcp" }, "http.api", "http.api"},
		{"api below mcp", func(m *Manifest) { m.HTTP.API = "/mcp/app" }, "http.api", "http.api"},
		{"api above mcp", func(m *Manifest) { m.HTTP.MCP = "/x/mcp"; m.HTTP.API = "/x" }, "http.api", "http.api"},
		{"api is health", func(m *Manifest) { m.HTTP.API = "/healthz" }, "http.api", "http.api"},
		{"api above health", func(m *Manifest) { m.HTTP.Health = "/app/healthz"; m.HTTP.API = "/app" }, "http.api", "http.api"},
		{"api with a hub api id", func(m *Manifest) { m.ID = "account"; m.HTTP.API = "/app" }, "http.api", "id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := validManifest(t)
			tt.mutate(&m)
			ps := Validate(m)
			require.Len(t, ps, 1, "problems: %v", ps)
			assert.Equal(t, tt.code, ps[0].Code)
			assert.Equal(t, tt.field, ps[0].Field)
			assert.NotEmpty(t, ps[0].Message)
		})
	}
}

func TestValidateAccepts(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(m *Manifest)
	}{
		{"minimal", func(m *Manifest) {
			*m = Manifest{Contract: 1, ID: "ab", Name: "A", HTTP: HTTP{Port: 1024, Health: "/", MCP: "/mcp"},
				Tools: []Tool{{Name: "a", Access: AccessRead}}}
		}},
		{"postgres", func(m *Manifest) { m.Storage.Database = DatabasePostgres }},
		{"no database", func(m *Manifest) { m.Storage = Storage{} }},
		{"200 tools", func(m *Manifest) {
			m.Tools = make([]Tool, 200)
			for i := range m.Tools {
				m.Tools[i] = Tool{Name: "t_" + strings.Repeat("a", i%50) + string(rune('a'+i/50)), Access: AccessWrite}
			}
		}},
		{"limits at caps", func(m *Manifest) { m.Limits = Limits{Memory: "2048M", CPUs: 2, PIDs: 1024} }},
		{"memory in bytes", func(m *Manifest) { m.Limits.Memory = "1073741824" }},
		{"name of 40 runes", func(m *Manifest) { m.Name = strings.Repeat("é", 40) }},
		{"nested paths", func(m *Manifest) { m.HTTP.Health = "/x/health"; m.HTTP.MCP = "/x/mcp/" }},
		{"hubx is not hub", func(m *Manifest) { m.HTTP.MCP = "/hubx" }},
		{"single-label egress", func(m *Manifest) { m.Egress = []string{"example", "a-b.c0"} }},
		{"api", func(m *Manifest) { m.HTTP.API = "/app" }},
		{"api without legacy rest", func(m *Manifest) { m.LegacyREST = false; m.HTTP.API = "/api" }},
		{"api beside legacy rest", func(m *Manifest) { m.HTTP.API = "/api/v2" }},
		// legacy_rest is ignored, so /api/v1 is the module's own like any other path.
		{"api above legacy rest", func(m *Manifest) { m.HTTP.API = "/api" }},
		{"api below legacy rest", func(m *Manifest) { m.HTTP.API = "/api/v1/app" }},
		{"api is the old legacy rest path", func(m *Manifest) { m.HTTP.API = "/api/v1" }},
		{"api below health", func(m *Manifest) { m.HTTP.Health = "/"; m.HTTP.API = "/api/v2" }},
		{"api id like a hub api name", func(m *Manifest) { m.ID = "accounts"; m.HTTP.API = "/app" }},
		{"hub api id without api", func(m *Manifest) { m.ID = "account" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := validManifest(t)
			tt.mutate(&m)
			assert.Empty(t, Validate(m))
		})
	}
}

func TestValidateCollectsEverything(t *testing.T) {
	ps := Validate(Manifest{})
	codes := make([]string, 0, len(ps))
	for _, p := range ps {
		codes = append(codes, p.Code)
	}
	assert.Equal(t, []string{"contract", "id", "name", "http.port", "http.health", "http.mcp", "tools"}, codes)
}

func TestMemoryBytes(t *testing.T) {
	for in, want := range map[string]int64{"512m": 512 << 20, "1g": 1 << 30, "2G": 2 << 30, "64k": 64 << 10, "100": 100} {
		got, err := MemoryBytes(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "m", "1.5g", "1gb", "-1m", " 1g"} {
		_, err := MemoryBytes(in)
		assert.Error(t, err, in)
	}
}

func TestProblemString(t *testing.T) {
	assert.Equal(t, "id: id: must match x", Problem{Code: "id", Field: "id", Message: "must match x"}.String())
	assert.Equal(t, "tools: none", Problem{Code: "tools", Message: "none"}.String())
}
