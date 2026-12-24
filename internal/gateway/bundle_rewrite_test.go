package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The rewrite of renamed tools' names in a module's answer (bundle_rewrite.go), against a reference reading of its own
// (refRewrite: encoding/json's tokens, rewriteNames on every string the rule takes), byte by byte and in every split.

// testRenames are a module's tools the bundle renamed, as bundleRenames has them.
var testRenames = map[string]string{"list_items": "notes_list_items", "add_item": "notes_add_item", "a_b": "notes_a_b"}

// u is JSON's escape of the character of hex, as a module may write it: a backslash, "u" and the four digits.
func u(hex string) string { return `\` + "u" + hex }

// rewriteIn runs the rewrite of renames over payload, of kind, in reads of at most chunk
// bytes (0: at once), and returns what it wrote, flushed, and how many mentions it replaced. It checks after every
// read that the rewrite holds back at most one word: the longest name, six bytes a character.
func rewriteIn(t *testing.T, renames map[string]string, kind payloadKind, payload []byte, chunk int) ([]byte, int) {
	t.Helper()
	w := newNameRewrite(renames, kind)
	var out []byte
	for p := payload; len(p) > 0; {
		n := len(p)
		if chunk > 0 {
			n = min(chunk, n)
		}
		out = w.write(out, p[:n])
		p = p[n:]
		if w != nil && (len(w.held) > 6*w.longest || len(w.heldWord) > w.longest || w.escLen > len(w.escRaw)) {
			t.Fatalf("the rewrite holds %d bytes of a word, %d decoded, past its bound of %d", len(w.held),
				len(w.heldWord), 6*w.longest)
		}
	}
	return w.flush(out), w.replaced()
}

// refRewrite reads text, one JSON value, with encoding/json's tokens and returns them as the rewrite must leave them,
// and how many mentions that takes: rewriteNames applied to every string a client decodes there that the rule takes
// (no member's name, nothing in a member of skippedMembers in any letter case, of an error's own members only message
// and data, nothing in a textOnlyResult's structuredContent), every other token as it is.
func refRewrite(t *testing.T, text []byte, renames map[string]string, kind payloadKind) ([]any, int) {
	t.Helper()
	type frame struct{ obj, key, skipped bool }
	var stack []frame
	memberSkip, n := false, 0
	skipped := func() bool {
		switch {
		case len(stack) == 0:
			return false
		case stack[len(stack)-1].obj:
			return memberSkip
		}
		return stack[len(stack)-1].skipped
	}
	valueDone := func() {
		if len(stack) > 0 && stack[len(stack)-1].obj {
			stack[len(stack)-1].key = true
		}
	}
	var out []any
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return out, n
		}
		require.NoError(t, err)
		switch v := tok.(type) {
		case json.Delim:
			if v == '{' || v == '[' {
				stack = append(stack, frame{obj: v == '{', key: v == '{', skipped: skipped()})
			} else {
				stack = stack[:len(stack)-1]
				valueDone()
			}
		case string:
			if top := len(stack) - 1; top >= 0 && stack[top].obj && stack[top].key {
				stack[top].key = false
				switch root := len(stack) == 1; {
				case root && kind == errorPayload:
					memberSkip = v != "message" && v != "data"
				case root && kind == textOnlyResult && strings.EqualFold(v, "structuredContent"):
					memberSkip = true
				default:
					memberSkip = stack[top].skipped || slices.ContainsFunc(skippedMembers,
						func(s string) bool { return strings.EqualFold(v, s) })
				}
				break
			}
			if !skipped() {
				for _, word := range wordRun.FindAllString(v, -1) {
					if _, ok := renames[word]; ok {
						n++
					}
				}
				tok = rewriteNames(v, renames)
			}
			valueDone()
		default:
			valueDone()
		}
		out = append(out, tok)
	}
}

// tokensOf is text's tokens as encoding/json reads them.
func tokensOf(t *testing.T, text []byte) []any {
	t.Helper()
	toks, _ := refRewrite(t, text, nil, resultPayload)
	return toks
}

// requireRewritten requires out to be in as the rewrite must leave it (refRewrite), with n mentions replaced.
func requireRewritten(t *testing.T, in, out []byte, renames map[string]string, kind payloadKind, n int) {
	t.Helper()
	require.True(t, json.Valid(out), "%s", out)
	want, wantN := refRewrite(t, in, renames, kind)
	require.Equal(t, want, tokensOf(t, out), "in %s\nout %s", in, out)
	require.Equal(t, wantN, n, "in %s\nout %s", in, out)
}

// TestNameRewrite: a mention is a whole word of a string as a client decodes it, wherever the reads split it: its
// neighbours (raw, escaped, the string's own ends) are not [A-Za-z0-9_], an escape stands for its character, the
// bundle name is written plainly; nothing else of the payload changes.
func TestNameRewrite(t *testing.T) {
	text := func(s string) string { return `{"content":[{"type":"text","text":"` + s + `"}]}` }
	for _, tc := range []struct{ in, want string }{
		{"call list_items next", "call notes_list_items next"},
		{"list_items", "notes_list_items"},
		{"list_items,add_item.", "notes_list_items,notes_add_item."},
		{"a_b a_b", "notes_a_b notes_a_b"},
		{"xlist_items list_itemsx list_items_2 _list_items 9list_items list_itemslist_items", ""},
		{"(list_items) «list_items» list_items!", "(notes_list_items) «notes_list_items» notes_list_items!"},
		{`\nlist_items\t`, `\nnotes_list_items\t`},
		{`\"list_items\"`, `\"notes_list_items\"`},
		{`\\list_items\\`, `\\notes_list_items\\`},
		{`\/list_items\/`, `\/notes_list_items\/`},
		{u("0020") + "list_items" + u("0020"), u("0020") + "notes_list_items" + u("0020")},
		{u("0041") + "list_items list_items" + u("0030") + " " + u("005f") + "list_items a" + u("0061") + "_b", ""},
		{"list" + u("005f") + "items " + u("006C") + "ist_items list_item" + u("0073") + " " + u("0061") + u("005F") +
			u("0062"), "notes_list_items notes_list_items notes_list_items notes_a_b"},
		{u("00e9") + "list_items" + u("d83d") + u("de00") + "a_b", u("00e9") + "notes_list_items" + u("d83d") +
			u("de00") + "notes_a_b"},
		{"list_items" + "é" + "a_b😀a_b", "notes_list_itemsénotes_a_b😀notes_a_b"},
		{"List_items LIST_ITEMS", ""},
	} {
		in := []byte(text(tc.in))
		want := in
		if tc.want != "" {
			want = []byte(text(tc.want))
		}
		for _, chunk := range []int{0, 1, 2, 3, 5, 7} {
			out, n := rewriteIn(t, testRenames, resultPayload, in, chunk)
			require.Equal(t, string(want), string(out), "%s, in reads of %d", tc.in, chunk)
			requireRewritten(t, in, out, testRenames, resultPayload, n)
		}
	}
}

