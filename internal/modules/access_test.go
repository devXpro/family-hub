package modules_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/mcp-gatekeeper/people/actorname"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
)

// family is an account with its owner Alice and the members Bob and Carol, and Dana, the owner of another account;
// the modules school and notes run, visible to both accounts.
type family struct {
	s                 *modules.Service
	st                *admintest.Store
	acc, other        core.AccountID
	alice, bob, carol core.Person
	dana              core.Person
}

func newFamily(t *testing.T) family {
	t.Helper()
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	f := family{s: s, st: st, acc: "acc_a", other: "acc_b"}
	for _, a := range []core.AccountID{f.acc, f.other} {
		require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: a, Name: string(a), CreatedAt: time.Now()}))
	}
	person := func(id core.PersonID, a core.AccountID, name string, role core.Role) core.Person {
		p := core.Person{ID: id, AccountID: a, Name: name, Role: role, CreatedAt: time.Now()}
		require.NoError(t, st.People().Create(ctx, p))
		return p
	}
	f.alice = person("per_alice", f.acc, "Alice", core.RoleOwner)
	f.bob = person("per_bob", f.acc, "Bob", core.RoleMember)
	f.carol = person("per_carol", f.acc, "Carol", core.RoleMember)
	f.dana = person("per_dana", f.other, "Dana", core.RoleOwner)
	for _, id := range []string{"school", "notes"} {
		dep.SetInfo(info(id, strings.Repeat("1", 40), "running"))
	}
	require.NoError(t, s.Sync(ctx))
	for _, id := range []core.ModuleID{"school", "notes"} {
		m, err := st.Modules().Get(ctx, id)
		require.NoError(t, err)
		m.Visibility = core.Visibility{All: true}
		require.NoError(t, st.Modules().Put(ctx, m))
	}
	return f
}

// school is the account's row of school.
func (f family) school(t *testing.T) core.AccountModule {
	t.Helper()
	am, err := f.st.Modules().GetAccountModule(t.Context(), f.acc, "school")
	require.NoError(t, err)
	return am
}

func (f family) setRow(t *testing.T, am core.AccountModule) {
	t.Helper()
	require.NoError(t, f.st.Modules().SetAccountModule(t.Context(), am))
}

// TestAllowedBy: the rule on a row already read.
func TestAllowedBy(t *testing.T) {
	f := newFamily(t)
	all := core.AccountModule{AccountID: f.acc, ModuleID: "school", Enabled: true}
	selected := core.AccountModule{AccountID: f.acc, ModuleID: "school", Enabled: true,
		Access: core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID}}}
	nobody := core.AccountModule{AccountID: f.acc, ModuleID: "school",
		Access: core.ModuleAccess{Selected: true}}
	cases := []struct {
		name string
		row  core.AccountModule
		p    core.Person
		want bool
	}{
		{"all: the owner", all, f.alice, true},
		{"all: a member", all, f.carol, true},
		{"no row: a member", core.AccountModule{}, f.carol, true},
		{"selected: the owner, not listed", selected, f.alice, true},
		{"selected: an included member", selected, f.bob, true},
		{"selected: an excluded member", selected, f.carol, false},
		{"selected, nobody listed: the owner", nobody, f.alice, true},
		{"selected, nobody listed: a member", nobody, f.bob, false},
		{"all: the owner of another account", all, f.dana, false},
		{"selected: the owner of another account", selected, f.dana, false},
		{"selected: a person of another account with a listed id", selected,
			core.Person{ID: f.bob.ID, AccountID: f.other, Role: core.RoleMember}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, modules.AllowedBy(tc.row, tc.p))
		})
	}
}

