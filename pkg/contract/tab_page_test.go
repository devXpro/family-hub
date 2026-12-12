package contract

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const goodPage = `{
  "version": 1,
  "emoji": "📞",
  "title": "Call the school",
  "subtitle": "today, 21:15",
  "badge": {"text": "call", "tone": "accent"},
  "blocks": [
    {"type": "text", "title": "Text", "text": "Line one\nLine two"},
    {"type": "facts", "title": "When", "facts": [{"label": "Repeats", "value": "every day"}, {"label": "Alert"}]},
    {"type": "people", "title": "For", "people": [
      {"id": "p1", "name": "Alice", "me": true}, {"id": "p2", "name": "Bella", "initial": "B"}]},
    {"type": "future", "title": "Later", "text": "ignored", "facts": [{"label": "x"}]}
  ],
  "actions": [{"id": "done", "title": "Done"}, {"id": "delete", "title": "Delete", "style": "destructive", "confirm": "Sure?"}],
  "edit": {"id": "edit", "title": "Edit", "form": "edit_note"},
  "future_field": 1
}`

func mutatePage(t *testing.T, f func(p map[string]any)) []byte {
	t.Helper()
	var p map[string]any
	require.NoError(t, json.Unmarshal([]byte(goodPage), &p))
	f(p)
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	return raw
}

func TestParseTabPageAccepts(t *testing.T) {
	page, err := ParseTabPage([]byte(goodPage))
	require.NoError(t, err)
	assert.Equal(t, "Call the school", page.Title)
	require.Len(t, page.Blocks, 4)
	assert.Equal(t, "Line one\nLine two", page.Blocks[0].Text, "line breaks are kept")
	assert.Equal(t, "B", page.Blocks[2].People[1].Initial)
	assert.Equal(t, TabBlock{Type: "future", Title: "Later"}, page.Blocks[3], "an unknown block keeps its type and title only")
	assert.Equal(t, "edit", page.Edit.ID)

	_, err = ParseTabPage([]byte(`{"version":1,"title":"x"}`))
	require.NoError(t, err, "a page with no blocks is fine")
}

func TestParseTabPageRefuses(t *testing.T) {
	many := func(n int, item any) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = item
		}
		return out
	}
	person := func(id string) map[string]any { return map[string]any{"id": id, "name": "N"} }
	blocks := func(p map[string]any, i int) map[string]any { return p["blocks"].([]any)[i].(map[string]any) }
	cases := []struct {
		name, rule, path string
		f                func(p map[string]any)
	}{
		{"version", TabRuleVersion, "version", func(p map[string]any) { p["version"] = 2 }},
		{"no title", TabRuleLength, "title", func(p map[string]any) { p["title"] = " " }},
		{"long title", TabRuleLength, "title", func(p map[string]any) { p["title"] = strings.Repeat("a", TabMaxText+1) }},
		{"long subtitle", TabRuleLength, "subtitle", func(p map[string]any) { p["subtitle"] = strings.Repeat("a", TabMaxSubtitle+1) }},
		{"ascii emoji", TabRuleEmoji, "emoji", func(p map[string]any) { p["emoji"] = "a" }},
		{"badge tone", TabRuleTone, "badge.tone", func(p map[string]any) { p["badge"] = map[string]any{"text": "x", "tone": "loud"} }},
		{"too many blocks", TabRuleCount, "blocks", func(p map[string]any) {
			p["blocks"] = many(TabMaxBlocks+1, map[string]any{"type": "text", "text": "x"})
		}},
		{"empty text block", TabRuleLength, "blocks[0].text", func(p map[string]any) { blocks(p, 0)["text"] = "" }},
		{"long text block", TabRuleLength, "blocks[0].text", func(p map[string]any) { blocks(p, 0)["text"] = strings.Repeat("a", TabMaxBlockText+1) }},
		{"no facts", TabRuleCount, "blocks[1].facts", func(p map[string]any) { blocks(p, 1)["facts"] = []any{} }},
		{"too many facts", TabRuleCount, "blocks[1].facts", func(p map[string]any) {
			blocks(p, 1)["facts"] = many(TabMaxFacts+1, map[string]any{"label": "l", "value": "v"})
		}},
		{"fact without label", TabRuleLength, "blocks[1].facts[0].label", func(p map[string]any) {
			blocks(p, 1)["facts"] = []any{map[string]any{"label": "", "value": "v"}}
		}},
		{"long fact label", TabRuleLength, "blocks[1].facts[0].label", func(p map[string]any) {
			blocks(p, 1)["facts"] = []any{map[string]any{"label": strings.Repeat("a", TabMaxFactLabel+1)}}
		}},
		{"long fact value", TabRuleLength, "blocks[1].facts[0].value", func(p map[string]any) {
			blocks(p, 1)["facts"] = []any{map[string]any{"label": "l", "value": strings.Repeat("a", TabMaxFactValue+1)}}
		}},
		{"no people", TabRuleCount, "blocks[2].people", func(p map[string]any) { blocks(p, 2)["people"] = []any{} }},
		{"too many people", TabRuleCount, "blocks[2].people", func(p map[string]any) {
			var list []any
			for i := range TabMaxPeople + 1 {
				list = append(list, person(fmt.Sprintf("p%d", i)))
			}
			blocks(p, 2)["people"] = list
		}},
		{"person id", TabRuleID, "blocks[2].people[0].id", func(p map[string]any) { blocks(p, 2)["people"] = []any{person("a b")} }},
		{"person duplicate", TabRuleDuplicate, "blocks[2].people[1].id", func(p map[string]any) {
			blocks(p, 2)["people"] = []any{person("a"), person("a")}
		}},
		{"too many actions", TabRuleCount, "actions", func(p map[string]any) {
			var list []any
			for i := range TabMaxActions + 1 {
				list = append(list, map[string]any{"id": fmt.Sprintf("a%d", i), "title": "t"})
			}
			p["actions"] = list
		}},
		{"edit without form", TabRuleForm, "edit.form", func(p map[string]any) { p["edit"] = map[string]any{"id": "edit", "title": "Edit"} }},
		{"edit with confirm", TabRuleForm, "edit.confirm", func(p map[string]any) {
			p["edit"] = map[string]any{"id": "edit", "title": "Edit", "form": "f", "confirm": "Sure?"}
		}},
		{"edit id repeats an action", TabRuleDuplicate, "edit.id", func(p map[string]any) {
			p["edit"] = map[string]any{"id": "done", "title": "Edit", "form": "f"}
		}},
		{"unknown icon", TabRuleIcon, "actions[0].icon", func(p map[string]any) { p["actions"].([]any)[0].(map[string]any)["icon"] = "nope" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseTabPage(mutatePage(t, tc.f))
			var te *TabError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, tc.rule, te.Rule)
			assert.Equal(t, tc.path, te.Path)
		})
	}

	_, err := ParseTabPage([]byte(`[]`))
	require.Error(t, err)
	_, err = ParseTabPage([]byte(`{"version":1,"title":"` + strings.Repeat("a", TabMaxDocumentBytes) + `"}`))
	var te *TabError
	require.ErrorAs(t, err, &te)
	assert.Equal(t, TabRuleSize, te.Rule)
}