// TestNameRewriteSplitsAtEveryByte: a payload split in two at every byte, through names, escapes and multi-byte
// characters, is rewritten as when it comes at once.
func TestNameRewriteSplitsAtEveryByte(t *testing.T) {
	in := []byte(`{"content":[{"type":"text","text":"list_items é ` + u("006c") + "ist" + u("005f") + `items\n` +
		`{\"t\":\"add_item\"} a_b"}],"structuredContent":{"next":"list_items","data":"list_items","ok":true,` +
		`"n":-1.5e3}}`)
	whole, n := rewriteIn(t, testRenames, resultPayload, in, 0)
	require.Equal(t, `{"content":[{"type":"text","text":"notes_list_items é notes_list_items\n{\"t\":\"notes_add_item\"} `+
		`notes_a_b"}],"structuredContent":{"next":"notes_list_items","data":"list_items","ok":true,"n":-1.5e3}}`,
		string(whole))
	assert.Equal(t, 5, n)
	for at := range len(in) + 1 {
		w := newNameRewrite(testRenames, resultPayload)
		out := w.flush(w.write(w.write(nil, in[:at]), in[at:]))
		require.Equal(t, string(whole), string(out), "split at %d", at)
		require.Equal(t, n, w.replaced(), "split at %d", at)
	}
}

