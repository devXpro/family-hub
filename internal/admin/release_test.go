package admin_test

// The superadmin sees whether a module has an update, and deploys a release by its tag.

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
)

func TestModuleRelease(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	e.module("school", core.Visibility{All: true})
	tok := e.session(root, false) // a read: no step-up
	want := deployapi.Release{Module: "school", State: deployapi.ReleaseUpdate, Update: true,
		Installed: deployapi.ReleaseRef{Commit: strings.Repeat("a", 40), Tag: "v1.0.0", Version: "1.0.0"},
		Latest: &deployapi.ReleaseRef{Commit: strings.Repeat("b", 40), Tag: "v1.1.0", Version: "1.1.0",
			URL: "https://github.com/example/school/releases/tag/v1.1.0"},
		CheckedAt: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	e.dep.SetRelease(want)

	w := e.do(http.MethodGet, "/api/admin/modules/school/release", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, want, decodeJSON[deployapi.Release](t, w))
	assert.JSONEq(t, `{"module":"school","state":"update","update":true,
		"installed":{"commit":"`+strings.Repeat("a", 40)+`","tag":"v1.0.0","version":"1.0.0"},
		"latest":{"commit":"`+strings.Repeat("b", 40)+`","tag":"v1.1.0","version":"1.1.0",
			"url":"https://github.com/example/school/releases/tag/v1.1.0"},
		"checked_at":"2026-11-29T12:00:00Z"}`, w.Body.String(), "the wire form the SPA reads")
	assert.Contains(t, e.dep.Calls(), "Release school refresh=false")

	w = e.do(http.MethodGet, "/api/admin/modules/school/release?refresh=1", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, e.dep.Calls(), "Release school refresh=true", "«Проверить снова» reads the repo again")

	calls := len(e.dep.Calls())
	w = e.do(http.MethodGet, "/api/admin/modules/school/release?refresh=yes", nil, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	w = e.do(http.MethodGet, "/api/admin/modules/Bad%20Id/release", nil, tok)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Len(t, e.dep.Calls(), calls, "refused before the deployer")

	// A module the deployer does not have is 404; a repo it cannot read is the state unknown, 200.
	w = e.do(http.MethodGet, "/api/admin/modules/photos/release", nil, tok)
	assert.Equal(t, http.StatusNotFound, w.Code)
	e.dep.SetRelease(deployapi.Release{Module: "school", State: deployapi.ReleaseUnknown, Message: "git clone: timed out"})
	w = e.do(http.MethodGet, "/api/admin/modules/school/release", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, deployapi.ReleaseUnknown, decodeJSON[deployapi.Release](t, w).State)

	// A deployer that does not answer is 502, as for every other module route.
	e.dep.SetErr("Release", errors.New("dial unix /run/family-hub/deployer.sock: connection refused"))
	w = e.do(http.MethodGet, "/api/admin/modules/school/release", nil, tok)
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.Equal(t, "upstream", errCode(t, w))
	assert.NotContains(t, w.Body.String(), "deployer.sock")
}

func TestDeployByTag(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	acc, _ := e.account("Kowalscy", "Alice", false)
	e.module("school", core.Visibility{All: true})
	e.enable(acc.ID, "school", true)
	tok := e.session(root, true)

	next := strings.Repeat("b", 40)
	w := e.do(http.MethodPost, "/api/admin/modules/school/deploy",
		map[string]any{"repo": "github.com/example/school", "commit": next, "tag": "v1.1.0"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, e.dep.Calls(), "Deploy school github.com/example/school@"+next+" v1.1.0", "the tag reaches the deployer")
	var audited bool
	for _, en := range e.st.AuditEntries() {
		if en.Action == "module.deploy" && en.AccountID == "" {
			audited = true
			assert.Equal(t, "v1.1.0", en.Detail["tag"])
			assert.Equal(t, next, en.Detail["commit"])
		}
	}
	assert.True(t, audited)

	// The deployer records the tag; the registry and the list show it, and the families' log names it.
	info := deployapi.ModuleInfo{ID: "school", Repo: "github.com/example/school", Commit: next, Tag: "v1.1.0",
		State: string(core.ModuleRunning), Upstream: "http://fh-mod-school:8080", Manifest: manifest("school"),
		Since: time.Now().UTC()}
	e.dep.SetInfo(info)
	require.NoError(t, e.mods.Sync(t.Context()))
	w = e.do(http.MethodGet, "/api/admin/modules", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"tag":"v1.1.0"`)
	var told bool
	for _, en := range e.st.AuditEntries() {
		if en.Action == "module.deploy" && en.AccountID == acc.ID {
			told = true
			assert.Equal(t, "v1.1.0", en.Detail["tag"])
		}
	}
	assert.True(t, told, "the family is told of the new code, with its tag")

	// The deployer refuses the installed commit; its words reach the superadmin.
	e.dep.SetErr("Deploy", &deployclient.Error{Status: http.StatusConflict, Code: "conflict",
		Message: "conflict: already installed: school runs commit bbbbbbbbbbbb"})
	w = e.do(http.MethodPost, "/api/admin/modules/school/deploy",
		map[string]any{"repo": "github.com/example/school", "commit": next, "tag": "v1.1.0"}, tok)
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "already installed: school runs commit bbbbbbbbbbbb")
	e.dep.SetErr("Deploy", nil)

	// Only the deploys count: the sync a deploy kicks off may still add its Modules call in the background.
	deploys := func() int {
		n := 0
		for _, call := range e.dep.Calls() {
			if strings.HasPrefix(call, "Deploy ") {
				n++
			}
		}
		return n
	}
	before := deploys()
	for _, tag := range []string{strings.Repeat("v", 201), "v1.1.0\n"} {
		w = e.do(http.MethodPost, "/api/admin/modules/school/deploy",
			map[string]any{"repo": "github.com/example/school", "commit": next, "tag": tag}, tok)
		assert.Equal(t, http.StatusBadRequest, w.Code, tag)
	}
	assert.Equal(t, before, deploys(), "refused before the deployer")
}
