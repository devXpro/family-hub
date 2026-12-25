package gateway

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// The bundle names some of a module's tools otherwise than the module does (modules.MakeBundle), and a module's
// answer to a tool call names its tools by its own names ("call list_items next"), which the assistant would look for
// in vain. So the hub rewrites them in the answer as it streams to the client (bundleRelay), by the rule of the
// module's texts (rewriteNames): a mention is a whole word, its neighbours not [A-Za-z0-9_], of a tool of the module
// that answers which the bundle renamed and whose own name holds a "_" (bundleRenames); its bundle name replaces it.
// A module with nothing renamed has its answer pass byte for byte.
//
// The rule applies to the strings of the payload as a client decodes them: a JSON escape counts as the character it
// stands for ("\n" before a name is a boundary, a letter's \u escape a letter), and a name that a read splits, at any
// byte, is still found. The replacement is the bundle name written plainly. Rewritten are the strings of a
// tools/call result (the text of its content and of an embedded resource, the strings of its structuredContent) and,
// of a JSON-RPC error, the strings of its message and data. Never a member's name, and nothing in the value of a
// member whose name is, in any letter case, one of skippedMembers.
//
// nameRewrite is that rewrite of one payload: it follows the payload's strings and nesting without keeping them, and
// holds back at most one word that may still be a mention: at most the longest renamed name, each of its characters
// at most the six bytes of a \u escape. Its memory is that word and one byte per open object or array.

// skippedMembers are the members whose values the rewrite never touches, anywhere in a payload: binary payloads
// (data, blob, mimeType); the protocol's own values (type, resultType) and metadata (_meta); identifiers and
// addresses an assistant hands back or follows (id, name, path, uri, src, href, url); and what the client sends back
// to the module as it got it when it answers a request for more input (requestState, inputRequests; MRTR).
var skippedMembers = []string{"data", "blob", "mimeType", "type", "resultType", "_meta", "id", "name", "path", "uri",
	"src", "href", "url", "requestState", "inputRequests"}

// structuredContent is the member of a result that a textOnlyResult keeps as it came.
const structuredContent = "structuredContent"

// structuredContentName is structuredContent as bytes.
var structuredContentName = []byte(structuredContent)

// maxSkippedName caps the bytes of a member's name that the rewrite decodes to compare with skippedMembers and
// structuredContent: the longest of them, each character in a three-byte form that folds to it.
const maxSkippedName = 3 * len(structuredContent)

// skippedMember reports whether name, a member's name as a client decodes it, is one of skippedMembers in any letter
// case (Unicode's simple folding, as encoding/json matches a struct's fields).
func skippedMember(name string) bool {
	for _, s := range skippedMembers {
		if strings.EqualFold(name, s) {
			return true
		}
	}
	return false
}

// skippedNames are skippedMembers as bytes, for the rewrite's comparison without a string per member's name.
var skippedNames = func() [][]byte {
	out := make([][]byte, len(skippedMembers))
	for i, s := range skippedMembers {
		out[i] = []byte(s)
	}
	return out
}()

// skippedName is skippedMember of name as bytes.
func skippedName(name []byte) bool {
	for _, s := range skippedNames {
		if bytes.EqualFold(name, s) {
			return true
		}
	}
	return false
}

// payloadKind is what the payload of a response is, and so which of its members the rewrite takes.
type payloadKind uint8

const (
	// resultPayload is a tools/call result: every string the rule takes.
	resultPayload payloadKind = iota
	// textOnlyResult is a result whose structuredContent passes as it came, as the tool's output schema is not plain
	// (plainSchema): a rewritten value could fail it.
	textOnlyResult
	// errorPayload is a JSON-RPC error: its message and data.
	errorPayload
)

// wordByte is the characters a tool name is made of: a mention is a whole run of them.
var wordByte = func() (t [256]bool) {
	for b := range 256 {
		t[b] = b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
	}
	return t
}()

// plainName reports whether s is a run of wordByte characters: a name the rewrite can find, and write plainly.
func plainName(s string) bool {
	for i := range len(s) {
		if !wordByte[s[i]] {
			return false
		}
	}
	return s != ""
}

