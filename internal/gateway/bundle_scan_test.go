package gateway

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scanAll feeds text to a fresh scan and reports whether every byte was taken and the text is complete.
func scanAll(text string) (taken, complete bool) {
	var s jsonScan
	for i := 0; i < len(text); i++ {
		if s.feed(text[i]) != nil {
			return false, false
		}
	}
	return true, s.rootDone || (s.scalar == scNumber && numberDone(s.num) && s.depth() == 0)
}

// TestJSONScanFollowsRFC8259: the scan takes what encoding/json takes and refuses what it refuses.
func TestJSONScanFollowsRFC8259(t *testing.T) {
	for _, text := range []string{
		`{}`, `[]`, `{"a":1}`, ` { "a" : [ 1 , -2.5e+3 , 0 , 0.1 , 1E9 ] , "b" : { } } `, `"x\u00e9\n\"\\\/"`,
		`[true,false,null]`, `{"":""}`, `[[[[]]]]`, `{"a":{"b":{"c":[{"d":"e"}]}}}`, `-0`, `12`,
		"\"\xc2\x80 \xe2\x82\xac \xed\x9f\xbf \xee\x80\x80 \xf0\x90\x80\x80 \xf4\x8f\xbf\xbf\"",
	} {
		taken, complete := scanAll(text)
		assert.True(t, json.Valid([]byte(text)), text)
		assert.True(t, taken && complete, text)
	}
	for _, text := range []string{
		`{a:1}`, `{"a" 1}`, `{"a":1,}`, `[1,]`, `[01]`, `[1.]`, `[.5]`, `[1e]`, `[+1]`, `[tru]x`, `{"a":1}}`,
		`{"a":1} x`, "\"a\x01\"", `"\x"`, `"\u12g4"`, `[1 2]`, `{"a":1 "b":2}`, `{,}`, `[,1]`, `{"a"::1}`,
	} {
		taken, complete := scanAll(text)
		assert.False(t, taken && complete, text)
	}
	for _, text := range []string{ // encoding/json takes these, but they are not UTF-8 (RFC 8259, section 8.1)
		"\"\xff\"", "\"\x80\"", "\"\xc0\xaf\"", "\"\xc1\xbf\"", "\"\xe0\x9f\xbf\"", "\"\xed\xa0\x80\"",
		"\"\xf0\x8f\xbf\xbf\"", "\"\xf4\x90\x80\x80\"", "\"\xf5\x80\x80\x80\"", "\"\xe2\x82\"", "\"\xe2\x82x\"",
		"{\"\xff\":1}", "\"\\\xe2\x82\xac\"", "\"\\u00\xc3\xa9\"",
	} {
		taken, complete := scanAll(text)
		assert.False(t, taken && complete, "%q", text)
	}
	deep := strings.Repeat("[", maxJSONDepth+1)
	taken, _ := scanAll(deep)
	assert.False(t, taken, "nesting past the cap is refused")
}

// TestJSONScanCompletesEveryPrefix: whatever byte a text is cut at, complete closes what was read into valid JSON
// that keeps every byte read, so a module's answer broken off at any point still reaches the client as a whole
// message.
func TestJSONScanCompletesEveryPrefix(t *testing.T) {
	for _, text := range []string{
		`{"jsonrpc":"2.0","id":"x","result":{"content":[{"type":"text","text":"a\"b\\c\u00e9d"}],` +
			`"structuredContent":{"n":[-1.5e+10,0,true,false,null,{},[]],"":{"k":"v"}},"isError":false}}`,
		`{"a":[[[{"b":[1,2,{"c":"\ud83d\ude00"}]}]]]}`,
		"{\"caf\xc3\xa9\":\"\xe2\x82\xac \xf0\x9f\x98\x80 \xed\x9f\xbf\"}",
	} {
		for i := 0; i <= len(text); i++ {
			var s jsonScan
			prefix := text[:i]
			for j := 0; j < len(prefix); j++ {
				require.NoError(t, s.feed(prefix[j]), "%q", prefix)
			}
			closed := prefix + string(s.complete())
			assert.True(t, json.Valid([]byte(closed)) && utf8.Valid([]byte(closed)), "%q closed as %q", prefix, closed)
			assert.True(t, s.rootDone, "%q", prefix)
		}
	}
	var s jsonScan
	for _, b := range []byte(`{"a":"b`) {
		require.NoError(t, s.feed(b))
	}
	require.Error(t, s.feed(0x01), "a control character is no JSON")
	assert.Equal(t, `"}`, string(s.complete()), "a refused byte leaves the scan where it was")
}