// TestAllowedAndMay: Allowed is the access list apart from the switch; May needs both, and a module that exists and
// is visible to the person's account.
func TestAllowedAndMay(t *testing.T) {
	f := newFamily(t)
	ctx := t.Context()
	check := func(name string, m core.ModuleID, wantAllowed, wantMay map[core.PersonID]bool) {
		t.Helper()
		for _, p := range []core.Person{f.alice, f.bob, f.carol} {
			got, err := f.s.Allowed(ctx, p, m)
			require.NoError(t, err)
			assert.Equal(t, wantAllowed[p.ID], got, "%s: Allowed of %s", name, p.Name)
			got, err = f.s.May(ctx, p, m)
			require.NoError(t, err)
			assert.Equal(t, wantMay[p.ID], got, "%s: May of %s", name, p.Name)
		}
	}
	everyone := map[core.PersonID]bool{f.alice.ID: true, f.bob.ID: true, f.carol.ID: true}
	nobody := map[core.PersonID]bool{}
	notCarol := map[core.PersonID]bool{f.alice.ID: true, f.bob.ID: true}

	check("no row", "school", everyone, nobody)
	f.setRow(t, core.AccountModule{AccountID: f.acc, ModuleID: "school", Enabled: true})
	check("on, the whole family", "school", everyone, everyone)
	f.setRow(t, core.AccountModule{AccountID: f.acc, ModuleID: "school", Enabled: true,
		Access: core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID}}})
	check("on, Bob picked", "school", notCarol, notCarol)
	f.setRow(t, core.AccountModule{AccountID: f.acc, ModuleID: "school",
		Access: core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID}}})
	check("off, Bob picked", "school", notCarol, nobody)
	f.setRow(t, core.AccountModule{AccountID: f.acc, ModuleID: "school", Enabled: true,
		Access: core.ModuleAccess{Selected: true}})
	check("on, nobody picked", "school", map[core.PersonID]bool{f.alice.ID: true},
		map[core.PersonID]bool{f.alice.ID: true})
	check("unknown module", "nope", everyone, nobody)

	// Hidden from the account: May is false for everyone, the owner included.
	f.setRow(t, core.AccountModule{AccountID: f.acc, ModuleID: "notes", Enabled: true})
	m, err := f.st.Modules().Get(ctx, "notes")
	require.NoError(t, err)
	m.Visibility = core.Visibility{Accounts: []core.AccountID{f.other}}
	require.NoError(t, f.st.Modules().Put(ctx, m))
	check("hidden", "notes", everyone, nobody)

	// Dana's account has no row of school: she may not use it, though she is allowed to.
	ok, err := f.s.May(ctx, f.dana, "school")
	require.NoError(t, err)
	assert.False(t, ok)

	// A store that fails is an error, never a yes; the owner needs no read for Allowed.
	f.st.Fail("Modules.GetAccountModule", errors.New("down"))
	_, err = f.s.Allowed(ctx, f.carol, "school")
	require.Error(t, err)
	_, err = f.s.May(ctx, f.alice, "school")
	require.Error(t, err)
	ok, err = f.s.Allowed(ctx, f.alice, "school")
	require.NoError(t, err)
	assert.True(t, ok)
	f.st.Fail("Modules.GetAccountModule", nil)
	f.st.Fail("Modules.Get", errors.New("down"))
	_, err = f.s.May(ctx, f.bob, "school")
	require.Error(t, err)
}