// The frames of the nesting the rewrite follows.
const (
	frameObject  uint8 = 1 << iota // an object, else an array
	frameSkipped                   // in the value of a skipped member: nothing in it is rewritten
)

// The strings of a payload.
const (
	strNone  uint8 = iota // not in a string
	strKey                // a member's name
	strText               // a string the rewrite takes
	strPlain              // a string it does not
)

// The words of a strText.
const (
	wordNone uint8 = iota // after a boundary
	wordHeld              // in a word that may still be a mention: held back
	wordLong              // in a word longer than any renamed name: passed on
)

// nameRewrite is the rewrite of renamed tools' names in one payload (a tools/call result, or a JSON-RPC error), from
// its first byte. A nil *nameRewrite passes every byte as it is.
type nameRewrite struct {
	renames map[string]string
	longest int         // the longest name renames has
	kind    payloadKind // what the payload is
	n       int         // the mentions replaced

	stack      []uint8 // the open objects and arrays (frameObject, frameSkipped)
	expectKey  bool    // in an object, the next string is a member's name
	memberSkip bool    // the value of the object's member being read is skipped

	str     uint8   // the string being read
	esc     bool    // in an escape
	hexLeft uint8   // the hex digits of a \u escape still to come
	code    rune    // the \u escape's value so far
	escRaw  [6]byte // the escape's bytes so far
	escLen  int

	key    [maxSkippedName]byte // the member's name being read, decoded, while it may be one of skippedMembers
	keyLen int                  // -1: it is none of them

	word     uint8
	held     []byte // the word held back, as it came
	heldWord []byte // and decoded
}

// newNameRewrite is the rewrite of renames (a tool's own name -> its bundle name) in a payload of kind; nil when
// renames has nothing to rewrite. A pair the rewrite could not find or write plainly (a name that is not a run of
// [A-Za-z0-9_]) is left out: a tool name never is one.
func newNameRewrite(renames map[string]string, kind payloadKind) *nameRewrite {
	w := &nameRewrite{renames: map[string]string{}, kind: kind}
	for from, to := range renames {
		if from != to && plainName(from) && plainName(to) {
			w.renames[from] = to
			w.longest = max(w.longest, len(from))
		}
	}
	if len(w.renames) == 0 {
		return nil
	}
	w.held = make([]byte, 0, 6*w.longest)
	w.heldWord = make([]byte, 0, w.longest)
	return w
}

// write appends p, the next bytes of the payload, to out with every mention in it rewritten, and returns out. What
// may still be a mention is held back until the bytes after it tell.
func (w *nameRewrite) write(out, p []byte) []byte {
	if w == nil {
		return append(out, p...)
	}
	for len(p) > 0 {
		var n int
		out, n = w.step(out, p)
		p = p[n:]
	}
	return out
}

// flush appends what the rewrite holds back, as it came, and returns out: for a payload that ends here, cut short.
func (w *nameRewrite) flush(out []byte) []byte {
	if w == nil {
		return out
	}
	out = append(out, w.held...)
	out = append(out, w.escRaw[:w.escLen]...)
	w.held, w.heldWord, w.escLen, w.esc, w.hexLeft = w.held[:0], w.heldWord[:0], 0, false, 0
	if w.word == wordHeld {
		w.word = wordLong // the rest of the word, if any came, is no mention either
	}
	return out
}

// replaced is how many mentions the rewrite replaced.
func (w *nameRewrite) replaced() int {
	if w == nil {
		return 0
	}
	return w.n
}

