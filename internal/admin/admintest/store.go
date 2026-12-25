// Package admintest holds the test doubles of the packages (internal/people, internal/modules, internal/admin):
// an in-memory core.Store with the semantics of internal/store, and fakes of core.Deployer, core.ModuleCaller and the
// OAuth grant revoker. Only tests import it.
package admintest

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/devXpro/family-hub/internal/core"
)

// Store is an in-memory core.Store with the semantics of internal/store:
//
//   - Times are kept at millisecond precision in UTC.
//   - Empty permissions of a person or an invite read back as nil (mongostore omits them).
//   - Invites.Peek and Consume: unknown or revoked ErrNotFound, used ErrUsed, expired ErrExpired;
//     Invites.ListByAccount returns unused, unrevoked invites, expired ones included.
//   - ListGrantsByAccount and FindGrant see active grants only; revoking twice is a no-op.
//   - Accounts.Delete cascades to people, passkeys, sessions, invites, grants, tokens, switches, person erases, person
//     setups, tab pins, bundle choices, module alerts and the account's place in module visibility lists; Modules.Delete to the module's
//     alerts; People.Delete to passkeys, sessions, grants, tokens, person setups, tab pins, bundle choice, the person's place in
//     module access lists and the person-bound one-time links (every invite whose PersonID is them: device links,
//     app-connect grants and recovery links for them; and every invite they created that names a person: recovery links
//     for someone else), and queues the person's erase (reason removed). Member and owner invites they created stay.
//     Audit entries stay.
//   - An empty access list reads back as nil (mongostore omits it).
//   - Audit ids are 24 hex characters that grow; a malformed before is an error.
//   - Tx runs fn under the store lock, with a context that marks the transaction, and restores everything when fn
//     fails; a call with a context from outside a running Tx waits for it.
//
// Fail makes a method ("Accounts.Delete", "Tx", …) return an error.
type Store struct {
	mu  *sync.Mutex
	d   *data
	ctl *control
}

type control struct {
	mu   sync.Mutex
	fail map[string]error
}

type data struct {
	accounts map[core.AccountID]core.Account
	people   map[core.PersonID]core.Person
	passkeys map[string]core.Passkey
	sessions map[string]core.Session
	invites  map[string]core.Invite
	clients  map[core.ClientID]core.OAuthClient
	codes    map[string]core.AuthCode
	grants   map[core.GrantID]core.Grant
	tokens   map[string]core.Token
	modules  map[core.ModuleID]core.Module
	switches map[string]core.AccountModule
	erases   map[core.PersonID]core.PersonErase
	alerts   map[string]core.ModuleAlert
	setups   map[string]core.PersonSetup // by account|module|person
	pins     map[string]pin              // by account|person|module
	bundles  map[string]bundleRow        // by account|person
	telegram *core.TelegramSettings
	alertSet *core.AlertSettings
	audit    []core.AuditEntry
	auditSeq int
}

// NewStore returns an empty Store.
func NewStore() *Store {
	return &Store{mu: &sync.Mutex{}, ctl: &control{fail: map[string]error{}}, d: &data{
		accounts: map[core.AccountID]core.Account{}, people: map[core.PersonID]core.Person{},
		passkeys: map[string]core.Passkey{}, sessions: map[string]core.Session{}, invites: map[string]core.Invite{},
		clients: map[core.ClientID]core.OAuthClient{}, codes: map[string]core.AuthCode{},
		grants: map[core.GrantID]core.Grant{}, tokens: map[string]core.Token{}, modules: map[core.ModuleID]core.Module{},
		switches: map[string]core.AccountModule{},
		erases:   map[core.PersonID]core.PersonErase{}, alerts: map[string]core.ModuleAlert{},
		setups: map[string]core.PersonSetup{}, pins: map[string]pin{},
		bundles: map[string]bundleRow{},
	}}
}

var _ core.Store = (*Store)(nil)

// Fail makes method return err from now on; a nil err clears it.
func (s *Store) Fail(method string, err error) {
	s.ctl.mu.Lock()
	defer s.ctl.mu.Unlock()
	if err == nil {
		delete(s.ctl.fail, method)
		return
	}
	s.ctl.fail[method] = err
}

func (s *Store) failure(method string) error {
	s.ctl.mu.Lock()
	defer s.ctl.mu.Unlock()
	return s.ctl.fail[method]
}

// txKey marks a context inside a Tx of the Store whose lock is its value.
type txKey struct{}

// inTx reports whether ctx runs inside a Tx of s, which holds the store lock already.
func (s *Store) inTx(ctx context.Context) bool {
	mu, _ := ctx.Value(txKey{}).(*sync.Mutex)
	return mu == s.mu
}

// lock takes the store lock unless ctx runs inside a Tx of s, which holds it already. A call with a context from
// outside a running Tx waits for it, so code that forgets the transaction's context hangs a test instead of passing.
func (s *Store) lock(ctx context.Context) func() {
	if s.inTx(ctx) {
		return func() {}
	}
	s.mu.Lock()
	return s.mu.Unlock
}

func (d *data) clone() *data {
	return &data{
		accounts: maps.Clone(d.accounts), people: maps.Clone(d.people), passkeys: maps.Clone(d.passkeys),
		sessions: maps.Clone(d.sessions), invites: maps.Clone(d.invites), clients: maps.Clone(d.clients),
		codes: maps.Clone(d.codes), grants: maps.Clone(d.grants), tokens: maps.Clone(d.tokens),
		modules: maps.Clone(d.modules), switches: maps.Clone(d.switches),
		erases: maps.Clone(d.erases), alerts: maps.Clone(d.alerts), setups: maps.Clone(d.setups), pins: maps.Clone(d.pins),
		bundles:  maps.Clone(d.bundles),
		telegram: d.telegram, alertSet: d.alertSet,
		audit: slices.Clone(d.audit), auditSeq: d.auditSeq,
	}
}

func ms(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return time.UnixMilli(t.UnixMilli()).UTC()
}

func msPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := ms(*t)
	return &v
}

// perms is a copy of p, nil when p is empty.
func perms(p []string) []string {
	if len(p) == 0 {
		return nil
	}
	return slices.Clone(p)
}

func notFound(what string) error { return fmt.Errorf("fake %s: %w", what, core.ErrNotFound) }

