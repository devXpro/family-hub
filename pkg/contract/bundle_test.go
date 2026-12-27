package contract

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServiceWord(t *testing.T) {
	assert.Equal(t, "notes", Manifest{ID: "notes"}.ServiceWord())
	assert.Equal(t, "photo_album", Manifest{ID: "photo-album"}.ServiceWord(), "a dash is an underscore")
}

func TestBundleName(t *testing.T) {
	notes := Manifest{ID: "notes"}
	diary := Manifest{ID: "diary"}
	album := Manifest{ID: "photo-album"}
	tests := []struct {
		m    Manifest
		tool string
		want string
	}{
		{notes, "notes_list", "notes_list"},             // the word first: kept
		{notes, "list_notes", "list_notes"},             // the word last: kept
		{notes, "read_notes_page", "read_notes_page"},   // the word inside: kept
		{notes, "notes", "notes"},                       // the word alone: kept
		{notes, "list", "notes_list"},                   // no word: prefixed
		{notes, "note_add", "notes_note_add"},           // part of the word is not the word
		{notes, "notesy_list", "notes_notesy_list"},     // the word in a longer part is not the word
		{diary, "school_grades", "diary_school_grades"}, // only the id is the word
		{diary, "diary_grades", "diary_grades"},
		{album, "photo_album_list", "photo_album_list"}, // a word of two parts, whole
		{album, "album_list", "photo_album_album_list"}, // half of it is not the word
		{album, "photo_list", "photo_album_photo_list"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, tt.m.BundleName(tt.tool), "%s in %s", tt.tool, tt.m.ServiceWord())
	}
}

// TestValidateBundleNames: a tool name that holds the service word fits at 64 characters; one that gets the word in
// front must fit with it.
func TestValidateBundleNames(t *testing.T) {
	m := validManifest(t) // id school
	m.Tools[0].Name = "school_" + strings.Repeat("x", 57)
	require.Len(t, m.Tools[0].Name, MaxToolNameBytes)
	m.Tools[1].Name = strings.Repeat("y", 57)
	require.Len(t, m.BundleName(m.Tools[1].Name), MaxToolNameBytes)
	assert.Empty(t, Validate(m))

	m.Tools[1].Name += "y"
	ps := Validate(m)
	require.Len(t, ps, 1, "%v", ps)
	assert.Equal(t, Problem{Code: "tool.bundle_name", Field: "tools[1].name",
		Message: `is "school_` + m.Tools[1].Name + `" in the hub's bundle, 65 characters; at most 64 fit ` +
			`(shorten the name)`}, ps[0])
}

// TestParseRefusesTheRetiredNamespace: namespace, the bundle's service word of an earlier contract, is refused by
// name in a new manifest, with what to do, whatever its value; a version recorded with it reads without it
// (ParseRecorded), and is otherwise as strict as Parse.
func TestParseRefusesTheRetiredNamespace(t *testing.T) {
	want := validManifest(t)
	for _, field := range []string{"namespace: diary\n", "namespace:\n", "namespace: \"\"\n", "namespace: [x]\n"} {
		m, err := Parse([]byte(validYAML + field))
		require.ErrorIs(t, err, ErrRetiredField, "%q", field)
		assert.Contains(t, err.Error(), "namespace is no longer a field of the contract; remove it")
		assert.Equal(t, want, m, "%q: the rest is read, for the report", field)

		m, err = ParseRecorded([]byte(validYAML + field))
		require.NoError(t, err, "%q", field)
		assert.Equal(t, want, m, "%q: a recorded version reads as without it", field)
	}
	m, err := ParseRecorded([]byte(validYAML))
	require.NoError(t, err)
	assert.Equal(t, want, m)

	for _, bad := range []string{validYAML + "namespace: a\nbogus: x\n", validYAML + "namespace: a\nnamespace: b\n",
		validYAML + "namespace: a\n---\nid: x\n"} {
		_, err := ParseRecorded([]byte(bad))
		require.Error(t, err, "%q", bad)
		assert.NotErrorIs(t, err, ErrRetiredField)
	}
}
