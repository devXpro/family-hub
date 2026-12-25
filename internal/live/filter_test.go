package live

import (
	"bytes"
	"image"
	"image/jpeg"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestModuleTextFilter is the relay's rule for a module's text message, case by case.
func TestModuleTextFilter(t *testing.T) {
	bs := "\\" // a backslash: JSON escapes are spelled out here
	for msg, relay := range map[string]bool{
		`{"t":"meta","w":8,"h":6}`: true, ` {"t":"state","state":"live"} `: true, `{"x":{"t":"session"}}`: true,
		`{"T":"session"}`: true, `{"t":1}`: true, `{}`: true,
		`{"t":"session"}`: false, "{\"t\":\"sess" + bs + "u0069on\"}": false, "{\"" + bs + "u0074\":\"session\"}": false,
		`{"t":"a","t":"b"}`: false, `{"t":"session",`: false, `{"t":"meta","x":}`: false, `{`: false, ``: false,
		`["session"]`: false, `"session"`: false, "\xef\xbb\xbf{}": false, `{} {}`: false, `{}x`: false,
		`//x` + "\n" + `{}`: false, "{\"t\":\"" + "\xff" + "\"}": false,
	} {
		assert.Equal(t, relay, moduleTextOK([]byte(msg)), "%q", msg)
	}
}

func TestJPEGSize(t *testing.T) {
	var img bytes.Buffer
	require.NoError(t, jpeg.Encode(&img, image.NewGray(image.Rect(0, 0, 33, 17)), nil))
	for name, tc := range map[string]struct {
		data []byte
		w, h int
		ok   bool
	}{
		"a real one":          {img.Bytes(), 33, 17, true},
		"baseline":            {jpegHeader(0xc0, 1280, 800), 1280, 800, true},
		"progressive":         {jpegHeader(0xc2, 640, 480), 640, 480, true},
		"DHT is no SOF":       {append([]byte{0xff, 0xd8, 0xff, 0xc4, 0x00, 0x02}, jpegHeader(0xc0, 9, 9)[2:]...), 9, 9, true},
		"SOS before any SOF":  {[]byte{0xff, 0xd8, 0xff, 0xda, 0x00, 0x02}, 0, 0, false},
		"no SOI":              {jpegHeader(0xc0, 9, 9)[2:], 0, 0, false},
		"truncated SOF":       {jpegHeader(0xc0, 9, 9)[:26], 0, 0, false},
		"a segment too short": {[]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x01}, 0, 0, false},
		"empty":               {nil, 0, 0, false},
	} {
		w, h, ok := jpegSize(tc.data)
		assert.Equal(t, tc.ok, ok, name)
		assert.Equal(t, [2]int{tc.w, tc.h}, [2]int{w, h}, name)
	}
}