// step takes the first bytes of p, one or a run that changes nothing it follows, and returns out with what they
// give, and how many it took.
func (w *nameRewrite) step(out, p []byte) ([]byte, int) {
	b := p[0]
	switch {
	case w.str == strNone:
		w.structural(b)
		return append(out, b), 1
	case w.esc:
		return w.escByte(out, b), 1
	case b == '"':
		out = w.endWord(out)
		if w.str == strKey {
			w.memberSkip = w.topSkipped() || w.skipsMember()
		}
		w.str = strNone
		return append(out, b), 1
	case b == '\\':
		w.esc, w.hexLeft, w.escRaw[0], w.escLen = true, 0, b, 1
		return out, 1
	case w.str == strKey:
		w.keyByte(b)
		return append(out, b), 1
	case w.str == strPlain:
		n := 1
		for n < len(p) && p[n] != '"' && p[n] != '\\' {
			n++
		}
		return append(out, p[:n]...), n
	case wordByte[b]:
		n := 1
		for n < len(p) && wordByte[p[n]] {
			n++
		}
		return w.wordRun(out, p[:n], n < len(p) && p[n] != '\\'), n
	}
	out = w.endWord(out)
	n := 1
	for n < len(p) && !wordByte[p[n]] && p[n] != '"' && p[n] != '\\' {
		n++
	}
	return append(out, p[:n]...), n
}

// wordRun reads run, characters of a word in a strText as they came, none escaped; ended says that the byte after
// them is a boundary (no character of a word, no escape that may stand for one). A word that ends in the read is
// decided at once; one that may go on is held back.
func (w *nameRewrite) wordRun(out, run []byte, ended bool) []byte {
	switch w.word {
	case wordLong:
		return append(out, run...)
	case wordNone:
		if ended {
			if name, ok := w.renames[string(run)]; ok {
				w.n++
				return append(out, name...)
			}
			return append(out, run...)
		}
		w.held, w.heldWord, w.word = w.held[:0], w.heldWord[:0], wordHeld
	}
	if len(w.heldWord)+len(run) > w.longest { // longer than any renamed name
		out = append(append(out, w.held...), run...)
		w.held, w.heldWord, w.word = w.held[:0], w.heldWord[:0], wordLong
		return out
	}
	w.held = append(w.held, run...)
	w.heldWord = append(w.heldWord, run...)
	return out
}

// structural reads b outside the strings: the nesting, and what the next string is.
func (w *nameRewrite) structural(b byte) {
	switch b {
	case '{', '[':
		f := uint8(0)
		if b == '{' {
			f = frameObject
		}
		if w.valueSkipped() {
			f |= frameSkipped
		}
		w.stack = append(w.stack, f)
		w.expectKey = b == '{'
	case '}', ']':
		if len(w.stack) > 0 {
			w.stack = w.stack[:len(w.stack)-1]
		}
		w.expectKey = false
	case ',':
		w.expectKey = w.inObject()
	case '"':
		switch {
		case w.inObject() && w.expectKey:
			w.str, w.keyLen, w.expectKey = strKey, 0, false
		case w.valueSkipped():
			w.str = strPlain
		default:
			w.str, w.word = strText, wordNone
		}
	}
}

func (w *nameRewrite) inObject() bool {
	return len(w.stack) > 0 && w.stack[len(w.stack)-1]&frameObject != 0
}

// topSkipped reports whether the innermost open object or array is in a skipped value.
func (w *nameRewrite) topSkipped() bool {
	return len(w.stack) > 0 && w.stack[len(w.stack)-1]&frameSkipped != 0
}

// valueSkipped reports whether the value that starts now is skipped: an object's member by its name, an array's
// element as the array is.
func (w *nameRewrite) valueSkipped() bool {
	if w.inObject() {
		return w.memberSkip
	}
	return w.topSkipped()
}

// skipsMember reports whether the value of the member whose name was just read is skipped by its name: one of
// skippedMembers; of a JSON-RPC error's own members, all but message and data; a textOnlyResult's structuredContent.
// It compares bytes, with no string per name.
func (w *nameRewrite) skipsMember() bool {
	known := w.keyLen >= 0
	name := w.key[:max(w.keyLen, 0)]
	if len(w.stack) == 1 {
		switch w.kind {
		case errorPayload:
			return !known || (string(name) != "message" && string(name) != "data")
		case textOnlyResult:
			if known && bytes.EqualFold(name, structuredContentName) {
				return true
			}
		}
	}
	return known && skippedName(name)
}

// keyByte reads b, a byte of a member's name as it came.
func (w *nameRewrite) keyByte(b byte) {
	switch {
	case w.keyLen < 0:
	case w.keyLen == len(w.key):
		w.keyLen = -1
	default:
		w.key[w.keyLen] = b
		w.keyLen++
	}
}

