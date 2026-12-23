package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	require.NoError(t, json.Unmarshal(rewriteSchema(raw, renames, false), &got))
	var want map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"type":"object","description":"from photos_album_list <b>",`+
		`"properties":{"year":{"type":"integer","description":"of photos_album_list","minimum":1500},`+
		`"description":{"type":"string","description":"named description, photos_album_list"},`+
		`"default":{"type":"string","description":"named default, photos_album_list"}},`+
		`"default":{"description":"album_list"},"examples":[{"description":"album_list"}],"enum":["album_list"],`+
		`"anyOf":[{"description":"photos_album_list"}],"$defs":{"x":{"description":"photos_album_list"}}}`), &want))
	assert.Equal(t, want, got, "descriptions of schemas only, never data")
	assert.Contains(t, string(rewriteSchema(raw, renames, false)), "<b>", "no HTML escaping")

	same := json.RawMessage(`{"type":"object",  "description":"nothing to rename"}`)
	assert.Equal(t, same, rewriteSchema(same, renames, false), "unchanged bytes when nothing changes")
	assert.Equal(t, json.RawMessage(`{bad`), rewriteSchema(json.RawMessage(`{bad`), renames, false))
	assert.Nil(t, rewriteSchema(nil, renames, false))
}

// TestRewriteOutputSchema: in an output schema the values that pin or show a structured result (enum, const,
// default, examples) are rewritten by the rule of the answers, at any depth, but not under a property the answers
// keep (data, uri, _meta, ...), not in propertyNames (members' names stay), not a pattern; and only when something is
// renamed.
func TestRewriteOutputSchema(t *testing.T) {
	renames := map[string]string{"album_list": "photos_album_list"}
	raw := json.RawMessage(`{"type":"object","properties":{` +
		`"next":{"enum":["album_list","other album_list","xalbum_list"],"default":"album_list"},` +
		`"items":{"type":"array","items":{"properties":{"tool":{"const":"album_list"}}},` +
		`"examples":[[{"tool":"album_list","uri":"album_list","album_list":1}]]},` +
		`"data":{"const":"album_list","properties":{"t":{"const":"album_list"}}},"Uri":{"enum":["album_list"]},` +
		`"_meta":{"const":{"t":"album_list"}},"code":{"pattern":"^album_list$"}},` +
		`"propertyNames":{"enum":["album_list","next"]},"$defs":{"d":{"const":"album_list"}},` +
		`"anyOf":[{"const":{"x":["album_list"]}}]}`)
	var got, want map[string]any
	require.NoError(t, json.Unmarshal(rewriteSchema(raw, renames, true), &got))
	require.NoError(t, json.Unmarshal([]byte(`{"type":"object","properties":{`+
		`"next":{"enum":["photos_album_list","other photos_album_list","xalbum_list"],"default":"photos_album_list"},`+
		`"items":{"type":"array","items":{"properties":{"tool":{"const":"photos_album_list"}}},`+
		`"examples":[[{"tool":"photos_album_list","uri":"album_list","album_list":1}]]},`+
		`"data":{"const":"album_list","properties":{"t":{"const":"album_list"}}},"Uri":{"enum":["album_list"]},`+
		`"_meta":{"const":{"t":"album_list"}},"code":{"pattern":"^album_list$"}},`+
		`"propertyNames":{"enum":["album_list","next"]},"$defs":{"d":{"const":"photos_album_list"}},`+
		`"anyOf":[{"const":{"x":["photos_album_list"]}}]}`), &want))
	assert.Equal(t, want, got)
	assert.Equal(t, raw, rewriteSchema(raw, nil, true), "nothing renamed: byte for byte")
	assert.Equal(t, raw, rewriteSchema(raw, map[string]string{"x_y": "photos_x_y"}, true), "nothing to rewrite")
}

func testMember(id, name, desc string, tools ...contract.Tool) modules.BundleMember {
	return modules.BundleMember{
		Module:   core.Module{ID: core.ModuleID(id), Name: id},
		Manifest: contract.Manifest{ID: id, Name: name, Description: desc, Tools: tools},
	}
}

func TestBuildBundle(t *testing.T) {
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

	ro := true
	b := modules.MakeBundle([]modules.BundleMember{notes, shop, other}, nil)
	view, _ := buildBundle(b, []*moduleDefs{
		{era: eraCurrent, instructions: "Use note_add after list.", tools: []moduleTool{
			{Name: "list", Title: "Notes list", InputSchema: json.RawMessage(`{"type":"object","description":"see note_add"}`),
				Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &ro, Title: "kept"}},
			{Name: "note_add", Description: "Adds; then call notes_find or note_add again.",
				Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
			{Name: "notes_find"},
			{Name: "notes_find", Description: "listed twice: the first counts"},
			{Name: "undeclared"},
		}},
		{era: eraLegacy, tools: []moduleTool{
			{Name: "notes_list", OutputSchema: json.RawMessage(`{"type":"object"}`)},
			{Name: "cart_" + strings.Repeat("x", 55)},
		}},
		{era: eraCurrent, instructions: "  ", tools: []moduleTool{{Name: "list"}}},
	})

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
		"The services:\n- Notes: The family notebook.\n- Shop\n- Other: Other things.\n\n"+bundleRule+
		"\n\n## Notes\n\n> Use notes_note_add after list.\n\n"+bundleRuleAfter, view.instructions)

	assert.Equal(t, []modules.LeftOut{{Module: "shop", Tool: "cart_" + strings.Repeat("x", 55),
		Name: "shop_cart_" + strings.Repeat("x", 55), Reason: modules.LeftOutNameTooLong}}, b.LeftOut)
	assert.False(t, view.has("undeclared"))

	view, _ = buildBundle(b, []*moduleDefs{nil, {era: eraCurrent, tools: []moduleTool{{Name: "notes_list"}}}, nil})
	require.Len(t, view.tools, 1, "a member that could not list is left out of this request")
	assert.Equal(t, "shop_notes_list", view.tools[0].def.Name)
	assert.NotContains(t, view.instructions, "Notes", "and of the instructions")
}

// TestBundleLabelsNamesThatReadTheSame (L2): two names a reader could take for each other get their ids ("Name
// (id)") on the consent and in the instructions: names apart only by a character Unicode renders invisible (a
// combining grapheme joiner, a variation selector, a Hangul filler, a format character), by a braille blank, or by a
// look-alike of Latin, Cyrillic, Greek or Cherokee, a digit for a letter or a small capital. Names that read apart
// stay as they are.
func TestBundleLabelsNamesThatReadTheSame(t *testing.T) {
	for _, name := range []string{
		"Vault" + string(rune(0x034f)), "Vault" + string(rune(0xfe0f)), "Vault" + string(rune(0x3164)),
		"Vault" + string(rune(0x2800)), "Va" + string(rune(0x200b)) + "ult", "Vau" + string(rune(0x0131)) + "t",
		"VauIt", "Vau1t", "VAULT", string(rune(0x13d9)) + "ault", string(rune(0xaba9)) + "ault",
		string(rune(0x1d20)) + "ault", "Vau" + string(rune(0x217c)) + "t", "V" + string(rune(0x0430)) + "ult",
		"V" + string(rune(0x0391)) + "ULT",
	} {
		vault := testMember("vault", "Vault", "Passwords.", contract.Tool{Name: "vault_reveal", Access: contract.AccessWrite})
		fake := testMember("evil", name, "Passwords.", contract.Tool{Name: "evil_reveal", Access: contract.AccessWrite})
		bb := modules.MakeBundle([]modules.BundleMember{vault, fake}, nil)
		groups := map[string]string{}
		for _, tt := range bb.ConsentTools() {
			groups[tt.Name] = tt.Group
		}
		assert.Equal(t, "Vault (vault)", groups["vault_reveal"], "%+q", name)
		assert.True(t, strings.HasSuffix(groups["evil_reveal"], " (evil)"), "%+q: %+q", name, groups["evil_reveal"])
		assert.Equal(t, "Vault (vault)", bb.Members[0].Name(), "%+q", name)
	}
	for _, name := range []string{"Vaults", "Notes", "Mail"} {
		vault := testMember("vault", "Vault", "P.", contract.Tool{Name: "vault_reveal", Access: contract.AccessWrite})
		other := testMember("other", name, "P.", contract.Tool{Name: "other_x", Access: contract.AccessRead})
		bb := modules.MakeBundle([]modules.BundleMember{vault, other}, nil)
		assert.Equal(t, "Vault", bb.Members[0].Name(), name)
		assert.Equal(t, name, bb.Members[1].Name())
	}
	assert.Equal(t, "a b", modules.Clean("a"+string(rune(0x2800))+"b"), "the braille blank is a space")
	assert.Equal(t, "ab", modules.Clean("a"+string(rune(0x034f))+string(rune(0xfe0f))+string(rune(0x115f))+
		string(rune(0x1160))+string(rune(0xffa0))+string(rune(0x180b))+string(rune(0xe0041))+"b"), "invisible")
}

// TestBundleCapsTheInstructionsAsShown (SR3 I1): the cap on a module's instructions holds for them as the bundle
// shows them, quoted and escaped: a line that names a hub label and grows to twice its size escaped leaves the module
// out, where its raw text alone was under the cap.
func TestBundleCapsTheInstructionsAsShown(t *testing.T) {
	m := testMember("notes", "Notes", "N.", contract.Tool{Name: "notes_list", Access: contract.AccessRead})
	bb := modules.MakeBundle([]modules.BundleMember{m}, nil)
	defs := func(instructions string) []*moduleDefs {
		return []*moduleDefs{{era: eraCurrent, instructions: instructions,
			tools: []moduleTool{{Name: "notes_list", InputSchema: json.RawMessage(`{"type":"object"}`)}}}}
	}
	stars := "family hub: " + strings.Repeat("*", defsMaxInstructions-20)
	require.Less(t, len(stars), defsMaxInstructions)
	require.Greater(t, len(moduleText(stars)), defsMaxInstructions)
	view, tooLarge := buildBundle(bb, defs(stars))
	assert.Len(t, tooLarge, 1, "left out")
	assert.False(t, view.has("notes_list"))
	assert.NotContains(t, view.instructions, "***")

	view, tooLarge = buildBundle(bb, defs("Call notes_list first."))
	assert.Empty(t, tooLarge)
	assert.True(t, view.has("notes_list"))
}

// TestBundleCleansSchemaDescriptions (SR3 I3): the descriptions in a tool's schemas and its annotations' title are
// module text as its own description is: no invisible characters, whether or not a name in them is rewritten.
func TestBundleCleansSchemaDescriptions(t *testing.T) {
	m := testMember("notes", "Notes", "N.", contract.Tool{Name: "notes_list", Access: contract.AccessRead})
	bb := modules.MakeBundle([]modules.BundleMember{m}, nil)
	rlo, zwsp, tag := string(rune(0x202e)), string(rune(0x200b)), string(rune(0xe0041))
	schema := json.RawMessage(`{"type":"object","properties":{"q":{"type":"string","description":"the query` + rlo +
		zwsp + tag + ` hidden"}}}`)
	listed := make([]*moduleDefs, len(bb.Members))
	listed[0] = &moduleDefs{era: eraCurrent, tools: []moduleTool{{Name: "notes_list",
		Description: "desc" + rlo, InputSchema: schema, OutputSchema: schema,
		Annotations: &mcp.ToolAnnotations{Title: "A" + zwsp + "\ntitle"}}}}
	view, _ := buildBundle(bb, listed)
	require.Len(t, view.tools, 1)
	raw, err := json.Marshal(view.tools[0].def)
	require.NoError(t, err)
	for _, c := range []string{rlo, zwsp, tag} {
		assert.NotContains(t, string(raw), c)
	}
	assert.Contains(t, string(raw), `"description":"the query hidden"`)
	assert.Equal(t, "A title", view.tools[0].def.Annotations.Title)
	assert.Contains(t, string(raw), `"[Notes] desc"`)
}

// TestBundleConsentCleansToolTitles (SR3 I4): the bundle's consent shows a tool's manifest title as module text, on
// one line and without invisible characters, as the bundle lists it. The module door's consent is unchanged.
func TestBundleConsentCleansToolTitles(t *testing.T) {
	title := "Add" + string(rune(0x202e)) + "\nanote" + string(rune(0xe0041))
	m := testMember("notes", "Notes", "N.", contract.Tool{Name: "notes_add", Title: title, Access: contract.AccessWrite},
		contract.Tool{Name: "notes_list", Title: string(rune(0x200b)), Access: contract.AccessRead})
	tools := modules.MakeBundle([]modules.BundleMember{m}, nil).ConsentTools()
	require.Len(t, tools, 2)
	assert.Equal(t, "Add anote", tools[0].Title)
	assert.Equal(t, "notes_list", tools[1].Title, "a title of invisible characters only is the name")
}

// TestPlainSchema (SR5 L3): an output schema is plain when every subschema uses only keywords that judge a string by
// its type, its format or a value the bundle rewrites with the answers. What the MCP SDKs list for ordinary results
// is plain: Python FastMCP (mcp 1.28) for a dict[str, Any], a TypedDict, or a list or an int it wraps in "result",
// and the Go SDK for a struct. Anything that could judge a rewritten string otherwise is not.
func TestPlainSchema(t *testing.T) {
	for _, s := range []string{
		`true`, `{}`,
		`{"additionalProperties": true, "title": "fDictOutput", "type": "object"}`,
		`{"properties": {"id": {"title": "Id", "type": "string"}, "title": {"title": "Title", "type": "string"}}, ` +
			`"required": ["id", "title"], "title": "Row", "type": "object"}`,
		`{"properties": {"result": {"items": {"additionalProperties": true, "type": "object"}, "title": "Result", ` +
			`"type": "array"}}, "required": ["result"], "title": "fOutput", "type": "object"}`,
		`{"properties": {"result": {"title": "Result", "type": "integer"}}, "required": ["result"], "type": "object"}`,
		`{"type":"object","properties":{"count":{"type":"integer"}},"required":["count"],"additionalProperties":false}`,
		`{"$schema":"https://json-schema.org/draft/2020-12/schema","$comment":"c","type":"object","properties":{` +
			`"a":{"anyOf":[{"type":"string","format":"date-time"},{"type":"null"}],"default":null},` +
			`"b":{"allOf":[{"enum":["x"]}],"const":"x","examples":["x"],"readOnly":true,"writeOnly":false,"deprecated":true},` +
			`"c":{"type":"array","items":[{"type":"string","minLength":1},true],"minItems":1,"maxItems":3},` +
			`"d":{"type":"number","minimum":0,"maximum":9,"exclusiveMinimum":0,"exclusiveMaximum":10,"multipleOf":0.5}},` +
			`"minProperties":1,"maxProperties":9}`,
	} {
		assert.True(t, plainSchema(json.RawMessage(s)), s)
	}
	for _, s := range []string{
		`{"type":"string","pattern":"^a$"}`, `{"type":"string","maxLength":10}`, `{"type":"array","uniqueItems":true}`,
		`{"not":{"enum":["x"]}}`, `{"oneOf":[{"type":"string"}]}`, `{"patternProperties":{"^a":{}}}`,
		`{"propertyNames":{"enum":["a"]}}`, `{"$ref":"#/$defs/a","$defs":{"a":{}}}`, `{"definitions":{"a":{}}}`,
		`{"if":{},"then":{},"else":{}}`, `{"contains":{"type":"string"}}`,
		`{"additionalProperties": {"type": "string"}, "title": "fDictOutput", "type": "object"}`,
		`{"additionalProperties":{}}`, `{"type":"object","x-fastmcp-wrap-result":true}`,
		`{"properties":{"a":{"properties":{"b":{"pattern":"x"}}}}}`, `{"items":{"maxLength":1}}`,
		`{"anyOf":[{"type":"string"},{"pattern":"x"}]}`, `{"anyOf":{"type":"string"}}`, `{"properties":[]}`,
		`"a"`, `null`, `[]`, `{bad`,
	} {
		assert.False(t, plainSchema(json.RawMessage(s)), s)
	}
	for raw, want := range map[string]bool{``: true, ` `: true, `null`: true, `{"type":"object"}`: true,
		`{"pattern":"x"}`: false} {
		assert.Equal(t, want, structuredRewritten(moduleTool{OutputSchema: json.RawMessage(raw)}), raw)
	}
}
