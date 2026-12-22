package gateway

import "errors"

// jsonScan follows one JSON text byte by byte, as RFC 8259 has it (UTF-8, section 8.1, included), without keeping
// any of it: the bundle reads a module's answer with it (bundle_relay.go), to find the members of a message and where
// a value ends while the value streams on, and to close a value that the module cut short into valid JSON
// (complete). Its memory is its stack of open objects and arrays, at most maxJSONDepth.
type jsonScan struct {
	stack  []jsonFrame
	scalar uint8 // the string, number or literal being read, if any
	key    bool  // the string is an object's key
	esc    bool  // in a string, after a backslash
	hex    uint8 // in a string, the hex digits of a \u escape still to come
	// in a string, the continuation bytes of a UTF-8 character still to come, and the range the next one is in
	cont           uint8
	contLo, contHi byte
	num            uint8 // the state of the number being read
	lit            string
	rootDone       bool // the text's value is complete: only white space may follow
}

// jsonFrame is an open object or array, and what it expects next.
type jsonFrame struct {
	obj   bool
	state uint8
}

// maxJSONDepth caps the nesting of a module's answer the bundle passes on, the whole message counted, as the MCP Go
// SDK's decoder caps it: its client fails the whole connection on a message nested deeper.
const maxJSONDepth = 1000

// The states of a jsonFrame.
const (
	fsFirst uint8 = iota // after '{' or '[': a key (object) or a value (array), or the end
	fsColon              // object: after a key, ':'
	fsValue              // a value: after ':', or after ',' in an array
	fsAfter              // after a value: ',' or the end
	fsKey                // object: after ',', a key
)

// The scalars.
const (
	scNone uint8 = iota
	scString
	scNumber
	scLiteral
)

// The states of a number.
const (
	numMinus     uint8 = iota // after '-'
	numZero                   // a leading 0
	numInt                    // digits
	numDot                    // after '.'
	numFrac                   // digits after '.'
	numExp                    // after 'e'
	numExpSign                // after 'e+' or 'e-'
	numExpDigits              // digits of the exponent
)

var errNotJSON = errors.New("not JSON")

// feed reads the next byte b of the text; an error is a byte that JSON does not allow there (or nesting past
// maxJSONDepth), after which the scan is over.
func (s *jsonScan) feed(b byte) error {
	switch s.scalar {
	case scString:
		return s.inString(b)
	case scLiteral:
		if b != s.lit[0] {
			return errNotJSON
		}
		s.lit = s.lit[1:]
		if s.lit == "" {
			s.scalar = scNone
			s.valueDone()
		}
		return nil
	case scNumber:
		if s.inNumber(b) {
			return nil
		}
		if !numberDone(s.num) {
			return errNotJSON
		}
		s.scalar = scNone
		s.valueDone() // b follows the number
	}
	return s.structural(b)
}

func (s *jsonScan) inString(b byte) error {
	switch {
	case s.cont > 0:
		if b < s.contLo || b > s.contHi {
			return errNotJSON
		}
		s.cont, s.contLo, s.contHi = s.cont-1, 0x80, 0xBF
	case b >= 0x80:
		return s.utf8Start(b)
	case s.hex > 0:
		if !isHexDigit(b) {
			return errNotJSON
		}
		s.hex--
	case s.esc:
		switch b {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		case 'u':
			s.hex = 4
		default:
			return errNotJSON // the scan stays where it was, for complete
		}
		s.esc = false
	case b == '"':
		s.scalar = scNone
		if s.key {
			s.key = false
			s.stack[len(s.stack)-1].state = fsColon
			return nil
		}
		s.valueDone()
	case b == '\\':
		s.esc = true
	case b < 0x20:
		return errNotJSON
	}
	return nil
}

// utf8Start reads b, the first byte of a character of more than one byte (Unicode's table 3-7 of well-formed UTF-8:
// no overlong forms, no surrogates, nothing past U+10FFFF).
func (s *jsonScan) utf8Start(b byte) error {
	s.contLo, s.contHi = 0x80, 0xBF
	switch {
	case b >= 0xC2 && b <= 0xDF:
		s.cont = 1
	case b == 0xE0:
		s.cont, s.contLo = 2, 0xA0
	case b == 0xED:
		s.cont, s.contHi = 2, 0x9F
	case b >= 0xE1 && b <= 0xEF:
		s.cont = 2
	case b == 0xF0:
		s.cont, s.contLo = 3, 0x90
	case b >= 0xF1 && b <= 0xF3:
		s.cont = 3
	case b == 0xF4:
		s.cont, s.contHi = 3, 0x8F
	default:
		return errNotJSON
	}
	return nil
}

func (s *jsonScan) inNumber(b byte) bool {
	digit := b >= '0' && b <= '9'
	exp := b == 'e' || b == 'E'
	switch s.num {
	case numMinus:
		switch {
		case b == '0':
			s.num = numZero
		case digit:
			s.num = numInt
		default:
			return false
		}
	case numZero, numInt, numFrac:
		switch {
		case digit && s.num != numZero:
		case b == '.' && s.num != numFrac:
			s.num = numDot
		case exp:
			s.num = numExp
		default:
			return false
		}
	case numDot:
		if !digit {
			return false
		}
		s.num = numFrac
	case numExp:
		switch {
		case b == '+' || b == '-':
			s.num = numExpSign
		case digit:
			s.num = numExpDigits
		default:
			return false
		}
	case numExpSign, numExpDigits:
		if !digit {
			return false
		}
		s.num = numExpDigits
	}
	return true
}