// Tx implements core.Store: fn runs under the store lock with a context that marks the transaction, and everything
// is restored when fn fails. A Tx inside it joins it.
func (s *Store) Tx(ctx context.Context, fn func(ctx context.Context) error) error {
	if s.inTx(ctx) {
		return fn(ctx)
	}
	if err := s.failure("Tx"); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot := s.d.clone()
	if err := fn(context.WithValue(ctx, txKey{}, s.mu)); err != nil {
		*s.d = *snapshot
		return err
	}
	return nil
}

// Close implements core.Store.
func (s *Store) Close() error { return nil }

// Accounts implements core.Store.
func (s *Store) Accounts() core.AccountStore { return accounts{s} }

// People implements core.Store.
func (s *Store) People() core.PersonStore { return people{s} }

// Passkeys implements core.Store.
func (s *Store) Passkeys() core.PasskeyStore { return passkeys{s} }

// Sessions implements core.Store.
func (s *Store) Sessions() core.SessionStore { return sessions{s} }

// Invites implements core.Store.
func (s *Store) Invites() core.InviteStore { return invites{s} }

// OAuth implements core.Store.
func (s *Store) OAuth() core.OAuthStore { return oauth{s} }

// Modules implements core.Store.
func (s *Store) Modules() core.ModuleStore { return modules{s} }

// PersonErases implements core.Store.
func (s *Store) PersonErases() core.PersonEraseStore { return erases{s} }

// ModuleAlerts implements core.Store.
func (s *Store) ModuleAlerts() core.ModuleAlertStore { return alerts{s} }

// Tunnels implements core.Store. The store keeps no tunnels (internal/tunnels' tests have their own), so a module's
// rows have nothing to leave.
func (s *Store) Tunnels() core.TunnelStore { return tunnelRows{s} }

type tunnelRows struct{ s *Store }

func (r tunnelRows) DeleteModule(context.Context, core.ModuleID) error {
	return r.s.failure("Tunnels.DeleteModule")
}

// Settings implements core.Store.
func (s *Store) Settings() core.SettingsStore { return settings{s} }

// PersonSetups implements core.Store.
func (s *Store) PersonSetups() core.PersonSetupStore { return personSetups{s} }

// TabPins implements core.Store.
func (s *Store) TabPins() core.TabPinStore { return tabPins{s} }

// Bundles implements core.Store.
func (s *Store) Bundles() core.BundleStore { return bundles{s} }

// Audit implements core.Store.
func (s *Store) Audit() core.AuditStore { return audit{s} }

// AuditEntries returns every audit entry, oldest first.
func (s *Store) AuditEntries() []core.AuditEntry {
	defer s.lock(context.Background())()
	return slices.Clone(s.d.audit)
}

// Grants returns every grant, revoked ones included, sorted by id.
func (s *Store) Grants() []core.Grant {
	defer s.lock(context.Background())()
	out := slices.Collect(maps.Values(s.d.grants))
	slices.SortFunc(out, func(x, y core.Grant) int { return cmp.Compare(x.ID, y.ID) })
	return out
}

// --- accounts ---

type accounts struct{ s *Store }

