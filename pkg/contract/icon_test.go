package contract

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testPNG encodes a w×h image: a flat colour, or random pixels (which do not compress) when noisy.
func testPNG(t *testing.T, w, h int, noisy bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: test pixels
	for y := range h {
		for x := range w {
			c := color.NRGBA{R: 0xff, G: 0x95, B: 0x00, A: 0xff}
			if noisy {
				var px [4]byte
				binary.LittleEndian.PutUint32(px[:], r.Uint32())
				c = color.NRGBA{R: px[0], G: px[1], B: px[2], A: 0xff}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, img))
	return b.Bytes()
}

// pngHeader is a PNG signature and an IHDR chunk of a w×h RGBA image, with nothing after it.
func pngHeader(w, h uint32) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 6 // 8 bits, RGBA
	chunk := append([]byte("IHDR"), ihdr...)
	out := []byte("\x89PNG\r\n\x1a\n")
	out = binary.BigEndian.AppendUint32(out, 13)
	out = append(out, chunk...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(chunk))
}

func TestValidateIcon(t *testing.T) {
	alpha := image.NewNRGBA(image.Rect(0, 0, 128, 128)) // fully transparent: alpha is allowed
	var withAlpha bytes.Buffer
	require.NoError(t, png.Encode(&withAlpha, alpha))

	for name, data := range map[string][]byte{
		"256 opaque":   testPNG(t, 256, 256, false),
		"64, the min":  testPNG(t, 64, 64, false),
		"512, the max": testPNG(t, 512, 512, false),
		"alpha":        withAlpha.Bytes(),
	} {
		assert.NoError(t, ValidateIcon(data), name)
	}

	valid := testPNG(t, 256, 256, true)
	require.Greater(t, len(valid), 1024)
	for name, tc := range map[string]struct {
		data []byte
		want string
	}{
		"empty":          {nil, "empty"},
		"not a PNG":      {[]byte("GIF89a not a png at all"), "not a PNG"},
		"not square":     {testPNG(t, 256, 128, false), "not square"},
		"too small":      {testPNG(t, 63, 63, false), "outside 64 to 512"},
		"too large":      {testPNG(t, 513, 513, false), "outside 64 to 512"},
		"huge header":    {pngHeader(100000, 100000), "outside 64 to 512"},
		"too many bytes": {testPNG(t, 512, 512, true), "larger than 128 KiB"},
		"truncated":      {valid[:len(valid)/2], "does not decode"},
		"header only":    {pngHeader(256, 256), "does not decode"},
	} {
		err := ValidateIcon(tc.data)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), tc.want, name)
	}
}

// TestManifestIcon pins how the icon travels: never from the YAML, base64 in the JSON the deployer and the hub keep,
// and no "icon" key at all without one, so a manifest without an icon encodes as it did before.
func TestManifestIcon(t *testing.T) {
	_, err := Parse([]byte(validYAML + "icon: aWNvbg==\n"))
	require.Error(t, err, "icon is not a manifest field")

	m := validManifest(t)
	assert.Nil(t, m.Icon)
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"icon"`)

	m.Icon = testPNG(t, 64, 64, false)
	raw, err = json.Marshal(m)
	require.NoError(t, err)
	var back Manifest
	require.NoError(t, json.Unmarshal(raw, &back))
	assert.Equal(t, m.Icon, back.Icon)
	assert.NoError(t, ValidateIcon(back.Icon))
}