func numberDone(n uint8) bool {
	return n == numZero || n == numInt || n == numFrac || n == numExpDigits
}

func (s *jsonScan) structural(b byte) error {
	if b == ' ' || b == '\t' || b == '\n' || b == '\r' {
		return nil
	}
	if s.rootDone {
		return errNotJSON
	}
	if len(s.stack) == 0 {
		return s.beginValue(b)
	}
	top := &s.stack[len(s.stack)-1]
	switch top.state {
	case fsFirst:
		switch {
		case top.obj && b == '}', !top.obj && b == ']':
			s.pop()
		case top.obj && b == '"':
			s.scalar, s.key = scString, true
		case top.obj:
			return errNotJSON
		default:
			return s.beginValue(b)
		}
	case fsKey:
		if b != '"' {
			return errNotJSON
		}
		s.scalar, s.key = scString, true
	case fsColon:
		if b != ':' {
			return errNotJSON
		}
		top.state = fsValue
	case fsValue:
		return s.beginValue(b)
	case fsAfter:
		switch {
		case b == ',' && top.obj:
			top.state = fsKey
		case b == ',':
			top.state = fsValue
		case top.obj && b == '}', !top.obj && b == ']':
			s.pop()
		default:
			return errNotJSON
		}
	}
	return nil
}

func (s *jsonScan) beginValue(b byte) error {
	switch {
	case b == '{' || b == '[':
		if len(s.stack) >= maxJSONDepth {
			return errNotJSON
		}
		s.stack = append(s.stack, jsonFrame{obj: b == '{', state: fsFirst})
	case b == '"':
		s.scalar = scString
	case b == '-':
		s.scalar, s.num = scNumber, numMinus
	case b == '0':
		s.scalar, s.num = scNumber, numZero
	case b >= '1' && b <= '9':
		s.scalar, s.num = scNumber, numInt
	case b == 't':
		s.scalar, s.lit = scLiteral, "true"[1:]
	case b == 'f':
		s.scalar, s.lit = scLiteral, "false"[1:]
	case b == 'n':
		s.scalar, s.lit = scLiteral, "null"[1:]
	default:
		return errNotJSON
	}
	return nil
}

func (s *jsonScan) pop() {
	s.stack = s.stack[:len(s.stack)-1]
	s.valueDone()
}

// valueDone ends a value in the innermost open object or array, or the text's own value.
func (s *jsonScan) valueDone() {
	if len(s.stack) == 0 {
		s.rootDone = true
		return
	}
	s.stack[len(s.stack)-1].state = fsAfter
}

// depth is the number of open objects and arrays.
func (s *jsonScan) depth() int { return len(s.stack) }

// inMemberValue reports whether the scan is inside the value of a member of the text's own object (the text's
// value is an object): inside an object or array in it, or inside a scalar member value.
func (s *jsonScan) inMemberValue() bool {
	return len(s.stack) > 1 || (len(s.stack) == 1 && s.scalar != scNone && !s.key)
}

// inMemberNumber reports whether the scan is inside a number that is the value of a member of the text's own
// object: the byte that ends it is not part of the value, even when that byte ends the text's object too.
func (s *jsonScan) inMemberNumber() bool {
	return len(s.stack) == 1 && s.scalar == scNumber
}

// inMemberName reports whether the scan is inside the name of a member of the text's own object.
func (s *jsonScan) inMemberName() bool {
	return len(s.stack) == 1 && s.scalar == scString && s.key
}

// complete is what closes the text into valid JSON where the scan stands: the rest of a UTF-8 character, an escape, a
// string, a number or a literal, a null for a value still missing (a member name for a member still missing), and the
// ends of the open objects and arrays. The scan is over afterwards.
func (s *jsonScan) complete() []byte {
	var out []byte
	for !s.rootDone {
		var b byte
		switch s.scalar {
		case scString:
			switch {
			case s.cont > 0: // the character cut in its bytes ends as some character
				b = s.contLo
			case s.hex > 0:
				b = '0'
			case s.esc:
				b = '\\'
			default:
				b = '"'
			}
		case scLiteral:
			b = s.lit[0]
		case scNumber:
			switch {
			case !numberDone(s.num):
				b = '0'
			case len(s.stack) == 0:
				s.scalar, s.rootDone = scNone, true
				continue
			default:
				b = s.closer()
			}
		default:
			if len(s.stack) == 0 {
				b = 'n'
				break
			}
			switch s.stack[len(s.stack)-1].state {
			case fsFirst, fsAfter:
				b = s.closer()
			case fsColon:
				b = ':'
			case fsValue:
				b = 'n'
			case fsKey:
				b = '"'
			}
		}
		_ = s.feed(b) // every byte chosen here is one the scan takes
		out = append(out, b)
	}
	return out
}

// closer ends the innermost open object or array.
func (s *jsonScan) closer() byte {
	if s.stack[len(s.stack)-1].obj {
		return '}'
	}
	return ']'
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}
