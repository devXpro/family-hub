package contract

import (
	"encoding/json"
	"flag"
	"hash/fnv"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updatePalette = flag.Bool("update-palette", false, "write docs/snippets/people-palette.json")

const palettePath = "../../docs/snippets/people-palette.json"

// paletteVectors are the id -> FNV-1a hash and palette index cases of docs/CONTRACT.md ("People on a row").
var paletteVectors = []struct {
	ID    string
	Hash  uint32
	Index int
}{
	{"alice", 0x872213e7, 7},
	{"bella", 0xac4d2e1b, 3},
	{"carlos", 0x34c306e1, 1},
	{"dana", 0xdca902eb, 3},
	{"p_01HZX3", 0x909ced88, 0},
	{"Олег", 0x33118b34, 4},
}

type paletteFile struct {
	Comment     string         `json:"comment"`
	Palette     []PaletteColor `json:"palette"`
	FamilyOrder []int          `json:"family_order"`
	Vectors     []paletteEntry `json:"vectors"`
}

type paletteEntry struct {
	ID    string `json:"id"`
	Hash  string `json:"fnv1a32"`
	Index int    `json:"index"`
}

func TestPersonColorVectors(t *testing.T) {
	require.Len(t, PeoplePalette, 8)
	for _, v := range paletteVectors {
		assert.Equal(t, v.Index, PersonColorIndex(v.ID), v.ID)
		assert.Equal(t, PeoplePalette[v.Index], PersonColor(v.ID), v.ID)
		h := fnv.New32a()
		_, _ = h.Write([]byte(v.ID))
		assert.Equal(t, v.Hash, h.Sum32(), v.ID)
		assert.Equal(t, int(v.Hash%8), v.Index, "the vector's own index follows its hash: "+v.ID)
	}
}

// TestPeoplePaletteSnippet keeps docs/snippets/people-palette.json, which the web app's and the iPhone app's tests
// read, equal to PeoplePalette and the vectors. After a change: go test ./pkg/contract -run TestPeoplePaletteSnippet
// -update-palette
func TestPeoplePaletteSnippet(t *testing.T) {
	want := paletteFile{
		Comment: "contract.PeoplePalette (pkg/contract/people.go): the colours of the people on a row, light, dark and " +
			"dark_solid hex, in order. People circles use light in the light appearance and dark_solid in the dark one, " +
			"with a white initial; monograms use light and dark, tinted. A person's colour is palette[color] when the hub " +
			"sets color (the family's order: the person at position i gets family_order[i % 8]), else " +
			"palette[fnv1a32(utf8 bytes of id) % 8]; the vectors give each id's hash and index. " +
			"A test of pkg/contract checks this file against the Go values.",
		Palette:     PeoplePalette,
		FamilyOrder: FamilyColorOrder,
	}
	for _, v := range paletteVectors {
		want.Vectors = append(want.Vectors, paletteEntry{ID: v.ID, Hash: "0x" + hex8(v.Hash), Index: v.Index})
	}
	wantJSON, err := json.MarshalIndent(want, "", "  ")
	require.NoError(t, err)
	wantJSON = append(wantJSON, '\n')
	if *updatePalette {
		require.NoError(t, os.WriteFile(palettePath, wantJSON, 0o600))
	}
	got, err := os.ReadFile(palettePath)
	require.NoError(t, err)
	require.Equal(t, string(wantJSON), string(got), "docs/snippets/people-palette.json differs from contract.PeoplePalette")
}

func hex8(h uint32) string {
	const digits = "0123456789abcdef"
	b := make([]byte, 8)
	for i := 7; i >= 0; i-- {
		b[i] = digits[h&0xf]
		h >>= 4
	}
	return string(b)
}

func TestFamilyColorIndex(t *testing.T) {
	want := []int{1, 4, 2, 3, 5, 0, 6, 7, 1} // nine people: the ninth wraps to the first colour
	for i, w := range want {
		assert.Equal(t, w, FamilyColorIndex(i), i)
	}
	assert.Equal(t, -1, FamilyColorIndex(-1), "not in the family")
	seen := map[int]bool{}
	for _, c := range FamilyColorOrder {
		seen[c] = true
	}
	assert.Len(t, seen, len(PeoplePalette), "the order names every colour once")
	for _, c := range PeoplePalette {
		assert.Regexp(t, `^#[0-9A-F]{6}$`, c.DarkSolid, c.Name)
	}
}