// TestNameRewriteMembers: no member's name is rewritten, nor anything in a member the rule skips (in any letter case,
// escaped too) or in _meta; everything else, nested at any depth, is.
func TestNameRewriteMembers(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`{"list_items":"list_items"}`, `{"list_items":"notes_list_items"}`},
		{`{"data":"list_items","blob":"list_items","uri":"list_items","mimeType":"list_items",` +
			`"_meta":{"x":"list_items","y":["list_items"]},"requestState":"list_items",` +
			`"inputRequests":{"q":{"method":"elicitation/create","params":{"message":"list_items"}}}}`, ""},
		{`{"Data":"list_items","MIMETYPE":"list_items","` + u("0064") + `ata":"list_items","requeſtState":"list_items",` +
			`"_META":{"a":"list_items"},"` + u("0042") + `lob":"list_items"}`, ""},
		{`{"datum":"list_items","metadata":"list_items","uris":"list_items","database":"list_items"}`,
			`{"datum":"notes_list_items","metadata":"notes_list_items","uris":"notes_list_items",` +
				`"database":"notes_list_items"}`},
		{`{"content":[{"type":"text","text":"use list_items"},{"type":"image","data":"bGlzdF9pdGVtcw==",` +
			`"mimeType":"image/png"},{"type":"resource","resource":{"uri":"file:///list_items","mimeType":"text/plain",` +
			`"text":"list_items"}},{"type":"resource_link","uri":"https://example.com/list_items","name":"list_items",` +
			`"description":"list_items"}],"structuredContent":{"next":{"tool":"add_item","tools":["list_items",` +
			`{"name":"a_b","title":"a_b","data":{"t":"a_b"}}]},"data":{"x":"list_items"}},"_meta":{"t":"list_items"},` +
			`"isError":false}`,
			`{"content":[{"type":"text","text":"use notes_list_items"},{"type":"image","data":"bGlzdF9pdGVtcw==",` +
				`"mimeType":"image/png"},{"type":"resource","resource":{"uri":"file:///list_items","mimeType":"text/plain",` +
				`"text":"notes_list_items"}},{"type":"resource_link","uri":"https://example.com/list_items",` +
				`"name":"list_items","description":"notes_list_items"}],"structuredContent":{"next":{"tool":` +
				`"notes_add_item","tools":["notes_list_items",{"name":"a_b","title":"notes_a_b","data":{"t":"a_b"}}]},` +
				`"data":{"x":"list_items"}},"_meta":{"t":"list_items"},"isError":false}`},
		{`{"type":"list_items","resultType":"list_items","id":"list_items","name":"list_items","path":"list_items",` +
			`"src":"list_items","href":"list_items","url":"list_items","NAME":"list_items","I` + u("0044") + `":"a_b",` +
			`"icons":[{"src":"https://example.com/list_items.png"}],"links":{"self":{"href":"/list_items"}}}`, ""},
		{`{"content":[{"type":"text","text":"{\"tool\":\"list_items\",\"list_items\":1,\"data\":\"a_b\"}"}]}`,
			`{"content":[{"type":"text","text":"{\"tool\":\"notes_list_items\",\"notes_list_items\":1,` +
				`\"data\":\"notes_a_b\"}"}]}`},
		{`{"structuredContent":"list_items","x":[[["a_b"]]],"n":[1,true,null,"a_b"]}`,
			`{"structuredContent":"notes_list_items","x":[[["notes_a_b"]]],"n":[1,true,null,"notes_a_b"]}`},
	} {
		in := []byte(tc.in)
		want := tc.in
		if tc.want != "" {
			want = tc.want
		}
		for _, chunk := range []int{0, 1, 4} {
			out, n := rewriteIn(t, testRenames, resultPayload, in, chunk)
			require.Equal(t, want, string(out), "in reads of %d", chunk)
			requireRewritten(t, in, out, testRenames, resultPayload, n)
		}
	}
}

