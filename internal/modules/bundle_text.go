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
		case r == '\n', r == ' ', r == ' ', r == '\u0085', r == '\v', r == '\f':
			return '\n'
		case unicode.IsSpace(r), r == '⠀':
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
	'I': 'l', 'i': 'l', '1': 'l', '|': 'l', 'ǀ': 'l', 'ı': 'l', '0': 'o',
	'ȷ': 'j', 'ɑ': 'a', 'ɡ': 'g',
	// Latin small capitals
	'ᴀ': 'a', 'ʙ': 'b', 'ᴄ': 'c', 'ᴅ': 'd', 'ᴇ': 'e', 'ꜰ': 'f', 'ɢ': 'g',
	'ʜ': 'h', 'ɪ': 'l', 'ᴊ': 'j', 'ᴋ': 'k', 'ʟ': 'l', 'ᴍ': 'm', 'ɴ': 'n',
	'ᴏ': 'o', 'ᴘ': 'p', 'ʀ': 'r', 'ꜱ': 's', 'ᴛ': 't', 'ᴜ': 'u', 'ᴠ': 'v',
	'ᴡ': 'w', 'ʏ': 'y', 'ᴢ': 'z',
	// Cyrillic capitals that look like other Latin letters than their small forms, and small letters
	'І': 'l', 'Ӏ': 'l', 'Ј': 'j', 'Ү': 'y',
	'а': 'a', 'в': 'b', 'е': 'e', 'ё': 'e', 'і': 'l', 'ї': 'l', 'ј': 'j',
	'к': 'k', 'м': 'm', 'н': 'h', 'о': 'o', 'п': 'n', 'р': 'p', 'с': 'c',
	'т': 't', 'у': 'y', 'х': 'x', 'ѕ': 's', 'ԁ': 'd', 'һ': 'h', 'ӏ': 'l',
	'ԛ': 'q', 'ԝ': 'w', 'ь': 'b',
	// Greek capitals that look like other Latin letters than their small forms, and small letters
	'Ζ': 'z', 'Η': 'h', 'Ι': 'l', 'Μ': 'm', 'Ν': 'n', 'Ρ': 'p', 'Τ': 't',
	'Υ': 'y', 'Χ': 'x', 'Β': 'b', 'Κ': 'k',
	'α': 'a', 'β': 'b', 'γ': 'y', 'ε': 'e', 'η': 'n', 'ι': 'l', 'κ': 'k',
	'ν': 'v', 'ο': 'o', 'ρ': 'p', 'τ': 't', 'υ': 'u', 'χ': 'x', 'ϲ': 'c',
	'ω': 'w',
	// Cherokee
	'Ꭰ': 'd', 'Ꭱ': 'r', 'Ꭲ': 't', 'Ꭵ': 'l', 'Ꭹ': 'y', 'Ꭺ': 'a', 'Ꭻ': 'j',
	'Ꭼ': 'e', 'Ꮃ': 'w', 'Ꮇ': 'm', 'Ꮋ': 'h', 'Ꮐ': 'g', 'Ꮒ': 'h', 'Ꮓ': 'z',
	'Ꮟ': 'b', 'Ꮢ': 'r', 'Ꮤ': 'w', 'Ꮥ': 's', 'Ꮩ': 'v', 'Ꮪ': 's', 'Ꮮ': 'l',
	'Ꮯ': 'c', 'Ꮲ': 'p', 'Ꮶ': 'k', 'Ᏼ': 'b',
}
