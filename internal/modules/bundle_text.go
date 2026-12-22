package modules

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// A module's names, descriptions and instructions are the module's words; the bundle shows them next to other
// modules' and its own. Before it does, it normalises them (Clean), so that what a reader tells apart is what the
// hub compares: no invisible characters, no look-alike spaces, the compatibility forms of letters folded (NFKC).
// Skeleton goes one step further for comparisons only, folding letter case and the letters, digits and signs that a
// reader could take for one another.

// Clean is module text as the bundle shows it: NFKC, without the characters Unicode says to render invisible
// (Default_Ignorable_Code_Point: format characters such as zero-width spaces and joiners, direction marks and
// overrides and the byte order mark; the combining grapheme joiner, variation selectors, Hangul fillers) and other
// control characters, every line break as "\n" and every other space character, the braille blank (U+2800)
// included, as a plain space.
func Clean(s string) string {
	s = norm.NFKC.String(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s))
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\u2028', r == '\u2029', r == '\u0085', r == '\v', r == '\f':
			return '\n'
		case unicode.IsSpace(r), r == '\u2800':
			return ' '
		case defaultIgnorable(r), unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

// defaultIgnorable reports whether r is a Default_Ignorable_Code_Point of Unicode (DerivedCoreProperties: format
// characters, Other_Default_Ignorable_Code_Point and the variation selectors), or another format character.
func defaultIgnorable(r rune) bool {
	return unicode.In(r, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// Skeleton is s as the bundle compares texts that a reader could take for each other: Clean, in lower case, with the
// look-alikes of lookAlike folded to one letter each. It is for comparisons only, never shown.
func Skeleton(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0xab70 && r <= 0xabbf || r >= 0x13f8 && r <= 0x13fd { // Cherokee small letters: as the capitals
			r = unicode.ToUpper(r)
		}
		if l, ok := lookAlike[r]; ok { // capitals first: a capital I reads as a small l
			return l
		}
		r = unicode.ToLower(r)
		if l, ok := lookAlike[r]; ok {
			return l
		}
		return r
	}, Clean(s))
}

// lookAlike maps letters, digits and signs to the Latin letter a reader could take them for (after the letters'
// lower case, where it has none of its own). It is a small part of the confusables of Unicode's UTS #39, for the
// scripts module names are likely to borrow from: Latin's own (I, l, 1 and | read as one; O and 0 as one; the
// small capitals), Cyrillic, Greek and Cherokee. Two names it makes equal are shown with their ids; a pair it misses
// (other scripts, look-alikes of several letters such as "rn" for "m") still shows two different ids in the tool
// names.
var lookAlike = map[rune]rune{
	// Latin: one letter for I, l, 1 and |, and for O and 0
	'I': 'l', 'i': 'l', '1': 'l', '|': 'l', '\u01c0': 'l', '\u0131': 'l', '0': 'o',
	'\u0237': 'j', '\u0251': 'a', '\u0261': 'g',
	// Latin small capitals
	'\u1d00': 'a', '\u0299': 'b', '\u1d04': 'c', '\u1d05': 'd', '\u1d07': 'e', '\ua730': 'f', '\u0262': 'g',
	'\u029c': 'h', '\u026a': 'l', '\u1d0a': 'j', '\u1d0b': 'k', '\u029f': 'l', '\u1d0d': 'm', '\u0274': 'n',
	'\u1d0f': 'o', '\u1d18': 'p', '\u0280': 'r', '\ua731': 's', '\u1d1b': 't', '\u1d1c': 'u', '\u1d20': 'v',
	'\u1d21': 'w', '\u028f': 'y', '\u1d22': 'z',
	// Cyrillic capitals that look like other Latin letters than their small forms, and small letters
	'\u0406': 'l', '\u04c0': 'l', '\u0408': 'j', '\u04ae': 'y',
	'\u0430': 'a', '\u0432': 'b', '\u0435': 'e', '\u0451': 'e', '\u0456': 'l', '\u0457': 'l', '\u0458': 'j',
	'\u043a': 'k', '\u043c': 'm', '\u043d': 'h', '\u043e': 'o', '\u043f': 'n', '\u0440': 'p', '\u0441': 'c',
	'\u0442': 't', '\u0443': 'y', '\u0445': 'x', '\u0455': 's', '\u0501': 'd', '\u04bb': 'h', '\u04cf': 'l',
	'\u051b': 'q', '\u051d': 'w', '\u044c': 'b',
	// Greek capitals that look like other Latin letters than their small forms, and small letters
	'\u0396': 'z', '\u0397': 'h', '\u0399': 'l', '\u039c': 'm', '\u039d': 'n', '\u03a1': 'p', '\u03a4': 't',
	'\u03a5': 'y', '\u03a7': 'x', '\u0392': 'b', '\u039a': 'k',
	'\u03b1': 'a', '\u03b2': 'b', '\u03b3': 'y', '\u03b5': 'e', '\u03b7': 'n', '\u03b9': 'l', '\u03ba': 'k',
	'\u03bd': 'v', '\u03bf': 'o', '\u03c1': 'p', '\u03c4': 't', '\u03c5': 'u', '\u03c7': 'x', '\u03f2': 'c',
	'\u03c9': 'w',
	// Cherokee
	'\u13a0': 'd', '\u13a1': 'r', '\u13a2': 't', '\u13a5': 'l', '\u13a9': 'y', '\u13aa': 'a', '\u13ab': 'j',
	'\u13ac': 'e', '\u13b3': 'w', '\u13b7': 'm', '\u13bb': 'h', '\u13c0': 'g', '\u13c2': 'h', '\u13c3': 'z',
	'\u13cf': 'b', '\u13d2': 'r', '\u13d4': 'w', '\u13d5': 's', '\u13d9': 'v', '\u13da': 's', '\u13de': 'l',
	'\u13df': 'c', '\u13e2': 'p', '\u13e6': 'k', '\u13f4': 'b',
}