// TestNameRewriteKeepsProtocolValuesAndIdentifiers (SR5 L2): a module whose renamed tools are called like the
// protocol's own values keeps them (a content block's type, MRTR's resultType), and identifiers an assistant hands
// back stay apart: an object called like a renamed tool and one called like its bundle name do not merge.
func TestNameRewriteKeepsProtocolValuesAndIdentifiers(t *testing.T) {
	protocol := map[string]string{"resource_link": "photos_resource_link", "input_required": "photos_input_required",
		"tool_use": "photos_tool_use", "album_list": "photos_album_list"}
	in := []byte(`{"content":[{"type":"resource_link","uri":"file:///a","name":"album_list"},{"type":"text",` +
		`"text":"see album_list"}],"resultType":"input_required","structuredContent":{"type":"tool_use",` +
		`"albums":[{"id":"album_list","path":"/album_list","url":"https://example.com/album_list"},` +
		`{"id":"photos_album_list","path":"/photos_album_list"}],"note":"album_list"}}`)
	out, n := rewriteIn(t, protocol, resultPayload, in, 5)
	assert.Equal(t, strings.Replace(strings.Replace(string(in), "see album_list", "see photos_album_list", 1),
		`"note":"album_list"`, `"note":"photos_album_list"`, 1), string(out))
	assert.Equal(t, 2, n)
	requireRewritten(t, in, out, protocol, resultPayload, n)
}

// TestNameRewriteTextOnly (SR5 L3): for a tool whose output schema is not plain, the result's structuredContent
// passes as it came, in any letter case, while its text is still rewritten; elsewhere a member of that name is
// nothing special.
func TestNameRewriteTextOnly(t *testing.T) {
	in := []byte(`{"content":[{"type":"text","text":"list_items"}],"structuredContent":{"next":"list_items"},` +
		`"StructuredContent":"a_b","x":{"structuredContent":"a_b"}}`)
	for _, chunk := range []int{0, 1, 3} {
		out, n := rewriteIn(t, testRenames, textOnlyResult, in, chunk)
		assert.Equal(t, `{"content":[{"type":"text","text":"notes_list_items"}],"structuredContent":`+
			`{"next":"list_items"},"StructuredContent":"a_b","x":{"structuredContent":"notes_a_b"}}`, string(out))
		requireRewritten(t, in, out, testRenames, textOnlyResult, n)
	}
	out, _ := rewriteIn(t, testRenames, resultPayload, in, 0)
	assert.Contains(t, string(out), `"structuredContent":{"next":"notes_list_items"}`, "a plain schema's result is")
}

// TestNameRewriteAllocatesNothingPerMember (SR5 N1): the rewrite compares member names as bytes, so an answer of many
// members, short or long (past the 32 bytes Go keeps a string on the stack for), costs no more allocations than one
// of a single member.
func TestNameRewriteAllocatesNothingPerMember(t *testing.T) {
	payload := func(members int) []byte {
		var b strings.Builder
		b.WriteString(`{"items":[`)
		for i := range members {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`{"id":"x","a_member_name_that_is_longer_than_32_by":"list_items","inputRequests":0}`)
		}
		b.WriteString(`]}`)
		return []byte(b.String())
	}
	allocs := func(p []byte) float64 {
		out := make([]byte, 0, 4*len(p))
		return testing.AllocsPerRun(20, func() {
			w := newNameRewrite(testRenames, resultPayload)
			out = w.flush(w.write(out[:0], p))
		})
	}
	assert.Equal(t, allocs(payload(1)), allocs(payload(2000)))
}

// TestNameRewriteError: of a JSON-RPC error only the message and the data are rewritten, data by the rule of a
// result; its code and any other member stay.
func TestNameRewriteError(t *testing.T) {
	in := []byte(`{"code":-32602,"message":"call list_items first","data":{"hint":"a_b","uri":"list_items",` +
		`"data":"list_items"},"other":"list_items"}`)
	out, n := rewriteIn(t, testRenames, errorPayload, in, 3)
	assert.Equal(t, `{"code":-32602,"message":"call notes_list_items first","data":{"hint":"notes_a_b",`+
		`"uri":"list_items","data":"list_items"},"other":"list_items"}`, string(out))
	requireRewritten(t, in, out, testRenames, errorPayload, n)
	assert.True(t, rpcError(out), "still an error every client reads")

	out, _ = rewriteIn(t, testRenames, errorPayload, []byte(`{"code":1,"message":"m","data":"a_b list_items"}`), 0)
	assert.Equal(t, `{"code":1,"message":"m","data":"notes_a_b notes_list_items"}`, string(out), "data of any kind")
}

