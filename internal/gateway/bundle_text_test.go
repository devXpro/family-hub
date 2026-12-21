package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

func TestRewriteNames(t *testing.T) {
	renames := map[string]string{"album_list": "photos_album_list", "album_show": "photos_album_show"}
	tests := []struct{ in, want string }{
		{"Call album_list first.", "Call photos_album_list first."},
		{"album_list", "photos_album_list"},
		{"(album_list), `album_show`; album_list.", "(photos_album_list), `photos_album_show`; photos_album_list."},
		{"xalbum_list album_list_x album_list2 Album_list", "xalbum_list album_list_x album_list2 Album_list"},
		{"album-list album list", "album-list album list"},
		{"photos_album_list stays", "photos_album_list stays"},
		{"album_listé", "photos_album_listé"}, // a letter outside [A-Za-z0-9_] is a neighbour like any other
		{"", ""},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, rewriteNames(tt.in, renames), tt.in)
	}
	assert.Equal(t, "album_list", rewriteNames("album_list", nil))
}

func TestRewriteSchema(t *testing.T) {
	renames := map[string]string{"album_list": "photos_album_list"}
	raw := json.RawMessage(`{"type":"object","description":"from album_list <b>",` +
		`"properties":{"year":{"type":"integer","description":"of album_list","minimum":1.5e3},` +
		`"description":{"type":"string","description":"named description, album_list"},` +
		`"default":{"type":"string","description":"named default, album_list"}},` +
		`"default":{"description":"album_list"},"examples":[{"description":"album_list"}],"enum":["album_list"],` +
		`"anyOf":[{"description":"album_list"}],"$defs":{"x":{"description":"album_list"}}}`)
	var got map[string]any
	require.NoError(t, json.Unmarshal(rewriteSchema(raw, renames), &got))
	var want map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"type":"object","description":"from photos_album_list <b>",`+
		`"properties":{"year":{"type":"integer","description":"of photos_album_list","minimum":1500},`+
		`"description":{"type":"string","description":"named description, photos_album_list"},`+
		`"default":{"type":"string","description":"named default, photos_album_list"}},`+
		`"default":{"description":"album_list"},"examples":[{"description":"album_list"}],"enum":["album_list"],`+
		`"anyOf":[{"description":"photos_album_list"}],"$defs":{"x":{"description":"photos_album_list"}}}`), &want))
	assert.Equal(t, want, got, "descriptions of schemas only, never data")
	assert.Contains(t, string(rewriteSchema(raw, renames)), "<b>", "no HTML escaping")

	same := json.RawMessage(`{"type":"object",  "description":"nothing to rename"}`)
	assert.Equal(t, same, rewriteSchema(same, renames), "unchanged bytes when nothing changes")
	assert.Equal(t, json.RawMessage(`{bad`), rewriteSchema(json.RawMessage(`{bad`), renames))
	assert.Nil(t, rewriteSchema(nil, renames))
}

func testMember(id, name, desc string, tools ...contract.Tool) modules.BundleMember {
	return modules.BundleMember{
		Module:   core.Module{ID: core.ModuleID(id), Name: id},
		Manifest: contract.Manifest{ID: id, Name: name, Description: desc, Tools: tools},
	}
}

func TestBuildBundle(t *testing.T) {
	observed, logs := observer.New(zapcore.DebugLevel)
	notes := testMember("notes", "Notes", "The family notebook.",
		contract.Tool{Name: "list", Title: "List", Description: "Lists the notes.", Access: contract.AccessRead},
		contract.Tool{Name: "note_add", Title: "Add a note", Access: contract.AccessWrite},
		contract.Tool{Name: "notes_find", Access: contract.AccessRead})
	shop := testMember("shop", "", "",
		contract.Tool{Name: "notes_list", Title: "Shop notes", Access: contract.AccessRead}, // shop_notes_list
		contract.Tool{Name: "cart_" + strings.Repeat("x", 55), Access: contract.AccessRead}) // too long with shop_
	shop.Module.Name = "Shop"
	other := testMember("other", "Other", "Other things.",
		contract.Tool{Name: "list", Access: contract.AccessRead}) // other_list
	dup := testMember("dup", "Dup", "", contract.Tool{Name: "list", Access: contract.AccessRead})
	dup.Manifest.Namespace = "notes" // notes_list again: an earlier module has it

	ro := true
	view := buildBundle([]memberDefs{
		{member: notes, defs: moduleDefs{era: eraCurrent, instructions: "Use note_add after list.", tools: []moduleTool{
			{Name: "list", Title: "Notes list", InputSchema: json.RawMessage(`{"type":"object","description":"see note_add"}`),
				Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &ro, Title: "kept"}},
			{Name: "note_add", Description: "Adds; then call notes_find or note_add again.",
				Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
			{Name: "notes_find"},
			{Name: "undeclared"},
		}}},
		{member: shop, defs: moduleDefs{era: eraLegacy, tools: []moduleTool{
			{Name: "notes_list", OutputSchema: json.RawMessage(`{"type":"object"}`)},
			{Name: "cart_" + strings.Repeat("x", 55)},
		}}},
		{member: other, defs: moduleDefs{era: eraCurrent, instructions: "  ", tools: []moduleTool{{Name: "list"}}}},
		{member: dup, defs: moduleDefs{era: eraCurrent, tools: []moduleTool{{Name: "list"}}}},
	}, zap.New(observed))

	var names []string
	for _, bt := range view.tools {
		names = append(names, bt.def.Name)
	}
	assert.Equal(t, []string{"notes_list", "notes_note_add", "notes_find", "shop_notes_list", "other_list"}, names)

	list := view.tools[0]
	assert.Equal(t, "list", list.original)
	assert.Equal(t, eraCurrent, list.era)
	assert.Equal(t, "Notes · Notes list", list.def.Title, "the module's own title first")
	assert.Equal(t, "[Notes] Lists the notes.", list.def.Description, "the manifest's description when it sends none")
	assert.JSONEq(t, `{"type":"object","description":"see notes_note_add"}`, string(list.def.InputSchema.(json.RawMessage)))
	assert.Equal(t, &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &ro, Title: "kept"}, list.def.Annotations,
		"readOnlyHint is the manifest's access, the rest as sent")
	assert.Nil(t, list.def.OutputSchema)

	add := view.tools[1]
	assert.Equal(t, "Notes · Add a note", add.def.Title, "else the manifest's title")
	assert.Equal(t, "[Notes] Adds; then call notes_find or notes_note_add again.", add.def.Description,
		"list is renamed but has no _: its mentions stay")
	assert.False(t, add.def.Annotations.ReadOnlyHint, "a write tool")
	assert.JSONEq(t, `{"type":"object"}`, string(add.def.InputSchema.(json.RawMessage)), "a missing schema is an object")

	find := view.tools[2]
	assert.Equal(t, "Notes · notes_find", find.def.Title, "else the name")
	assert.Equal(t, "[Notes]", find.def.Description)

	shopList := view.tools[3]
	assert.Equal(t, "Shop · Shop notes", shopList.def.Title, "the record's name without a manifest name")
	assert.Equal(t, eraLegacy, shopList.era)
	assert.JSONEq(t, `{"type":"object"}`, string(shopList.def.OutputSchema.(json.RawMessage)))

	assert.Equal(t, "Family Hub: one connector for several services of this person. Every tool belongs to one "+
		"service: its title starts with the service's name, its description with that name in brackets.\n\n"+
		"The services:\n- Notes: The family notebook.\n- Shop\n- Other: Other things.\n- Dup\n\n"+bundleRule+
		"\n\n## Notes\n\nUse notes_note_add after list.", view.instructions)

	assert.Equal(t, 1, logs.FilterMessage("a tool is left out of the bundle: its bundle name is too long").Len())
	dupLog := logs.FilterMessage("a tool is left out of the bundle: an earlier module has its bundle name").All()
	require.Len(t, dupLog, 1)
	assert.Equal(t, "dup", dupLog[0].ContextMap()["module"])
	assert.Equal(t, "notes", dupLog[0].ContextMap()["kept"])
	assert.False(t, view.has("undeclared"))
}
