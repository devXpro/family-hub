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
	assert.Equal(t, "school", Manifest{ID: "e-diary", Namespace: "school"}.ServiceWord(), "the namespace wins")
}

func TestBundleName(t *testing.T) {
	notes := Manifest{ID: "notes"}
	diary := Manifest{ID: "e-diary", Namespace: "school"}
	album := Manifest{ID: "photo-album"}
	tests := []struct {
		m    Manifest
		tool string
		want string
	}{
		{notes, "notes_list", "notes_list"},                // the word first: kept
		{notes, "list_notes", "list_notes"},                // the word last: kept
		{notes, "read_notes_page", "read_notes_page"},      // the word inside: kept
		{notes, "notes", "notes"},                          // the word alone: kept
		{notes, "list", "notes_list"},                      // no word: prefixed
		{notes, "note_add", "notes_note_add"},              // part of the word is not the word
		{notes, "notesy_list", "notes_notesy_list"},        // the word in a longer part is not the word
		{diary, "school_grades", "school_grades"},          // the namespace is the word
		{diary, "e_diary_grades", "school_e_diary_grades"}, // the id is not the word once a namespace is set
		{album, "photo_album_list", "photo_album_list"},    // a word of two parts, whole
		{album, "album_list", "photo_album_album_list"},    // half of it is not the word
		{album, "photo_list", "photo_album_photo_list"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, tt.m.BundleName(tt.tool), "%s in %s", tt.tool, tt.m.ServiceWord())
	}
}

// TestValidateBundleNames: a tool name that holds the service word fits at 64 characters; one that gets the word in
// front must fit with it, and a namespace makes it fit.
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
			`(shorten the name or set namespace)`}, ps[0])

	m.Tools[0].Name = "school_grades"
	m.Namespace = "sc"
	assert.Empty(t, Validate(m), "a shorter word fits")
	m.Namespace = "Bad"
	ps = Validate(m)
	require.Len(t, ps, 1, "a bad namespace is one problem, the names are not judged by it")
	assert.Equal(t, "namespace", ps[0].Code)
}

func TestParseNamespace(t *testing.T) {
	m, err := Parse([]byte(validYAML + "namespace: diary\n"))
	require.NoError(t, err)
	assert.Equal(t, "diary", m.Namespace)
	assert.Empty(t, Validate(m))
	assert.Empty(t, validManifest(t).Namespace, "absent is empty")
}
