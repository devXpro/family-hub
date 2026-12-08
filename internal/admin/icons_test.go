package admin_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// iconPNG is a flat side×side icon.
func iconPNG(t *testing.T, side int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			img.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, img))
	return b.Bytes()
}

// withIcon is the manifest of id with icon.
func withIcon(id string, icon []byte) contract.Manifest {
	m := manifest(id)
	m.Icon = icon
	return m
}

// TestIcons: GET /api/account/icons and /api/account/icons/{id} show a module's icon to whoever sees its tile: the
// families it is visible to, and the superadmin for every module. Anything else is the same 404 as a module that
// does not exist.
func TestIcons(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Smiths", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	other, otherOwner := e.account("Joneses", "Carol", false)
	_, super := e.account("Admins", "Dave", true)

	school := iconPNG(t, 256, color.NRGBA{R: 0x0a, G: 0x84, B: 0xff, A: 0xff})
	photos := iconPNG(t, 128, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
	e.moduleWith("school", core.Visibility{All: true}, withIcon("school", school))
	e.moduleWith("photos", core.Visibility{Accounts: []core.AccountID{other.ID}}, withIcon("photos", photos))
	e.module("notes", core.Visibility{All: true}) // no icon

	icons := func(token string) map[string]string {
		w := e.do(http.MethodGet, "/api/account/icons", nil, token)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		return decodeJSON[map[string]string](t, w)
	}
	ownerTok, memberTok := e.session(owner, false), e.session(member, false)
	otherTok, superTok := e.session(otherOwner, false), e.session(super, false)

	mine := icons(ownerTok)
	require.Equal(t, []string{"school"}, keys(mine), "photos is hidden from the family; notes has no icon")
	assert.Len(t, mine["school"], 16)
	assert.Equal(t, mine, icons(memberTok), "a member sees the family's tiles too")
	theirs := icons(otherTok)
	assert.Equal(t, []string{"photos", "school"}, keys(theirs))
	assert.Equal(t, mine["school"], theirs["school"], "the hash is the content's")
	assert.Equal(t, theirs, icons(superTok), "the superadmin sees every installed module")

	get := func(id, query, token string) *testResponse {
		w := e.do(http.MethodGet, "/api/account/icons/"+id+query, nil, token)
		return &testResponse{code: w.Code, header: w.Header(), body: w.Body.Bytes()}
	}
	r := get("school", "?v="+mine["school"], ownerTok)
	require.Equal(t, http.StatusOK, r.code)
	assert.Equal(t, "image/png", r.header.Get("Content-Type"))
	assert.Equal(t, "nosniff", r.header.Get("X-Content-Type-Options"))
	assert.Equal(t, "private, max-age=31536000, immutable", r.header.Get("Cache-Control"))
	assert.Equal(t, school, r.body)

	for _, q := range []string{"", "?v=0123456789abcdef"} {
		r = get("school", q, memberTok)
		require.Equal(t, http.StatusOK, r.code)
		assert.Equal(t, "no-store", r.header.Get("Cache-Control"), "only the current versioned URL is kept: %q", q)
		assert.Equal(t, school, r.body)
	}
	r = get("photos", "?v="+theirs["photos"], superTok)
	require.Equal(t, http.StatusOK, r.code)
	assert.Equal(t, photos, r.body)

	// Hidden, without an icon, unknown, a bad id: one answer, so a family cannot tell which modules others have.
	for _, tc := range []struct{ id, token string }{
		{"photos", ownerTok}, {"photos", memberTok}, {"notes", ownerTok}, {"nothing", ownerTok}, {"Bad_ID", ownerTok},
		{"notes", superTok},
	} {
		r = get(tc.id, "", tc.token)
		require.Equal(t, http.StatusNotFound, r.code, tc.id)
		var body map[string]string
		require.NoError(t, json.Unmarshal(r.body, &body))
		assert.Equal(t, map[string]string{"error": "not_found", "message": "no such icon"}, body, tc.id)
	}

	// No session, no icons.
	assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, "/api/account/icons", nil, "").Code)
	assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, "/api/account/icons/school", nil, "").Code)
}

// TestIconsCheckTheBytesAgain: a record whose icon is not a valid one (the deployer never passes such a one on) is
// served as having none.
func TestIconsCheckTheBytesAgain(t *testing.T) {
	e := newEnv(t)
	_, owner := e.account("Smiths", "Alice", false)
	tok := e.session(owner, false)
	e.moduleWith("school", core.Visibility{All: true}, withIcon("school", []byte("<svg onload=alert(1)>")))
	e.moduleWith("photos", core.Visibility{All: true}, withIcon("photos", iconPNG(t, 32, color.NRGBA{A: 0xff})))

	w := e.do(http.MethodGet, "/api/account/icons", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{}`, w.Body.String())
	for _, id := range []string{"school", "photos"} {
		assert.Equal(t, http.StatusNotFound, e.do(http.MethodGet, "/api/account/icons/"+id, nil, tok).Code, id)
	}
}

type testResponse struct {
	code   int
	header http.Header
	body   []byte
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