// TestSetAccessValidation: what SetAccess refuses writes nothing; what it takes is normalised.
func TestSetAccessValidation(t *testing.T) {
	f := newFamily(t)
	ctx := t.Context()
	set := func(m core.ModuleID, acc core.ModuleAccess) (core.ModuleAccess, []core.PersonID, error) {
		return f.s.SetAccess(ctx, f.acc, m, acc, f.alice.ID, "203.0.113.9")
	}
	sel := func(ids ...core.PersonID) core.ModuleAccess { return core.ModuleAccess{Selected: true, People: ids} }

	_, _, err := set("nope", sel())
	require.ErrorIs(t, err, core.ErrNotFound)
	m, err := f.st.Modules().Get(ctx, "notes")
	require.NoError(t, err)
	m.Visibility = core.Visibility{Accounts: []core.AccountID{f.other}}
	require.NoError(t, f.st.Modules().Put(ctx, m))
	_, _, err = set("notes", sel(f.bob.ID))
	require.ErrorIs(t, err, core.ErrNotFound, "a hidden module is not found")

	_, _, err = set("school", sel(f.bob.ID, f.dana.ID))
	require.ErrorIs(t, err, modules.ErrInvalid, "a person of another account")
	_, _, err = set("school", sel("per_nobody"))
	require.ErrorIs(t, err, modules.ErrInvalid, "an unknown id")
	many := make([]core.PersonID, modules.MaxAccessPeople+1)
	for i := range many {
		many[i] = f.bob.ID
	}
	_, _, err = set("school", sel(many...))
	require.ErrorIs(t, err, modules.ErrInvalid, "more than 100 ids")
	_, err = f.st.Modules().GetAccountModule(ctx, f.acc, "school")
	require.ErrorIs(t, err, core.ErrNotFound, "a refusal writes no row")
	assert.Empty(t, f.st.AuditEntries(), "a refusal is not audited")

	// The owner dropped, duplicates dropped, sorted; exactly 100 ids pass.
	stored, without, err := set("school", sel(f.carol.ID, f.alice.ID, f.bob.ID, f.carol.ID))
	require.NoError(t, err)
	assert.Equal(t, sel(f.bob.ID, f.carol.ID), stored)
	assert.Empty(t, without)
	assert.Equal(t, stored, f.school(t).Access)
	stored, _, err = set("school", sel(many[:modules.MaxAccessPeople]...))
	require.NoError(t, err)
	assert.Equal(t, sel(f.bob.ID), stored)

	// Nobody picked is the owner alone, kept as an empty list; "all" drops any list it is given.
	stored, without, err = set("school", sel())
	require.NoError(t, err)
	assert.Equal(t, core.ModuleAccess{Selected: true, People: []core.PersonID{}}, stored)
	assert.Equal(t, []core.PersonID{f.bob.ID, f.carol.ID}, sorted(without))
	stored, without, err = set("school", core.ModuleAccess{People: []core.PersonID{f.bob.ID}})
	require.NoError(t, err)
	assert.Equal(t, core.ModuleAccess{}, stored)
	assert.Empty(t, without)
	assert.Equal(t, core.ModuleAccess{}, f.school(t).Access)
}

