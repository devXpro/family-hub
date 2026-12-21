package notify

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// The forms of an outbox item's id and of the ids the hub gives accounts and people (core.NewID).
var (
	itemIDPattern  = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
	accountPattern = regexp.MustCompile(`^` + core.PrefixAccount + `_[a-z2-7]{16}$`)
	personPattern  = regexp.MustCompile(`^` + core.PrefixPerson + `_[a-z2-7]{16}$`)
)

// reportable says whether the hub can report a result for it: the id is the contract's and acc and person are ids
// the hub gives. An item that is not is dropped (and acknowledged) with a warning: no identity can name its result.
func reportable(it contract.OutboxItem) bool {
	return itemIDPattern.MatchString(it.ID) && accountPattern.MatchString(it.Account) &&
		personPattern.MatchString(it.Person)
}

// refusal is the reason an outbox item is refused before anything else is looked at (docs/CONTRACT.md,
// "Notifications"): contract.RefusedKind when the manifest does not declare its kind, contract.RefusedInvalid when it
// breaks a rule of contract.OutboxItem, "" when it is fine. A confirmation is checked by confirm.CheckItem, as written:
// its texts are refused, never cleaned, since the phone signs a hash of them.
func refusal(it contract.OutboxItem, kinds []string) string {
	known := it.Kind == contract.NotifyAlert || it.Kind == contract.NotifyCall || it.Kind == contract.NotifyConfirm
	if !known || !slices.Contains(kinds, it.Kind) {
		return contract.RefusedKind
	}
	if it.Kind == contract.NotifyConfirm {
		if confirm.CheckItem(it) != nil {
			return contract.RefusedInvalid
		}
		return ""
	}
	call := it.Kind == contract.NotifyCall
	ok := liveRef(it) && text(it.Title, 1, contract.ItemMaxTitle) && text(it.Subtitle, 0, contract.ItemMaxSubtitle) &&
		text(it.Body, 0, contract.ItemMaxBody) && text(it.Speech, 0, contract.ItemMaxSpeech) &&
		(it.Speech == "" || call) && (it.URL == "" || !call && httpsURL(it.URL)) && (!it.Urgent || !call) &&
		(it.RingFor == 0 || call && it.RingFor >= contract.ItemRingMin && it.RingFor <= contract.ItemRingMax)
	if _, err := time.Parse(time.RFC3339, it.CreatedAt); err != nil {
		ok = false
	}
	if it.ExpiresAt != "" {
		if _, err := time.Parse(time.RFC3339, it.ExpiresAt); err != nil {
			ok = false
		}
	}
	if !ok {
		return contract.RefusedInvalid
	}
	return ""
}

// liveRef reports whether the live field of it, if any, keeps the contract (OutboxItem.Live): an alert's, without a
// url, naming a session id of the contract's form. Whether the session exists, and is the person's, is the viewer's
// check when it opens.
func liveRef(it contract.OutboxItem) bool {
	if it.Live == nil {
		return true
	}
	return it.Kind == contract.NotifyAlert && it.URL == "" && contract.LiveSessionPattern.MatchString(it.Live.Session)
}

// text reports whether s is UTF-8 of min to max characters.
func text(s string, minRunes, maxRunes int) bool {
	n := utf8.RuneCountInString(s)
	return utf8.ValidString(s) && n >= minRunes && n <= maxRunes
}

// cleanItem is the outbox item with its texts cleaned (cleanText): title and subtitle lose every line break, body and
// speech keep "\n". The url is not changed: a URL with such characters is refused (httpsURL).
func cleanItem(it contract.OutboxItem) contract.OutboxItem {
	it.Title, it.Subtitle = cleanText(it.Title, false), cleanText(it.Subtitle, false)
	it.Body, it.Speech = cleanText(it.Body, true), cleanText(it.Speech, true)
	return it
}

// cleanText drops what must not reach a banner or a voice (SR1-11): the control characters (Unicode Cc; a tab becomes a
// space, "\n" stays where lines are allowed), the format characters (Cf: bidi controls, invisible operators, the BOM,
// tag characters, the soft hyphen…) but the zero-width joiner and non-joiner, which join emoji and Persian or Indic
// text, and the line and paragraph separators U+2028 and U+2029 (a line break where lines are allowed). Text that is
// not valid UTF-8 is left for the length check to refuse.
func cleanText(s string, lines bool) string {
	if !utf8.ValidString(s) {
		return s
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\u2028' || r == '\u2029':
			if lines {
				return '\n'
			}
			return ' '
		case r == '\t':
			return ' '
		case r == '\u200c' || r == '\u200d':
			return r
		case unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
}

// urlRune reports whether r may stand in an item's url: no control or format character, no line separator (they would
// hide the real address), and no '"' or '\\', which RFC 3986 does not allow and JSON would write in two bytes.
func urlRune(r rune) bool {
	return r != '"' && r != '\\' && r != '\u2028' && r != '\u2029' && !unicode.Is(unicode.Cc, r) &&
		!unicode.Is(unicode.Cf, r)
}

// httpsURL reports whether s is an https URL with a host, of at most contract.ItemMaxURLBytes bytes, made of urlRune
// characters only (so its JSON is its own bytes, and the push's size budget holds).
func httpsURL(s string) bool {
	if len(s) > contract.ItemMaxURLBytes || !utf8.ValidString(s) || strings.IndexFunc(s, func(r rune) bool {
		return !urlRune(r)
	}) >= 0 {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// lifeOf is when an item stops being worth delivering: its expires_at, else a day (an alert) or
// contract.ItemCallLateMax seconds (a call) after created_at. A time that does not parse is the zero time.
func lifeOf(it contract.OutboxItem) time.Time {
	if it.ExpiresAt != "" {
		t, _ := time.Parse(time.RFC3339, it.ExpiresAt)
		return t.UTC()
	}
	created, err := time.Parse(time.RFC3339, it.CreatedAt)
	if err != nil {
		return time.Time{}
	}
	if it.Kind == contract.NotifyCall {
		return created.Add(contract.ItemCallLateMax * time.Second).UTC()
	}
	return created.Add(contract.ItemAlertLifeMax * time.Second).UTC()
}

// ringFor is how long a call rings.
func ringFor(n int) time.Duration {
	if n == 0 {
		n = contract.ItemRingDefault
	}
	return time.Duration(n) * time.Second
}
