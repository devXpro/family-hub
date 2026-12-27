package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// HubAlert is an alert of the hub's own to people of one account (docs/PUSH.md, "Hub alerts"): it names no module,
// has no switch and reports no result. The tunnels are its first source (a family's tunnel that went down).
type HubAlert struct {
	Account core.AccountID
	People  []core.PersonID // the recipients, people of Account
	// Key names the alert: it is queued once per key and person (the key stays for a week, as the item does), so a
	// caller that sends it again after a restart sends nothing twice.
	Key   string
	Title string // in English, and Body: the texts of a person whose language Texts has not
	Body  string
	// Texts are the alert's texts in other languages, by BCP 47 tag ("ru", "pt-BR"). Each person gets the one of their
	// language when it is queued (personLang), else Title and Body.
	Texts map[string]HubText
	// Group puts the alert in a group whose alerts replace each other on a person's devices (the same
	// apns-collapse-id, collapseID): a tunnel's "restored" replaces its "down". "": the alert stands alone.
	Group string
	Quiet bool          // without a sound
	TTL   time.Duration // how long it is worth delivering; 0 is an hour, at most a day
	// OwnersOnly delivers it only to people who are owners of Account when it goes out, not only when it was queued.
	OwnersOnly bool
}

// HubText is a hub alert's title and body in one language.
type HubText struct {
	Title string
	Body  string
}

// hubKeyPattern is a HubAlert's key, and its Group.
var hubKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:|-]{1,96}$`)

// errHubAlert: a HubAlert breaks the rules of an item.
var errHubAlert = errors.New("notify: a hub alert needs a key and a title and a body within an item's limits")

// validHubText reports whether a title and a body fit an item.
func validHubText(t HubText) bool {
	return text(t.Title, 1, contract.ItemMaxTitle) && text(t.Body, 0, contract.ItemMaxBody)
}

// SendHubAlert queues a as one alert per person, delivered as a module's alert is, to every device of the person that
// takes alerts, in the person's language. A key and person queued before are not queued again. With pushes off it
// does nothing.
func (s *Service) SendHubAlert(ctx context.Context, a HubAlert) error {
	if !s.Config.On() {
		return nil
	}
	if !hubKeyPattern.MatchString(a.Key) || a.Group != "" && !hubKeyPattern.MatchString(a.Group) ||
		!validHubText(HubText{Title: a.Title, Body: a.Body}) {
		return errHubAlert
	}
	for lang, t := range a.Texts {
		if !langPattern.MatchString(lang) || !validHubText(t) {
			return errHubAlert
		}
	}
	ttl := a.TTL
	if ttl <= 0 {
		ttl = time.Hour
	}
	ttl = min(ttl, itemMaxLife)
	now := s.now()
	queued := 0
	for _, p := range a.People {
		id := core.NewID("ntf")
		t := HubText{Title: a.Title, Body: a.Body}
		if lang := matchLang(s.personLang(ctx, p), slices.Collect(maps.Keys(a.Texts))); lang != "" {
			t = a.Texts[lang]
		}
		it := Item{ID: id, ItemID: "hub|" + a.Key + "|" + string(p), Account: a.Account, Person: p,
			Kind: contract.NotifyAlert, Hub: true, Quiet: a.Quiet, OwnersOnly: a.OwnersOnly,
			Title: cleanText(t.Title, false), Body: cleanText(t.Body, true), CreatedAt: now, TakenAt: now,
			ExpiresAt: now.Add(ttl), State: StatePending, NextAt: now, ForgetAt: now.Add(forgetAfter)}
		if a.Group != "" {
			it.Collapse = collapseID(a.Group, p)
		}
		err := s.Store.InsertItem(ctx, it)
		switch {
		case errors.Is(err, core.ErrConflict):
			continue // queued before
		case err != nil:
			return err
		}
		queued++
	}
	if queued > 0 {
		s.log.Info("notify: a hub alert was queued", zap.String("account", string(a.Account)),
			zap.Int("people", queued))
		kick(s.wake)
	}
	return nil
}

// hubChecks are the checks of a round of a hub alert that sends: its person is still an active member of its account,
// and an owner of it for an alert to owners only (else refused person), and at the first round it has not expired. A
// hub alert has no module, switch or access list.
func (s *Service) hubChecks(ctx context.Context, it Item, now time.Time, first bool) (*Result, error) {
	p, err := s.Hub.People().Get(ctx, it.Person)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return nil, err
	}
	if err != nil || p.AccountID != it.Account || !p.Active(now) || it.OwnersOnly && p.Role != core.RoleOwner {
		return refusedWith(contract.RefusedPerson), nil
	}
	if first && !now.Before(it.ExpiresAt) {
		return &Result{State: contract.ResultExpired}, nil
	}
	return nil, nil
}

// personLang is the language of person p for the hub's own alerts: the lang of their device that takes alerts and was
// used last; "" when none says one (or the devices cannot be read: the alert goes out in English).
func (s *Service) personLang(ctx context.Context, p core.PersonID) string {
	devices, err := s.Store.ListDevices(ctx, p)
	if err != nil {
		s.log.Warn("notify: cannot read a person's devices for an alert's language", zap.Error(err))
		return ""
	}
	var lang string
	var last time.Time
	for _, d := range devices {
		if d.alertToken() != "" && d.Lang != "" && (lang == "" || d.LastUsedAt.After(last)) {
			lang, last = d.Lang, d.LastUsedAt
		}
	}
	return lang
}

// matchLang is the tag of have that serves lang: the same tag (any letter case), else lang with its last subtags
// dropped ("zh-Hant-TW" → "zh-Hant"), else the first of have, in order, with the same language ("pt" → "pt-BR");
// "" for none.
func matchLang(lang string, have []string) string {
	if lang == "" {
		return ""
	}
	slices.Sort(have)
	for l := lang; l != ""; {
		for _, h := range have {
			if strings.EqualFold(h, l) {
				return h
			}
		}
		i := strings.LastIndexByte(l, '-')
		if i < 0 {
			break
		}
		l = l[:i]
	}
	base, _, _ := strings.Cut(lang, "-")
	for _, h := range have {
		if hb, _, _ := strings.Cut(h, "-"); strings.EqualFold(hb, base) {
			return h
		}
	}
	return ""
}

// collapseID is the apns-collapse-id of the alerts of group for person p: their alerts replace each other on p's
// devices. It is a hash, so Apple reads nothing of the group, and per person, so it cannot link two people.
func collapseID(group string, p core.PersonID) string {
	sum := sha256.Sum256([]byte("family-hub collapse v1|" + group + "|" + string(p)))
	return hex.EncodeToString(sum[:16])
}