func sorted(ids []core.PersonID) []core.PersonID {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

// TestSetAccessRevokes: leaving a person out revokes their live grants of this module only (every client, with the
// tokens) and drops their pin of its tab only, in one transaction with the row and the audit entry; the owner's and
// an included person's grants and pins stay, and so does everything of the module's other people and modules.
func TestSetAccessRevokes(t *testing.T) {
	f := newFamily(t)
	ctx := t.Context()
	n := 0
	grant := func(p core.Person, m core.ModuleID, assistant core.Assistant) core.GrantID {
		n++
		cl := core.ClientID(fmt.Sprintf("cli_%d", n))
		require.NoError(t, f.st.OAuth().PutClient(ctx, core.OAuthClient{ID: cl, Kind: core.ClientDCR,
			Assistant: assistant, CreatedAt: time.Now()}))
		g := core.Grant{ID: core.GrantID(fmt.Sprintf("grt_%d", n)), PersonID: p.ID, AccountID: p.AccountID,
			ClientID: cl, ResourceID: m, Scope: "mcp", CreatedAt: time.Now()}
		require.NoError(t, f.st.OAuth().PutGrant(ctx, g))
		require.NoError(t, f.st.OAuth().PutToken(ctx, core.Token{Hash: []byte("tok-" + string(g.ID)), GrantID: g.ID,
			Kind: core.TokenAccess, Family: "f" + string(g.ID), CreatedAt: time.Now(),
			ExpiresAt: time.Now().Add(time.Hour)}))
		return g.ID
	}
	revoked := func(id core.GrantID) bool {
		g, err := f.st.OAuth().GetGrant(ctx, id)
		require.NoError(t, err)
		tok, err := f.st.OAuth().GetToken(ctx, []byte("tok-"+string(id)))
		require.NoError(t, err)
		assert.Equal(t, g.RevokedAt != nil, tok.RevokedAt != nil, "a grant and its token go together")
		return g.RevokedAt != nil
	}
	pin := func(p core.Person, m core.ModuleID) {
		require.NoError(t, f.st.TabPins().Set(ctx, f.acc, p.ID, m, true))
	}
	pins := func(p core.Person) []core.ModuleID {
		got, err := f.st.TabPins().Pinned(ctx, f.acc, p.ID)
		require.NoError(t, err)
		return got
	}

	aliceSchool := grant(f.alice, "school", core.AssistantClaude)
	bobSchool := grant(f.bob, "school", core.AssistantChatGPT)
	carolChatGPT := grant(f.carol, "school", core.AssistantChatGPT)
	carolApp := grant(f.carol, "school", "app:desk")
	carolNotes := grant(f.carol, "notes", core.AssistantChatGPT)
	danaSchool := grant(f.dana, "school", core.AssistantChatGPT)
	for _, p := range []core.Person{f.alice, f.bob, f.carol} {
		pin(p, "school")
	}
	pin(f.carol, "notes")
	f.setRow(t, core.AccountModule{AccountID: f.acc, ModuleID: "school", Enabled: true, Configured: true})

	stored, without, err := f.s.SetAccess(ctx, f.acc, "school",
		core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID}}, f.alice.ID, "203.0.113.9")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID}}, stored)
	assert.Equal(t, []core.PersonID{f.carol.ID}, without)
	assert.True(t, revoked(carolChatGPT))
	assert.True(t, revoked(carolApp), "a native app's grant goes too")
	for _, id := range []core.GrantID{aliceSchool, bobSchool, carolNotes, danaSchool} {
		assert.False(t, revoked(id), "%s stays", id)
	}
	assert.Equal(t, []core.ModuleID{"school"}, pins(f.alice))
	assert.Equal(t, []core.ModuleID{"school"}, pins(f.bob))
	assert.Equal(t, []core.ModuleID{"notes"}, pins(f.carol))
	am := f.school(t)
	assert.True(t, am.Enabled && am.Configured, "the switch and the setup flag stay")

	entries := actions(f.st, modules.ActionAccess)
	require.Len(t, entries, 1)
	e := entries[0]
	assert.Equal(t, f.acc, e.AccountID)
	assert.Equal(t, f.alice.ID, e.Actor)
	assert.Equal(t, "school", e.Target)
	assert.Equal(t, "203.0.113.9", e.IP)
	assert.Equal(t, map[string]string{"mode": "selected", "people": "1", "revoked": "2"}, withoutName(e.Detail))
	assert.Equal(t, "Alice", e.Detail[actorname.Key])

	// A grant made in the same moment (a consent approved during the change) is swept by the next change.
	late := grant(f.carol, "school", core.AssistantClaude)
	_, without, err = f.s.SetAccess(ctx, f.acc, "school",
		core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID}}, f.alice.ID, "ip")
	require.NoError(t, err)
	assert.Equal(t, []core.PersonID{f.carol.ID}, without)
	assert.True(t, revoked(late))
	assert.Equal(t, "1", actions(f.st, modules.ActionAccess)[1].Detail["revoked"])

	// Back to the whole family: nothing is revoked or restored; Carol reconnects herself.
	stored, without, err = f.s.SetAccess(ctx, f.acc, "school", core.ModuleAccess{}, f.alice.ID, "ip")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleAccess{}, stored)
	assert.Empty(t, without)
	assert.True(t, revoked(carolChatGPT), "a revoked grant stays revoked")
	assert.False(t, revoked(bobSchool))
	assert.Equal(t, map[string]string{"mode": "all", "people": "0", "revoked": "0"},
		withoutName(actions(f.st, modules.ActionAccess)[2].Detail))
}

