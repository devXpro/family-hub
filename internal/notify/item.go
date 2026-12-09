package notify

import (
	"net/url"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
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
// breaks a rule of contract.OutboxItem, "" when it is fine.
func refusal(it contract.OutboxItem, kinds []string) string {
	if it.Kind != contract.NotifyAlert && it.Kind != contract.NotifyCall || !slices.Contains(kinds, it.Kind) {
		return contract.RefusedKind
	}
	call := it.Kind == contract.NotifyCall
	ok := text(it.Title, 1, contract.ItemMaxTitle) && text(it.Subtitle, 0, contract.ItemMaxSubtitle) &&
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

// text reports whether s is UTF-8 of min to max characters.
func text(s string, minRunes, maxRunes int) bool {
	n := utf8.RuneCountInString(s)
	return utf8.ValidString(s) && n >= minRunes && n <= maxRunes
}

// httpsURL reports whether s is an https URL with a host, of at most contract.ItemMaxURLBytes bytes.
func httpsURL(s string) bool {
	if len(s) > contract.ItemMaxURLBytes || !utf8.ValidString(s) {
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