func (r accounts) Create(ctx context.Context, a core.Account) error {
	if err := r.s.failure("Accounts.Create"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	if _, ok := r.s.d.accounts[a.ID]; ok || a.ID == "" {
		return fmt.Errorf("fake account %q: %w", a.ID, core.ErrConflict)
	}
	a.CreatedAt = ms(a.CreatedAt)
	r.s.d.accounts[a.ID] = a
	return nil
}

func (r accounts) Get(ctx context.Context, id core.AccountID) (core.Account, error) {
	if err := r.s.failure("Accounts.Get"); err != nil {
		return core.Account{}, err
	}
	defer r.s.lock(ctx)()
	a, ok := r.s.d.accounts[id]
	if !ok {
		return core.Account{}, notFound("account")
	}
	return a, nil
}

func (r accounts) List(ctx context.Context) ([]core.Account, error) {
	if err := r.s.failure("Accounts.List"); err != nil {
		return nil, err
	}
	defer r.s.lock(ctx)()
	out := slices.Collect(maps.Values(r.s.d.accounts))
	slices.SortFunc(out, func(x, y core.Account) int {
		return cmp.Or(x.CreatedAt.Compare(y.CreatedAt), cmp.Compare(x.ID, y.ID))
	})
	return out, nil
}

func (r accounts) Rename(ctx context.Context, id core.AccountID, name string) error {
	defer r.s.lock(ctx)()
	a, ok := r.s.d.accounts[id]
	if !ok {
		return notFound("account")
	}
	a.Name = name
	r.s.d.accounts[id] = a
	return nil
}

func (r accounts) Delete(ctx context.Context, id core.AccountID) error {
	if err := r.s.failure("Accounts.Delete"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	d := r.s.d
	if _, ok := d.accounts[id]; !ok {
		return notFound("account")
	}
	delete(d.accounts, id)
	for pid, p := range d.people {
		if p.AccountID == id {
			d.deletePerson(pid)
		}
	}
	for gid, g := range d.grants {
		if g.AccountID == id {
			d.deleteGrant(gid)
		}
	}
	maps.DeleteFunc(d.invites, func(_ string, inv core.Invite) bool { return inv.AccountID == id })
	maps.DeleteFunc(d.switches, func(_ string, am core.AccountModule) bool { return am.AccountID == id })
	maps.DeleteFunc(d.erases, func(_ core.PersonID, e core.PersonErase) bool { return e.Account == id })
	maps.DeleteFunc(d.alerts, func(_ string, a core.ModuleAlert) bool { return a.Account == id })
	maps.DeleteFunc(d.setups, func(_ string, ps core.PersonSetup) bool { return ps.Account == id })
	maps.DeleteFunc(d.pins, func(_ string, pn pin) bool { return pn.account == id })
	maps.DeleteFunc(d.bundles, func(_ string, b bundleRow) bool { return b.account == id })
	for mid, m := range d.modules {
		if slices.Contains(m.Visibility.Accounts, id) {
			m.Visibility.Accounts = slices.DeleteFunc(slices.Clone(m.Visibility.Accounts),
				func(a core.AccountID) bool { return a == id })
			d.modules[mid] = m
		}
	}
	return nil
}

func (d *data) deletePerson(id core.PersonID) {
	delete(d.people, id)
	for k, am := range d.switches {
		if slices.Contains(am.Access.People, id) {
			am.Access.People = slices.DeleteFunc(slices.Clone(am.Access.People),
				func(p core.PersonID) bool { return p == id })
			d.switches[k] = copySwitch(am)
		}
	}
	maps.DeleteFunc(d.setups, func(_ string, ps core.PersonSetup) bool { return ps.Person == id })
	maps.DeleteFunc(d.pins, func(_ string, pn pin) bool { return pn.person == id })
	maps.DeleteFunc(d.bundles, func(_ string, b bundleRow) bool { return b.person == id })
	maps.DeleteFunc(d.passkeys, func(_ string, pk core.Passkey) bool { return pk.PersonID == id })
	maps.DeleteFunc(d.sessions, func(_ string, s core.Session) bool { return s.PersonID == id })
	// The person-bound one-time links, as the gatekeeper's stores delete them (v0.10.0-rc.2).
	maps.DeleteFunc(d.invites, func(_ string, inv core.Invite) bool {
		return inv.PersonID == id || inv.CreatedBy == id && inv.PersonID != ""
	})
	for gid, g := range d.grants {
		if g.PersonID == id {
			d.deleteGrant(gid)
		}
	}
}

func (d *data) deleteGrant(id core.GrantID) {
	delete(d.grants, id)
	maps.DeleteFunc(d.tokens, func(_ string, t core.Token) bool { return t.GrantID == id })
	maps.DeleteFunc(d.codes, func(_ string, c core.AuthCode) bool { return c.GrantID == id })
}

// --- people ---

type people struct{ s *Store }

func (r people) Create(ctx context.Context, p core.Person) error {
	if err := r.s.failure("People.Create"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	if _, ok := r.s.d.people[p.ID]; ok || p.ID == "" {
		return fmt.Errorf("fake person %q: %w", p.ID, core.ErrConflict)
	}
	p.CreatedAt, p.DisabledAt = ms(p.CreatedAt), msPtr(p.DisabledAt)
	p.AccessUntil, p.Permissions = msPtr(p.AccessUntil), perms(p.Permissions)
	r.s.d.people[p.ID] = p
	return nil
}

func (r people) Get(ctx context.Context, id core.PersonID) (core.Person, error) {
	if err := r.s.failure("People.Get"); err != nil {
		return core.Person{}, err
	}
	defer r.s.lock(ctx)()
	p, ok := r.s.d.people[id]
	if !ok {
		return core.Person{}, notFound("person")
	}
	return p, nil
}

func (r people) ListByAccount(ctx context.Context, a core.AccountID) ([]core.Person, error) {
	if err := r.s.failure("People.ListByAccount"); err != nil {
		return nil, err
	}
	defer r.s.lock(ctx)()
	var out []core.Person
	for _, p := range r.s.d.people {
		if p.AccountID == a {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(x, y core.Person) int {
		return cmp.Or(x.CreatedAt.Compare(y.CreatedAt), cmp.Compare(x.ID, y.ID))
	})
	return out, nil
}

func (r people) CountSuperadmins(ctx context.Context) (int, error) {
	defer r.s.lock(ctx)()
	n := 0
	for _, p := range r.s.d.people {
		if p.Superadmin {
			n++
		}
	}
	return n, nil
}

func (r people) Rename(ctx context.Context, id core.PersonID, name string) error {
	defer r.s.lock(ctx)()
	p, ok := r.s.d.people[id]
	if !ok {
		return notFound("person")
	}
	p.Name = name
	r.s.d.people[id] = p
	return nil
}

func (r people) Disable(ctx context.Context, id core.PersonID, at time.Time) error {
	defer r.s.lock(ctx)()
	p, ok := r.s.d.people[id]
	if !ok {
		return notFound("person")
	}
	p.DisabledAt = msPtr(&at)
	r.s.d.people[id] = p
	return nil
}

func (r people) SetRecoveryNotice(ctx context.Context, id core.PersonID, n *core.RecoveryNotice) error {
	defer r.s.lock(ctx)()
	p, ok := r.s.d.people[id]
	if !ok {
		return notFound("person")
	}
	if n != nil {
		c := *n
		c.At = ms(c.At)
		n = &c
	}
	p.RecoveryNotice = n
	r.s.d.people[id] = p
	return nil
}

// Lock implements core.PersonStore: the fake's one lock already serializes every transaction, so it only checks that the
// person exists.
func (r people) Lock(ctx context.Context, id core.PersonID) error {
	defer r.s.lock(ctx)()
	if _, ok := r.s.d.people[id]; !ok {
		return notFound("person")
	}
	return nil
}

func (r people) SetAccess(ctx context.Context, id core.PersonID, until *time.Time, permissions []string) error {
	defer r.s.lock(ctx)()
	p, ok := r.s.d.people[id]
	if !ok {
		return notFound("person")
	}
	p.AccessUntil, p.Permissions = msPtr(until), perms(permissions)
	r.s.d.people[id] = p
	return nil
}

func (r people) Delete(ctx context.Context, id core.PersonID) error {
	if err := r.s.failure("People.Delete"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	p, ok := r.s.d.people[id]
	if !ok {
		return notFound("person")
	}
	r.s.d.deletePerson(id)
	r.s.d.erases[id] = core.PersonErase{Person: id, Account: p.AccountID, Reason: core.EraseRemoved,
		CreatedAt: ms(time.Now())}
	return nil
}

// --- passkeys ---

type passkeys struct{ s *Store }

func (r passkeys) Add(ctx context.Context, k core.Passkey) error {
	defer r.s.lock(ctx)()
	if _, ok := r.s.d.passkeys[k.ID]; ok || k.ID == "" {
		return fmt.Errorf("fake passkey %q: %w", k.ID, core.ErrConflict)
	}
	k.CreatedAt, k.LastUsedAt = ms(k.CreatedAt), msPtr(k.LastUsedAt)
	r.s.d.passkeys[k.ID] = k
	return nil
}

func (r passkeys) Get(ctx context.Context, id string) (core.Passkey, error) {
	defer r.s.lock(ctx)()
	k, ok := r.s.d.passkeys[id]
	if !ok {
		return core.Passkey{}, notFound("passkey")
	}
	return k, nil
}

func (r passkeys) GetByCredentialID(ctx context.Context, credentialID []byte) (core.Passkey, error) {
	defer r.s.lock(ctx)()
	for _, k := range r.s.d.passkeys {
		if bytes.Equal(k.CredentialID, credentialID) {
			return k, nil
		}
	}
	return core.Passkey{}, notFound("passkey")
}

func (r passkeys) ListByPerson(ctx context.Context, p core.PersonID) ([]core.Passkey, error) {
	defer r.s.lock(ctx)()
	var out []core.Passkey
	for _, k := range r.s.d.passkeys {
		if k.PersonID == p {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(x, y core.Passkey) int { return cmp.Compare(x.ID, y.ID) })
	return out, nil
}

func (r passkeys) Update(ctx context.Context, id string, data []byte, lastUsed time.Time) error {
	defer r.s.lock(ctx)()
	k, ok := r.s.d.passkeys[id]
	if !ok {
		return notFound("passkey")
	}
	k.Data, k.LastUsedAt = bytes.Clone(data), msPtr(&lastUsed)
	r.s.d.passkeys[id] = k
	return nil
}

func (r passkeys) Rename(ctx context.Context, id, name string) error {
	defer r.s.lock(ctx)()
	k, ok := r.s.d.passkeys[id]
	if !ok {
		return notFound("passkey")
	}
	k.Name = name
	r.s.d.passkeys[id] = k
	return nil
}

func (r passkeys) Delete(ctx context.Context, id string) error {
	defer r.s.lock(ctx)()
	if _, ok := r.s.d.passkeys[id]; !ok {
		return notFound("passkey")
	}
	delete(r.s.d.passkeys, id)
	return nil
}

func (r passkeys) DeleteByPerson(ctx context.Context, p core.PersonID) error {
	defer r.s.lock(ctx)()
	maps.DeleteFunc(r.s.d.passkeys, func(_ string, k core.Passkey) bool { return k.PersonID == p })
	return nil
}

// --- sessions ---

type sessions struct{ s *Store }

func (r sessions) Create(ctx context.Context, s core.Session) error {
	defer r.s.lock(ctx)()
	key := string(s.IDHash)
	if _, ok := r.s.d.sessions[key]; ok || key == "" {
		return fmt.Errorf("fake session: %w", core.ErrConflict)
	}
	s.CreatedAt, s.LastSeenAt, s.ExpiresAt, s.StepUpUntil = ms(s.CreatedAt), ms(s.LastSeenAt), ms(s.ExpiresAt),
		ms(s.StepUpUntil)
	r.s.d.sessions[key] = s
	return nil
}

func (r sessions) Get(ctx context.Context, idHash []byte) (core.Session, error) {
	defer r.s.lock(ctx)()
	s, ok := r.s.d.sessions[string(idHash)]
	if !ok {
		return core.Session{}, notFound("session")
	}
	return s, nil
}

func (r sessions) ListByPerson(ctx context.Context, p core.PersonID) ([]core.Session, error) {
	defer r.s.lock(ctx)()
	var out []core.Session
	for _, s := range r.s.d.sessions {
		if s.PersonID == p {
			out = append(out, s)
		}
	}
	return out, nil
}

func (r sessions) Touch(ctx context.Context, idHash []byte, at time.Time) error {
	defer r.s.lock(ctx)()
	s, ok := r.s.d.sessions[string(idHash)]
	if !ok {
		return notFound("session")
	}
	s.LastSeenAt = ms(at)
	r.s.d.sessions[string(idHash)] = s
	return nil
}

// Lock implements core.SessionStore: like people.Lock, it only checks that the session exists.
func (r sessions) Lock(ctx context.Context, idHash []byte) error {
	defer r.s.lock(ctx)()
	if _, ok := r.s.d.sessions[string(idHash)]; !ok {
		return notFound("session")
	}
	return nil
}

func (r sessions) SetStepUp(ctx context.Context, idHash []byte, until time.Time) error {
	defer r.s.lock(ctx)()
	s, ok := r.s.d.sessions[string(idHash)]
	if !ok {
		return notFound("session")
	}
	s.StepUpUntil = ms(until)
	r.s.d.sessions[string(idHash)] = s
	return nil
}

func (r sessions) Delete(ctx context.Context, idHash []byte) error {
	defer r.s.lock(ctx)()
	delete(r.s.d.sessions, string(idHash))
	return nil
}

func (r sessions) DeleteByPerson(ctx context.Context, p core.PersonID) error {
	defer r.s.lock(ctx)()
	maps.DeleteFunc(r.s.d.sessions, func(_ string, s core.Session) bool { return s.PersonID == p })
	return nil
}

func (r sessions) DeleteExpired(ctx context.Context, now time.Time, idle time.Duration) (int, error) {
	defer r.s.lock(ctx)()
	n := len(r.s.d.sessions)
	maps.DeleteFunc(r.s.d.sessions, func(_ string, s core.Session) bool {
		return !now.Before(s.ExpiresAt) || !now.Before(s.LastSeenAt.Add(idle))
	})
	return n - len(r.s.d.sessions), nil
}

// --- invites ---

type invites struct{ s *Store }

func (r invites) Create(ctx context.Context, inv core.Invite) error {
	if err := r.s.failure("Invites.Create"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	if _, ok := r.s.d.invites[inv.ID]; ok || inv.ID == "" {
		return fmt.Errorf("fake invite %q: %w", inv.ID, core.ErrConflict)
	}
	inv.CreatedAt, inv.ExpiresAt = ms(inv.CreatedAt), ms(inv.ExpiresAt)
	inv.AccessUntil, inv.Permissions = msPtr(inv.AccessUntil), perms(inv.Permissions)
	r.s.d.invites[inv.ID] = inv
	return nil
}

func (r invites) find(tokenHash []byte, now time.Time) (core.Invite, error) {
	for _, inv := range r.s.d.invites {
		if !bytes.Equal(inv.TokenHash, tokenHash) {
			continue
		}
		switch {
		case inv.RevokedAt != nil:
			return core.Invite{}, notFound("invite")
		case inv.UsedAt != nil:
			return core.Invite{}, fmt.Errorf("fake invite: %w", core.ErrUsed)
		case !now.Before(inv.ExpiresAt):
			return core.Invite{}, fmt.Errorf("fake invite: %w", core.ErrExpired)
		}
		return inv, nil
	}
	return core.Invite{}, notFound("invite")
}

func (r invites) Peek(ctx context.Context, tokenHash []byte, now time.Time) (core.Invite, error) {
	defer r.s.lock(ctx)()
	return r.find(tokenHash, now)
}

func (r invites) Consume(ctx context.Context, tokenHash []byte, now time.Time) (core.Invite, error) {
	defer r.s.lock(ctx)()
	inv, err := r.find(tokenHash, now)
	if err != nil {
		return core.Invite{}, err
	}
	inv.UsedAt = msPtr(&now)
	r.s.d.invites[inv.ID] = inv
	return inv, nil
}

func (r invites) ListByAccount(ctx context.Context, a core.AccountID) ([]core.Invite, error) {
	if err := r.s.failure("Invites.ListByAccount"); err != nil {
		return nil, err
	}
	defer r.s.lock(ctx)()
	var out []core.Invite
	for _, inv := range r.s.d.invites {
		if inv.AccountID == a && inv.UsedAt == nil && inv.RevokedAt == nil {
			out = append(out, inv)
		}
	}
	slices.SortFunc(out, func(x, y core.Invite) int {
		return cmp.Or(x.CreatedAt.Compare(y.CreatedAt), cmp.Compare(x.ID, y.ID))
	})
	return out, nil
}

func (r invites) Revoke(ctx context.Context, id string, at time.Time) error {
	defer r.s.lock(ctx)()
	inv, ok := r.s.d.invites[id]
	if !ok {
		return notFound("invite")
	}
	if inv.RevokedAt == nil {
		inv.RevokedAt = msPtr(&at)
		r.s.d.invites[id] = inv
	}
	return nil
}

func (r invites) RevokeKind(ctx context.Context, kind core.InviteKind, at time.Time) error {
	defer r.s.lock(ctx)()
	for id, inv := range r.s.d.invites {
		if inv.Kind == kind && inv.RevokedAt == nil && inv.UsedAt == nil {
			inv.RevokedAt = msPtr(&at)
			r.s.d.invites[id] = inv
		}
	}
	return nil
}

// --- oauth ---

type oauth struct{ s *Store }

func (r oauth) PutClient(ctx context.Context, c core.OAuthClient) error {
	defer r.s.lock(ctx)()
	r.s.d.clients[c.ID] = c
	return nil
}

func (r oauth) GetClient(ctx context.Context, id core.ClientID) (core.OAuthClient, error) {
	defer r.s.lock(ctx)()
	c, ok := r.s.d.clients[id]
	if !ok {
		return core.OAuthClient{}, notFound("client")
	}
	return c, nil
}

func (r oauth) TouchClient(ctx context.Context, id core.ClientID, at time.Time) error {
	defer r.s.lock(ctx)()
	c, ok := r.s.d.clients[id]
	if !ok {
		return notFound("client")
	}
	c.LastUsedAt = msPtr(&at)
	r.s.d.clients[id] = c
	return nil
}

func (r oauth) DeleteIdleClients(_ context.Context, _ time.Time) (int, error) { return 0, nil }

func (r oauth) PutCode(ctx context.Context, c core.AuthCode) error {
	defer r.s.lock(ctx)()
	r.s.d.codes[string(c.CodeHash)] = c
	return nil
}

func (r oauth) ConsumeCode(ctx context.Context, codeHash []byte, now time.Time) (core.AuthCode, error) {
	defer r.s.lock(ctx)()
	c, ok := r.s.d.codes[string(codeHash)]
	if !ok {
		return core.AuthCode{}, notFound("code")
	}
	delete(r.s.d.codes, string(codeHash))
	if !now.Before(c.ExpiresAt) {
		return core.AuthCode{}, fmt.Errorf("fake code: %w", core.ErrExpired)
	}
	return c, nil
}

func (r oauth) PutGrant(ctx context.Context, g core.Grant) error {
	defer r.s.lock(ctx)()
	if g.RevokedAt == nil {
		for _, o := range r.s.d.grants {
			if o.ID != g.ID && o.RevokedAt == nil && o.PersonID == g.PersonID && o.ClientID == g.ClientID &&
				o.ResourceID == g.ResourceID {
				return fmt.Errorf("fake grant: %w", core.ErrConflict)
			}
		}
	}
	g.CreatedAt, g.LastUsedAt, g.RevokedAt = ms(g.CreatedAt), msPtr(g.LastUsedAt), msPtr(g.RevokedAt)
	r.s.d.grants[g.ID] = g
	return nil
}

func (r oauth) GetGrant(ctx context.Context, id core.GrantID) (core.Grant, error) {
	if err := r.s.failure("OAuth.GetGrant"); err != nil {
		return core.Grant{}, err
	}
	defer r.s.lock(ctx)()
	g, ok := r.s.d.grants[id]
	if !ok {
		return core.Grant{}, notFound("grant")
	}
	return g, nil
}

func (r oauth) FindGrant(ctx context.Context, p core.PersonID, c core.ClientID, m core.ModuleID) (core.Grant, error) {
	defer r.s.lock(ctx)()
	for _, g := range r.s.d.grants {
		if g.RevokedAt == nil && g.PersonID == p && g.ClientID == c && g.ResourceID == m {
			return g, nil
		}
	}
	return core.Grant{}, notFound("grant")
}

func (r oauth) ListGrantsByAccount(ctx context.Context, a core.AccountID) ([]core.Grant, error) {
	if err := r.s.failure("OAuth.ListGrantsByAccount"); err != nil {
		return nil, err
	}
	defer r.s.lock(ctx)()
	var out []core.Grant
	for _, g := range r.s.d.grants {
		if g.AccountID == a && g.RevokedAt == nil {
			out = append(out, g)
		}
	}
	slices.SortFunc(out, func(x, y core.Grant) int {
		return cmp.Or(x.CreatedAt.Compare(y.CreatedAt), cmp.Compare(x.ID, y.ID))
	})
	return out, nil
}

func (r oauth) TouchGrant(ctx context.Context, id core.GrantID, at time.Time) error {
	defer r.s.lock(ctx)()
	g, ok := r.s.d.grants[id]
	if !ok {
		return notFound("grant")
	}
	g.LastUsedAt = msPtr(&at)
	r.s.d.grants[id] = g
	return nil
}

func (r oauth) revoke(id core.GrantID, at time.Time) {
	g := r.s.d.grants[id]
	if g.RevokedAt != nil {
		return
	}
	g.RevokedAt = msPtr(&at)
	r.s.d.grants[id] = g
	for h, t := range r.s.d.tokens {
		if t.GrantID == id && t.RevokedAt == nil {
			t.RevokedAt = msPtr(&at)
			r.s.d.tokens[h] = t
		}
	}
}

func (r oauth) RevokeGrant(ctx context.Context, id core.GrantID, at time.Time) error {
	defer r.s.lock(ctx)()
	if _, ok := r.s.d.grants[id]; !ok {
		return notFound("grant")
	}
	r.revoke(id, at)
	return nil
}

func (r oauth) RevokeGrantsByResource(ctx context.Context, m core.ModuleID, at time.Time) error {
	if err := r.s.failure("OAuth.RevokeGrantsByModule"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	for id, g := range r.s.d.grants {
		if g.ResourceID == m {
			r.revoke(id, at)
		}
	}
	return nil
}

func (r oauth) PutToken(ctx context.Context, t core.Token) error {
	defer r.s.lock(ctx)()
	r.s.d.tokens[string(t.Hash)] = t
	return nil
}

func (r oauth) GetToken(ctx context.Context, hash []byte) (core.Token, error) {
	defer r.s.lock(ctx)()
	t, ok := r.s.d.tokens[string(hash)]
	if !ok {
		return core.Token{}, notFound("token")
	}
	return t, nil
}

func (r oauth) UseRefresh(ctx context.Context, hash []byte, at time.Time) (core.Token, error) {
	defer r.s.lock(ctx)()
	t, ok := r.s.d.tokens[string(hash)]
	switch {
	case !ok || t.Kind != core.TokenRefresh || t.RevokedAt != nil:
		return core.Token{}, notFound("token")
	case t.UsedAt != nil:
		return core.Token{}, fmt.Errorf("fake token: %w", core.ErrUsed)
	case !at.Before(t.ExpiresAt):
		return core.Token{}, fmt.Errorf("fake token: %w", core.ErrExpired)
	}
	t.UsedAt = msPtr(&at)
	r.s.d.tokens[string(hash)] = t
	return t, nil
}

func (r oauth) RevokeToken(ctx context.Context, hash []byte, at time.Time) error {
	defer r.s.lock(ctx)()
	t, ok := r.s.d.tokens[string(hash)]
	if !ok {
		return notFound("token")
	}
	if t.RevokedAt == nil {
		t.RevokedAt = msPtr(&at)
		r.s.d.tokens[string(hash)] = t
	}
	return nil
}

func (r oauth) RevokeFamily(ctx context.Context, family string, at time.Time) error {
	defer r.s.lock(ctx)()
	for h, t := range r.s.d.tokens {
		if t.Family == family && t.RevokedAt == nil {
			t.RevokedAt = msPtr(&at)
			r.s.d.tokens[h] = t
		}
	}
	return nil
}

func (r oauth) DeleteExpiredTokens(ctx context.Context, now time.Time) (int, error) {
	defer r.s.lock(ctx)()
	n := len(r.s.d.tokens)
	maps.DeleteFunc(r.s.d.tokens, func(_ string, t core.Token) bool { return !now.Before(t.ExpiresAt) })
	return n - len(r.s.d.tokens), nil
}

// --- modules ---

type modules struct{ s *Store }

func switchKey(a core.AccountID, m core.ModuleID) string { return string(a) + "|" + string(m) }

func copyModule(m core.Module) core.Module {
	m.Manifest = bytes.Clone(m.Manifest)
	m.Visibility.Accounts = slices.Clone(m.Visibility.Accounts)
	return m
}

func (r modules) Put(ctx context.Context, m core.Module) error {
	if err := r.s.failure("Modules.Put"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	m = copyModule(m)
	m.DeployedAt, m.UpdatedAt = ms(m.DeployedAt), ms(m.UpdatedAt)
	r.s.d.modules[m.ID] = m
	return nil
}

func (r modules) Get(ctx context.Context, id core.ModuleID) (core.Module, error) {
	if err := r.s.failure("Modules.Get"); err != nil {
		return core.Module{}, err
	}
	defer r.s.lock(ctx)()
	m, ok := r.s.d.modules[id]
	if !ok {
		return core.Module{}, notFound("module")
	}
	return copyModule(m), nil
}

func (r modules) List(ctx context.Context) ([]core.Module, error) {
	if err := r.s.failure("Modules.List"); err != nil {
		return nil, err
	}
	defer r.s.lock(ctx)()
	var out []core.Module
	for _, m := range r.s.d.modules {
		out = append(out, copyModule(m))
	}
	slices.SortFunc(out, func(x, y core.Module) int { return cmp.Compare(x.ID, y.ID) })
	return out, nil
}

func (r modules) Delete(ctx context.Context, id core.ModuleID) error {
	defer r.s.lock(ctx)()
	if _, ok := r.s.d.modules[id]; !ok {
		return notFound("module")
	}
	delete(r.s.d.modules, id)
	maps.DeleteFunc(r.s.d.alerts, func(_ string, a core.ModuleAlert) bool { return a.Module == id })
	return nil
}

func (r modules) SetAccountModule(ctx context.Context, am core.AccountModule) error {
	if err := r.s.failure("Modules.SetAccountModule"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	am = copySwitch(am)
	am.UpdatedAt = ms(am.UpdatedAt)
	r.s.d.switches[switchKey(am.AccountID, am.ModuleID)] = am
	return nil
}

// copySwitch is am with its own access list, nil when empty.
func copySwitch(am core.AccountModule) core.AccountModule {
	if len(am.Access.People) == 0 {
		am.Access.People = nil
	} else {
		am.Access.People = slices.Clone(am.Access.People)
	}
	return am
}

func (r modules) GetAccountModule(ctx context.Context, a core.AccountID, m core.ModuleID) (core.AccountModule, error) {
	if err := r.s.failure("Modules.GetAccountModule"); err != nil {
		return core.AccountModule{}, err
	}
	defer r.s.lock(ctx)()
	am, ok := r.s.d.switches[switchKey(a, m)]
	if !ok {
		return core.AccountModule{}, notFound("account module")
	}
	return copySwitch(am), nil
}

func (r modules) DeleteAccountModule(ctx context.Context, a core.AccountID, m core.ModuleID) error {
	if err := r.s.failure("Modules.DeleteAccountModule"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	delete(r.s.d.switches, switchKey(a, m))
	return nil
}

func (r modules) ListAccountModules(ctx context.Context, a core.AccountID) ([]core.AccountModule, error) {
	if err := r.s.failure("Modules.ListAccountModules"); err != nil {
		return nil, err
	}
	defer r.s.lock(ctx)()
	var out []core.AccountModule
	for _, am := range r.s.d.switches {
		if am.AccountID == a {
			out = append(out, copySwitch(am))
		}
	}
	slices.SortFunc(out, func(x, y core.AccountModule) int { return cmp.Compare(x.ModuleID, y.ModuleID) })
	return out, nil
}

// --- person erases ---

type erases struct{ s *Store }

func (r erases) Put(ctx context.Context, e core.PersonErase) error {
	if err := r.s.failure("PersonErases.Put"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	e.Done, e.NextAt, e.CreatedAt, e.Finished = slices.Clone(e.Done), ms(e.NextAt), ms(e.CreatedAt), msPtr(e.Finished)
	r.s.d.erases[e.Person] = e
	return nil
}

func (r erases) Get(ctx context.Context, p core.PersonID) (core.PersonErase, error) {
	defer r.s.lock(ctx)()
	e, ok := r.s.d.erases[p]
	if !ok {
		return core.PersonErase{}, notFound("person erase")
	}
	e.Done = slices.Clone(e.Done)
	return e, nil
}

func (r erases) ListDue(ctx context.Context, now time.Time, limit int) ([]core.PersonErase, error) {
	if err := r.s.failure("PersonErases.ListDue"); err != nil {
		return nil, err
	}
	defer r.s.lock(ctx)()
	var out []core.PersonErase
	for _, e := range r.s.d.erases {
		if e.Finished == nil && !e.NextAt.After(now) {
			e.Done = slices.Clone(e.Done)
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(x, y core.PersonErase) int {
		return cmp.Or(x.NextAt.Compare(y.NextAt), cmp.Compare(x.Person, y.Person))
	})
	return out[:min(len(out), limit)], nil
}

func (r erases) Delete(ctx context.Context, p core.PersonID) error {
	defer r.s.lock(ctx)()
	delete(r.s.d.erases, p)
	return nil
}

// --- person setups ---

type personSetups struct{ s *Store }

func setupKey(a core.AccountID, m core.ModuleID, p core.PersonID) string {
	return switchKey(a, m) + "|" + string(p)
}

func (r personSetups) Put(ctx context.Context, ps core.PersonSetup) error {
	if err := r.s.failure("PersonSetups.Put"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	ps.UpdatedAt = ms(ps.UpdatedAt)
	r.s.d.setups[setupKey(ps.Account, ps.Module, ps.Person)] = ps
	return nil
}

func (r personSetups) Has(ctx context.Context, a core.AccountID, m core.ModuleID, p core.PersonID) (bool, error) {
	if err := r.s.failure("PersonSetups.Has"); err != nil {
		return false, err
	}
	defer r.s.lock(ctx)()
	_, ok := r.s.d.setups[setupKey(a, m, p)]
	return ok, nil
}

func (r personSetups) ListByPerson(ctx context.Context, a core.AccountID, p core.PersonID) ([]core.ModuleID, error) {
	if err := r.s.failure("PersonSetups.ListByPerson"); err != nil {
		return nil, err
	}
	defer r.s.lock(ctx)()
	out := []core.ModuleID{}
	for _, ps := range r.s.d.setups {
		if ps.Account == a && ps.Person == p {
			out = append(out, ps.Module)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (r personSetups) Delete(ctx context.Context, a core.AccountID, m core.ModuleID, p core.PersonID) error {
	if err := r.s.failure("PersonSetups.Delete"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	delete(r.s.d.setups, setupKey(a, m, p))
	return nil
}

func (r personSetups) DeleteModule(ctx context.Context, m core.ModuleID) error {
	defer r.s.lock(ctx)()
	maps.DeleteFunc(r.s.d.setups, func(_ string, ps core.PersonSetup) bool { return ps.Module == m })
	return nil
}

// PersonSetupRecords returns every person setup record, sorted by account, module and person, for checks.
func (s *Store) PersonSetupRecords() []core.PersonSetup {
	defer s.lock(context.Background())()
	out := slices.Collect(maps.Values(s.d.setups))
	slices.SortFunc(out, func(x, y core.PersonSetup) int {
		return cmp.Or(cmp.Compare(x.Account, y.Account), cmp.Compare(x.Module, y.Module), cmp.Compare(x.Person, y.Person))
	})
	return out
}

// --- module alerts and settings ---

type alerts struct{ s *Store }

func (r alerts) Put(ctx context.Context, a core.ModuleAlert) error {
	if err := r.s.failure("ModuleAlerts.Put"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	a.DownSince, a.RecoveredAt = ms(a.DownSince), msPtr(a.RecoveredAt)
	r.s.d.alerts[switchKey(a.Account, a.Module)] = a
	return nil
}

func (r alerts) List(ctx context.Context) ([]core.ModuleAlert, error) {
	if err := r.s.failure("ModuleAlerts.List"); err != nil {
		return nil, err
	}
	defer r.s.lock(ctx)()
	out := slices.Collect(maps.Values(r.s.d.alerts))
	slices.SortFunc(out, func(x, y core.ModuleAlert) int {
		return cmp.Or(cmp.Compare(x.Module, y.Module), cmp.Compare(x.Account, y.Account))
	})
	return out, nil
}

func (r alerts) Delete(ctx context.Context, m core.ModuleID, a core.AccountID) error {
	defer r.s.lock(ctx)()
	delete(r.s.d.alerts, switchKey(a, m))
	return nil
}

// Alerts returns every module alert, for checks.
func (s *Store) Alerts() []core.ModuleAlert {
	out, _ := alerts{s}.List(context.Background())
	return out
}

type settings struct{ s *Store }

func (r settings) Telegram(ctx context.Context) (core.TelegramSettings, error) {
	defer r.s.lock(ctx)()
	if r.s.d.telegram == nil {
		return core.TelegramSettings{}, notFound("telegram settings")
	}
	return *r.s.d.telegram, nil
}

func (r settings) PutTelegram(ctx context.Context, t core.TelegramSettings) error {
	if err := r.s.failure("Settings.PutTelegram"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	t.UpdatedAt = ms(t.UpdatedAt)
	r.s.d.telegram = &t
	return nil
}

func (r settings) Alerts(ctx context.Context) (core.AlertSettings, error) {
	defer r.s.lock(ctx)()
	if r.s.d.alertSet == nil {
		return core.AlertSettings{}, notFound("alert settings")
	}
	a := *r.s.d.alertSet
	a.Watched = slices.Clone(a.Watched)
	return a, nil
}

func (r settings) PutAlerts(ctx context.Context, a core.AlertSettings) error {
	if err := r.s.failure("Settings.PutAlerts"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	a.Watched = slices.Clone(a.Watched)
	a.UpdatedAt = ms(a.UpdatedAt)
	r.s.d.alertSet = &a
	return nil
}

// --- audit ---

type audit struct{ s *Store }

func (r audit) Append(ctx context.Context, e core.AuditEntry) error {
	if err := r.s.failure("Audit.Append"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	r.s.d.auditSeq++
	e.ID = fmt.Sprintf("%024x", r.s.d.auditSeq)
	e.At = ms(e.At)
	e.Detail = maps.Clone(e.Detail)
	r.s.d.audit = append(r.s.d.audit, e)
	return nil
}

func (r audit) list(ctx context.Context, match func(core.AuditEntry) bool, before string, limit int) ([]core.AuditEntry, error) {
	if before != "" && !isHex24(before) {
		return nil, fmt.Errorf("fake audit: cursor %q is not an audit id", before)
	}
	defer r.s.lock(ctx)()
	var out []core.AuditEntry
	for i := len(r.s.d.audit) - 1; i >= 0; i-- {
		e := r.s.d.audit[i]
		if !match(e) || (before != "" && e.ID >= before) {
			continue
		}
		out = append(out, e)
		if limit > 0 && len(out) == limit {
			break
		}
	}
	return out, nil
}

func isHex24(s string) bool {
	if len(s) != 24 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (r audit) ListByAccount(ctx context.Context, a core.AccountID, before string, limit int) ([]core.AuditEntry, error) {
	return r.list(ctx, func(e core.AuditEntry) bool { return e.AccountID == a }, before, limit)
}

func (r audit) ListSystem(ctx context.Context, before string, limit int) ([]core.AuditEntry, error) {
	return r.list(ctx, func(e core.AuditEntry) bool { return e.AccountID == "" }, before, limit)
}

// --- tab pins ---

type pin struct {
	account core.AccountID
	person  core.PersonID
	module  core.ModuleID
}

type tabPins struct{ s *Store }

func pinKey(a core.AccountID, p core.PersonID, m core.ModuleID) string {
	return string(a) + "|" + string(p) + "|" + string(m)
}

func (r tabPins) Pinned(ctx context.Context, a core.AccountID, p core.PersonID) ([]core.ModuleID, error) {
	if err := r.s.failure("TabPins.Pinned"); err != nil {
		return nil, err
	}
	defer r.s.lock(ctx)()
	out := []core.ModuleID{}
	for _, pn := range r.s.d.pins {
		if pn.account == a && pn.person == p {
			out = append(out, pn.module)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (r tabPins) Set(ctx context.Context, a core.AccountID, p core.PersonID, m core.ModuleID, pinned bool) error {
	if err := r.s.failure("TabPins.Set"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	if pinned {
		r.s.d.pins[pinKey(a, p, m)] = pin{account: a, person: p, module: m}
	} else {
		delete(r.s.d.pins, pinKey(a, p, m))
	}
	return nil
}

func (r tabPins) DeleteModule(ctx context.Context, m core.ModuleID) error {
	defer r.s.lock(ctx)()
	maps.DeleteFunc(r.s.d.pins, func(_ string, pn pin) bool { return pn.module == m })
	return nil
}

// --- bundle choices ---

type bundleRow struct {
	account core.AccountID
	person  core.PersonID
	choice  core.BundleChoice
}

type bundles struct{ s *Store }

func bundleKey(a core.AccountID, p core.PersonID) string { return string(a) + "|" + string(p) }

// sortedIDs returns ids sorted and without duplicates, as a new slice that is never nil.
func sortedIDs(ids []core.ModuleID) []core.ModuleID {
	out := slices.Compact(slices.Sorted(slices.Values(ids)))
	if out == nil {
		out = []core.ModuleID{}
	}
	return out
}

func (r bundles) Get(ctx context.Context, a core.AccountID, p core.PersonID) (core.BundleChoice, bool, error) {
	if err := r.s.failure("Bundles.Get"); err != nil {
		return core.BundleChoice{}, false, err
	}
	defer r.s.lock(ctx)()
	b, ok := r.s.d.bundles[bundleKey(a, p)]
	if !ok {
		return core.BundleChoice{}, false, nil
	}
	return core.BundleChoice{Modules: slices.Clone(b.choice.Modules), Seen: slices.Clone(b.choice.Seen),
		UpdatedAt: b.choice.UpdatedAt}, true, nil
}

func (r bundles) Put(ctx context.Context, a core.AccountID, p core.PersonID, c core.BundleChoice) error {
	if err := r.s.failure("Bundles.Put"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	r.s.d.bundles[bundleKey(a, p)] = bundleRow{account: a, person: p, choice: core.BundleChoice{
		Modules: sortedIDs(c.Modules), Seen: sortedIDs(c.Seen), UpdatedAt: ms(c.UpdatedAt)}}
	return nil
}

func (r bundles) DeleteModule(ctx context.Context, m core.ModuleID) error {
	if err := r.s.failure("Bundles.DeleteModule"); err != nil {
		return err
	}
	defer r.s.lock(ctx)()
	without := func(ids []core.ModuleID) []core.ModuleID {
		return slices.DeleteFunc(slices.Clone(ids), func(id core.ModuleID) bool { return id == m })
	}
	for k, b := range r.s.d.bundles {
		b.choice.Modules, b.choice.Seen = without(b.choice.Modules), without(b.choice.Seen)
		r.s.d.bundles[k] = b
	}
	return nil
}