func TestParseTabPageCleansText(t *testing.T) {
	page, err := ParseTabPage([]byte("{\"version\":1,\"title\":\"A\\u202eB\",\"blocks\":[{\"type\":\"text\",\"text\":\"x\\u0007\\ny\"}]}"))
	require.NoError(t, err)
	assert.Equal(t, "AB", page.Title, "bidirectional controls are removed")
	assert.Equal(t, "x\ny", page.Blocks[0].Text)
}

func TestCheckTabPageForms(t *testing.T) {
	page, err := ParseTabPage([]byte(goodPage))
	require.NoError(t, err)
	require.NoError(t, CheckTabPageForms(page, map[string]Form{"edit_note": {}}))
	var te *TabError
	require.ErrorAs(t, CheckTabPageForms(page, nil), &te)
	assert.Equal(t, "edit.form", te.Path)
	page.Edit = nil
	page.Actions[0].Form = "ghost"
	require.ErrorAs(t, CheckTabPageForms(page, nil), &te)
	assert.Equal(t, "actions[0].form", te.Path)
}

func TestTabRowPeopleAndPage(t *testing.T) {
	people := func(list string) []byte {
		return mutate(t, func(doc map[string]any) {
			row0(doc)["page"] = true
			var v any
			require.NoError(t, json.Unmarshal([]byte(list), &v))
			row0(doc)["people"] = v
		})
	}
	doc, err := ParseTabDocument(people(`[{"id":"p1","name":"Alice","me":true},{"id":"p2","name":"Bella","initial":"Б"}]`))
	require.NoError(t, err)
	r := doc.Sections[0].Rows[0]
	assert.True(t, r.Page)
	require.Len(t, r.People, 2)
	assert.True(t, r.People[0].Me)

	for name, tc := range map[string]struct{ rule, list string }{
		"id":        {TabRuleID, `[{"id":"a b","name":"A"}]`},
		"duplicate": {TabRuleDuplicate, `[{"id":"a","name":"A"},{"id":"a","name":"B"}]`},
		"no name":   {TabRuleLength, `[{"id":"a","name":" "}]`},
		"long name": {TabRuleLength, `[{"id":"a","name":"` + strings.Repeat("n", TabMaxPersonName+1) + `"}]`},
		"initial":   {TabRulePerson, `[{"id":"a","name":"A","initial":"A B"}]`},
		"count": {TabRuleCount, `[{"id":"1","name":"n"},{"id":"2","name":"n"},{"id":"3","name":"n"},{"id":"4","name":"n"},` +
			`{"id":"5","name":"n"},{"id":"6","name":"n"},{"id":"7","name":"n"},{"id":"8","name":"n"},{"id":"9","name":"n"}]`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseTabDocument(people(tc.list))
			var te *TabError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, tc.rule, te.Rule)
			assert.Contains(t, te.Path, "sections[0].rows[0].people")
		})
	}
}

func TestTabActionIcon(t *testing.T) {
	raw := func(icon string) []byte {
		return mutate(t, func(doc map[string]any) {
			doc["actions"] = []any{map[string]any{"id": "add", "title": "Add", "icon": icon}}
		})
	}
	doc, err := ParseTabDocument(raw("plus"))
	require.NoError(t, err)
	assert.Equal(t, "plus", doc.Actions[0].Icon)
	var te *TabError
	require.ErrorAs(t, errOf(ParseTabDocument(raw("sparkles"))), &te)
	assert.Equal(t, TabRuleIcon, te.Rule)
	assert.Equal(t, TabIcon{SFSymbol: "plus", Lucide: "Plus"}, TabIcons["plus"])
}

func errOf(_ TabDocument, err error) error { return err }