// TestNameRewriteBrokenOff: a payload the module breaks off, in a word, in an escape or anywhere, comes out as it
// came up to there: the word held back goes out unchanged, and the relay's scan closes it into valid JSON.
func TestNameRewriteBrokenOff(t *testing.T) {
	for _, in := range []string{
		`{"content":[{"type":"text","text":"call list_it`,
		`{"content":[{"type":"text","text":"call list_items`,
		`{"content":[{"type":"text","text":"call list\u00`,
		`{"content":[{"type":"text","text":"a_b \`,
		`{"content":[{"type":"text","text":"a_b"}],"structuredContent":{"da`,
		`{"content":[{"type":"text","text":"a_b"}],"n":12`,
	} {
		for _, chunk := range []int{0, 1} {
			out, _ := rewriteIn(t, testRenames, resultPayload, []byte(in), chunk)
			want := strings.ReplaceAll(in, `"a_b`, `"notes_a_b`)
			require.Equal(t, want, string(out), "in reads of %d", chunk)
			var s jsonScan
			for _, b := range []byte(in) {
				require.NoError(t, s.feed(b))
			}
			assert.True(t, json.Valid(append(out, s.complete()...)), "%s closes into valid JSON", out)
		}
	}
}

// TestNameRewriteNothingRenamed: a module with nothing renamed has no rewrite, and its answer passes byte for byte.
func TestNameRewriteNothingRenamed(t *testing.T) {
	for _, renames := range []map[string]string{nil, {}, {"same_name": "same_name"}, {"not a name": "x_y", "x_y": "a-b"}} {
		w := newNameRewrite(renames, resultPayload)
		require.Nil(t, w, "%v", renames)
		in := []byte(`{"content":[{"type":"text","text":"same_name x_y ` + u("0041") + `"}]}` + "\xff")
		assert.Equal(t, in, w.flush(w.write(nil, in)))
		assert.Zero(t, w.replaced())
	}
}

// TestBundleRenamesAreTheModulesOwn: a call's map is its module's renamed tools only, from the bundle's one name
// table: two modules with a tool of the same name each have their own bundle name for it, and a name without "_", or
// one the bundle keeps, is not in it.
func TestBundleRenamesAreTheModulesOwn(t *testing.T) {
	member := func(id string, tools ...string) modules.BundleMember {
		man := contract.Manifest{ID: id}
		for _, n := range tools {
			man.Tools = append(man.Tools, contract.Tool{Name: n})
		}
		return modules.BundleMember{Manifest: man}
	}
	b := modules.MakeBundle([]modules.BundleMember{member("notes", "note_add", "notes_list", "show"),
		member("diary", "note_add", "diary_read")}, nil)
	require.Len(t, b.Tools, 5, "%+v", b.LeftOut)
	assert.Equal(t, map[string]string{"note_add": "notes_note_add"}, bundleRenames(b, 0))
	assert.Equal(t, map[string]string{"note_add": "diary_note_add"}, bundleRenames(b, 1))
	assert.Empty(t, bundleRenames(modules.MakeBundle([]modules.BundleMember{member("diary", "diary_read")}, nil), 0))
}

// fuzzRenames are the renames of the fuzz targets: short names the fuzzer finds, and one of a real length.
var fuzzRenames = map[string]string{"a_b": "photos_a_b", "x_": "photos_x_", "list_items": "photos_list_items"}

// FuzzBundleRewrite: whatever the payload and however it is split, the output is valid JSON (and valid UTF-8) exactly
// when the input is; with nothing renamed it is the input byte for byte; and the output decodes to the reference's
// reading (refRewrite), with as many mentions replaced. The rewrite never holds more than one word back.
func FuzzBundleRewrite(f *testing.F) {
	for _, s := range []string{
		`{"content":[{"type":"text","text":"a_b x_ list_items"}]}`, `"a_b"`, `["x_",{"x_":"x_"}]`,
		`{"code":1,"message":"a_b","data":{"uri":"a_b","t":"x_"},"x":"a_b"}`,
		`{"data":"a_b","Data":"a_b","_meta":{"a":"a_b"},"requeſtState":"a_b","inputRequests":{"x":"a_b"}}`,
		`{"t":"` + u("0061") + `_b a` + u("005f") + `b ` + u("0041") + `a_b a_b` + u("0030") +
			` \na_b\t \"a_b\" \\a_b\\"}`, `{"t":"a_b` + "\xff" + `a_b"}`,
		`{"t":"\ud800a_b` + u("d83d") + u("de00") + `"}`, `{"t":"a_bx_ x_a_b list_itemslist_items"}`, `{"t":"a_b`,
		`{"t":"a\u00`, `{"` + u("0064") + `ata":"a_b","t":"a_b"}`,
		`{"t":"\u00zz a_b"}`, `{"t":"\q a_b"}`, `{"t":"a_b"}x`, `[a_b]`, `{"a_b":"a_b"}`, `{"t":"` + "\x01" + `a_b"}`,
		`{"content":[{"type":"a_b","text":"a_b"}],"structuredContent":{"id":"a_b","t":"x_"},"resultType":"x_"}`,
		`{"name":"a_b","path":"a_b","src":"a_b","href":"a_b","url":"a_b","Structuredcontent":{"t":"a_b"}}`,
	} {
		for mode := range byte(8) {
			f.Add(mode, byte(0), []byte(s))
			f.Add(mode, byte(3), []byte(s))
		}
	}
	f.Fuzz(func(t *testing.T, mode, chunks byte, text []byte) {
		kind, renames := resultPayload, fuzzRenames
		switch {
		case mode&1 != 0:
			kind = errorPayload
		case mode&4 != 0:
			kind = textOnlyResult
		}
		if mode&2 != 0 {
			renames = nil
		}
		w := newNameRewrite(renames, kind)
		var out []byte
		r := &chunkReader{data: slices.Clone(text), seed: uint32(chunks)}
		buf := make([]byte, 64)
		for {
			n, err := r.Read(buf)
			out = w.write(out, buf[:n])
			if w != nil && (len(w.held) > 6*w.longest || len(w.heldWord) > w.longest) {
				t.Fatalf("the rewrite holds %d bytes of a word", len(w.held))
			}
			if err != nil {
				break
			}
		}
		out = w.flush(out)
		if renames == nil && !bytes.Equal(out, text) {
			t.Fatalf("nothing renamed, yet %q became %q", text, out)
		}
		if json.Valid(out) != json.Valid(text) || utf8.Valid(out) != utf8.Valid(text) {
			t.Fatalf("%q became %q: valid JSON %v -> %v, UTF-8 %v -> %v", text, out, json.Valid(text), json.Valid(out),
				utf8.Valid(text), utf8.Valid(out))
		}
		if json.Valid(text) {
			requireRewritten(t, text, out, renames, kind, w.replaced())
		}
	})
}

// BenchmarkNameRewrite is the rewrite's cost on a 4 MiB payload of each shape, written in the relay's reads: a text
// with no mention, one where every word is one, the same escaped, and structured records.
func BenchmarkNameRewrite(b *testing.B) {
	size := 4 << 20
	for _, shape := range []struct{ name, item string }{
		{"plain text", "lorem ipsum dolor sit amet "},
		{"mentions", "list_items "},
		{"escaped mentions", "list" + u("005f") + "items "},
		{"structured", `{"next":"list_items","data":"list_items","n":[1,2.5,true]},`},
	} {
		payload := []byte(`{"content":[{"type":"text","text":"` + strings.Repeat(shape.item, size/len(shape.item)) + `"}]}`)
		if shape.name == "structured" {
			payload = []byte(`{"content":[],"structuredContent":[` + strings.Repeat(shape.item, size/len(shape.item)) +
				`{}]}`)
		}
		b.Run(shape.name, func(b *testing.B) {
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			out := make([]byte, 0, 2*relayChunkBytes)
			for b.Loop() {
				w := newNameRewrite(testRenames, resultPayload)
				for p := payload; len(p) > 0; {
					n := min(len(p), relayChunkBytes)
					for q := p[:n]; len(q) > 0; {
						m := min(len(q), rewriteSliceBytes)
						out = w.write(out[:0], q[:m])
						q = q[m:]
					}
					p = p[n:]
				}
			}
		})
	}
}