// TestSetAccessWholeFamilyWithoutRow: "the whole family" on a module the account has no row of writes no row (the
// absent row already reads so, and a row would put the module in the account's erase set), only the audit entry; on
// a row it clears the list and keeps the row.
func TestSetAccessWholeFamilyWithoutRow(t *testing.T) {
	f := newFamily(t)
	ctx := t.Context()
	stored, without, err := f.s.SetAccess(ctx, f.acc, "school", core.ModuleAccess{}, f.alice.ID, "ip")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleAccess{}, stored)
	assert.Empty(t, without)
	_, err = f.st.Modules().GetAccountModule(ctx, f.acc, "school")
	require.ErrorIs(t, err, core.ErrNotFound, "no row is written")
	entries := actions(f.st, modules.ActionAccess)
	require.Len(t, entries, 1)
	assert.Equal(t, map[string]string{"mode": "all", "people": "0", "revoked": "0"}, withoutName(entries[0].Detail))
	for _, p := range []core.Person{f.alice, f.bob, f.carol} {
		ok, err := f.s.Allowed(ctx, p, "school")
		require.NoError(t, err)
		assert.True(t, ok, p.Name)
	}

	_, _, err = f.s.SetAccess(ctx, f.acc, "school", core.ModuleAccess{Selected: true}, f.alice.ID, "ip")
	require.NoError(t, err)
	am := f.school(t)
	assert.True(t, am.Access.Selected, "selected writes the row")
	assert.Empty(t, am.Access.People)
	_, _, err = f.s.SetAccess(ctx, f.acc, "school", core.ModuleAccess{}, f.alice.ID, "ip")
	require.NoError(t, err)
	am = f.school(t)
	assert.Equal(t, core.ModuleAccess{}, am.Access, "the row stays, without a list")
	assert.False(t, am.Enabled)
	assert.Len(t, actions(f.st, modules.ActionAccess), 3)
}

// TestSetAccessIsOneTransaction: a failure anywhere leaves the row, the grants and the pins as they were.
func TestSetAccessIsOneTransaction(t *testing.T) {
	f := newFamily(t)
	ctx := t.Context()
	g := core.Grant{ID: "grt_carol", PersonID: f.carol.ID, AccountID: f.acc, ClientID: "cli_a", ResourceID: "school",
		CreatedAt: time.Now()}
	require.NoError(t, f.st.OAuth().PutGrant(ctx, g))
	require.NoError(t, f.st.TabPins().Set(ctx, f.acc, f.carol.ID, "school", true))
	for _, method := range []string{"TabPins.Set", "Audit.Append", "OAuth.ListGrantsByAccount", "People.ListByAccount"} {
		t.Run(method, func(t *testing.T) {
			f.st.Fail(method, errors.New("down"))
			defer f.st.Fail(method, nil)
			_, _, err := f.s.SetAccess(ctx, f.acc, "school", core.ModuleAccess{Selected: true}, f.alice.ID, "ip")
			require.Error(t, err)
			_, err = f.st.Modules().GetAccountModule(ctx, f.acc, "school")
			require.ErrorIs(t, err, core.ErrNotFound)
			got, err := f.st.OAuth().GetGrant(ctx, g.ID)
			require.NoError(t, err)
			assert.Nil(t, got.RevokedAt)
			pinned, err := f.st.TabPins().Pinned(ctx, f.acc, f.carol.ID)
			require.NoError(t, err)
			assert.Equal(t, []core.ModuleID{"school"}, pinned)
		})
	}
}

// TestWritersKeepTheAccess: switching, the setup flag and Touch read, change and write the whole row, so the list
// stays; removing a person pulls them from it.
func TestWritersKeepTheAccess(t *testing.T) {
	f := newFamily(t)
	ctx := t.Context()
	want := core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID, f.carol.ID}}
	_, _, err := f.s.SetAccess(ctx, f.acc, "school", want, f.alice.ID, "ip")
	require.NoError(t, err)
	require.NoError(t, f.s.SetEnabled(ctx, f.acc, "school", true, f.alice.ID, "ip"))
	require.NoError(t, f.s.SetConfigured(ctx, f.acc, "school", true))
	require.NoError(t, f.s.Touch(ctx, f.acc, "school"))
	require.NoError(t, f.s.SetEnabled(ctx, f.acc, "school", false, f.alice.ID, "ip"))
	am := f.school(t)
	assert.Equal(t, want, am.Access)
	assert.True(t, am.Configured)
	assert.False(t, am.Enabled)

	require.NoError(t, f.st.People().Delete(ctx, f.bob.ID))
	assert.Equal(t, core.ModuleAccess{Selected: true, People: []core.PersonID{f.carol.ID}}, f.school(t).Access)
	require.NoError(t, f.st.People().Delete(ctx, f.carol.ID))
	assert.Equal(t, core.ModuleAccess{Selected: true}, f.school(t).Access, "the owner alone is left")
}