// escByte reads b, the next byte of an escape; the escape's bytes are held until it is whole.
func (w *nameRewrite) escByte(out []byte, b byte) []byte {
	w.escRaw[w.escLen] = b
	w.escLen++
	if w.escLen == 2 { // the byte after the backslash
		if b == 'u' {
			w.hexLeft, w.code = 4, 0
			return out
		}
		w.esc = false
		return w.escaped(out, simpleEscape(b))
	}
	h, ok := hexDigit(b)
	if !ok { // no escape JSON has: a character that is no letter, as it came
		w.esc, w.hexLeft = false, 0
		return w.escaped(out, -1)
	}
	w.code = w.code<<4 | rune(h)
	if w.hexLeft--; w.hexLeft > 0 {
		return out
	}
	w.esc = false
	return w.escaped(out, w.code)
}

// escaped is a whole escape that decodes to c (-1: none JSON has), its bytes as they came in escRaw.
func (w *nameRewrite) escaped(out []byte, c rune) []byte {
	raw := w.escRaw[:w.escLen]
	w.escLen = 0
	switch w.str {
	case strKey:
		var enc [utf8.UTFMax]byte
		n := 0
		if c >= 0 {
			n = utf8.EncodeRune(enc[:], c)
		} else {
			w.keyLen = -1
		}
		for _, b := range enc[:n] {
			w.keyByte(b)
		}
	case strText:
		if c >= 0 && c < utf8.RuneSelf && wordByte[c] {
			return w.wordChar(out, byte(c), raw)
		}
		out = w.endWord(out)
	}
	return append(out, raw...)
}

// wordChar reads c, a character of a word in a strText, which came as raw.
func (w *nameRewrite) wordChar(out []byte, c byte, raw []byte) []byte {
	switch w.word {
	case wordNone:
		w.word = wordHeld
		w.held = append(w.held[:0], raw...)
		w.heldWord = append(w.heldWord[:0], c)
		return out
	case wordHeld:
		if len(w.heldWord) < w.longest {
			w.held = append(w.held, raw...)
			w.heldWord = append(w.heldWord, c)
			return out
		}
		out = append(append(out, w.held...), raw...)
		w.held, w.heldWord, w.word = w.held[:0], w.heldWord[:0], wordLong
		return out
	}
	return append(out, raw...)
}

// endWord ends the word being read at a boundary: a held word that is a renamed name goes out as its bundle name,
// any other as it came.
func (w *nameRewrite) endWord(out []byte) []byte {
	if w.word == wordHeld {
		if name, ok := w.renames[string(w.heldWord)]; ok {
			out = append(out, name...)
			w.n++
		} else {
			out = append(out, w.held...)
		}
		w.held, w.heldWord = w.held[:0], w.heldWord[:0]
	}
	w.word = wordNone
	return out
}

// simpleEscape is the character the escape "\" b stands for, -1 for none JSON has.
func simpleEscape(b byte) rune {
	switch b {
	case '"', '\\', '/':
		return rune(b)
	case 'b':
		return '\b'
	case 'f':
		return '\f'
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	}
	return -1
}

func hexDigit(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

// rewriteValue is v, a payload's value decoded (encoding/json's types), with the rule of nameRewrite applied: every
// string in it rewritten (rewriteNames), but no member's name and nothing in a member of skippedMembers. It changes v
// in place and reports whether anything changed.
func rewriteValue(v any, renames map[string]string) (any, bool) {
	switch x := v.(type) {
	case string:
		n := rewriteNames(x, renames)
		return n, n != x
	case []any:
		changed := false
		for i, e := range x {
			if n, ok := rewriteValue(e, renames); ok {
				x[i], changed = n, true
			}
		}
		return x, changed
	case map[string]any:
		changed := false
		for k, e := range x {
			if skippedMember(k) {
				continue
			}
			if n, ok := rewriteValue(e, renames); ok {
				x[k], changed = n, true
			}
		}
		return x, changed
	}
	return v, false
}
