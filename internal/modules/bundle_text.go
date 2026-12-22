package modules

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// A module's names, descriptions and instructions are the module's words; the bundle shows them next to other
// modules' and its own. Before it does, it normalises them (Clean), so that what a reader tells apart is what the
// hub compares: no invisible characters, no look-alike spaces, the compatibility forms of letters folded (NFKC).
// Skeleton goes one step further for comparisons only, folding letter case and the letters of other scripts that look
// like Latin ones.

// Clean is module text as the bundle shows it: NFKC, without format characters (Unicode Cf: zero-width spaces and
// joiners, direction marks and overrides, the byte order mark) and other control characters, every line break as
// "\n" and every other space character as a plain space.
func Clean(s string) string {
	s = norm.NFKC.String(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s))
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == ' ', r == ' ', r == '\u0085', r == '\v', r == '\f':
			return '\n'
		case unicode.IsSpace(r):
			return ' '
		case unicode.Is(unicode.Cf, r), unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

// Skeleton is s as the bundle compares texts that a reader could take for each other: Clean, in lower case, with the
// Cyrillic and Greek letters that look like Latin ones folded to those.
func Skeleton(s string) string {
	return strings.Map(func(r rune) rune {
		if l, ok := lookAlike[r]; ok {
			return l
		}
		return r
	}, strings.ToLower(Clean(s)))
}

// lookAlike maps lower-case letters of other scripts to the Latin letters they look like.
var lookAlike = map[rune]rune{
	// Cyrillic
	'\u0430': 'a', '\u0432': 'b', '\u0435': 'e', '\u0451': 'e', '\u0456': 'i', '\u0457': 'i', '\u0458': 'j',
	'\u043a': 'k', '\u043c': 'm', '\u043d': 'h', '\u043e': 'o', '\u043f': 'n', '\u0440': 'p', '\u0441': 'c',
	'\u0442': 't', '\u0443': 'y', '\u0445': 'x', '\u0455': 's', '\u0501': 'd', '\u04bb': 'h', '\u04cf': 'l',
	'\u051b': 'q', '\u051d': 'w', '\u044c': 'b',
	// Greek
	'\u03b1': 'a', '\u03b2': 'b', '\u03b3': 'y', '\u03b5': 'e', '\u03b7': 'n', '\u03b9': 'i', '\u03ba': 'k',
	'\u03bd': 'v', '\u03bf': 'o', '\u03c1': 'p', '\u03c4': 't', '\u03c5': 'u', '\u03c7': 'x', '\u03f2': 'c',
	'\u03c9': 'w',
	// Latin look-alikes
	'\u0131': 'i', '\u0237': 'j', '\u0251': 'a', '\u0261': 'g',
}
