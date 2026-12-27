package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

// fakeTokens is core.TokenValidator over a map of tokens.
type fakeTokens struct {
	mu      sync.Mutex
	tokens  map[string]core.AccessInfo
	err     error // returned for every token when set
	lenient bool  // hand out a token whatever module it is for (to test the gateway's own check)
}

func (f *fakeTokens) ValidateAccess(_ context.Context, token string, m core.ModuleID) (core.AccessInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return core.AccessInfo{}, f.err
	}
	info, ok := f.tokens[token]
	if !ok || (!f.lenient && info.ResourceID != m) {
		return core.AccessInfo{}, core.ErrInvalidToken
	}
	return info, nil
}

func (f *fakeTokens) set(fn func(*fakeTokens)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

// fakeRegistry is core.ModuleRegistry over maps.
type fakeRegistry struct {
	mu        sync.Mutex
	modules   map[core.ModuleID]core.Module
	manifests map[core.ModuleID]contract.Manifest
	on        map[core.AccountID]map[core.ModuleID]bool
	access    map[core.ModuleID]core.ModuleAccess // of account acc_a (selectPeople); none is the whole family
	asked     []core.PersonID                     // the people Allowed was asked about
	getErr    error
	enableErr error
	allowErr  error
}

func newFakeRegistry() *fakeRegistry {
	return &fakeRegistry{
		modules:   map[core.ModuleID]core.Module{},
		manifests: map[core.ModuleID]contract.Manifest{},
		on:        map[core.AccountID]map[core.ModuleID]bool{},
	}
}

func (f *fakeRegistry) put(m core.Module, man contract.Manifest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(m.Manifest) == 0 { // the record keeps its manifest, as the registry's List returns it
		m.Manifest, _ = json.Marshal(man)
	}
	f.modules[m.ID] = m
	f.manifests[m.ID] = man
}

func (f *fakeRegistry) enable(a core.AccountID, ms ...core.ModuleID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.on[a] == nil {
		f.on[a] = map[core.ModuleID]bool{}
	}
	for _, m := range ms {
		f.on[a][m] = true
	}
}

// disable switches module m off for account a.
func (f *fakeRegistry) disable(a core.AccountID, m core.ModuleID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.on[a], m)
}

func (f *fakeRegistry) fail(get, enable error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.getErr, f.enableErr = get, enable
}

func (f *fakeRegistry) Get(_ context.Context, id core.ModuleID) (core.Module, contract.Manifest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return core.Module{}, contract.Manifest{}, f.getErr
	}
	m, ok := f.modules[id]
	if !ok {
		return core.Module{}, contract.Manifest{}, core.ErrNotFound
	}
	return m, f.manifests[id], nil
}

func (f *fakeRegistry) List(context.Context) ([]core.Module, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]core.Module, 0, len(f.modules))
	for _, m := range f.modules {
		out = append(out, m)
	}
	return out, nil
}

func (f *fakeRegistry) Enabled(_ context.Context, a core.AccountID, m core.ModuleID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.enableErr != nil {
		return false, f.enableErr
	}
	return f.on[a][m], nil
}

// failAllowed makes Allowed fail with err (nil heals it).
func (f *fakeRegistry) failAllowed(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allowErr = err
}

// selectPeople opens module m of account acc_a (Alice's family) only to its owner and people (with none: the owner
// alone).
func (f *fakeRegistry) selectPeople(m core.ModuleID, people ...core.PersonID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.access == nil {
		f.access = map[core.ModuleID]core.ModuleAccess{}
	}
	f.access[m] = core.ModuleAccess{Selected: true, People: slices.Clone(people)}
}

// Allowed applies the hub's rule (modules.AllowedBy) to the row of p's account: acc_a's access list set with
// selectPeople; without one, the whole family.
func (f *fakeRegistry) Allowed(_ context.Context, p core.Person, m core.ModuleID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, p.ID)
	if f.allowErr != nil {
		return false, f.allowErr
	}
	acc, ok := f.access[m]
	if p.AccountID != "acc_a" || !ok {
		return true, nil
	}
	return modules.AllowedBy(core.AccountModule{AccountID: p.AccountID, ModuleID: m, Access: acc}, p), nil
}

// May is Enabled for p's account and Allowed for p.
func (f *fakeRegistry) May(ctx context.Context, p core.Person, m core.ModuleID) (bool, error) {
	on, err := f.Enabled(ctx, p.AccountID, m)
	if err != nil || !on {
		return false, err
	}
	return f.Allowed(ctx, p, m)
}

// askedAbout returns the people Allowed was asked about so far.
func (f *fakeRegistry) askedAbout() []core.PersonID {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

// fakePeople is the People of the gateway over a map.
type fakePeople struct {
	mu     sync.Mutex
	people map[core.PersonID]core.Person
	err    error
}

func (f *fakePeople) Get(_ context.Context, id core.PersonID) (core.Person, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return core.Person{}, f.err
	}
	p, ok := f.people[id]
	if !ok {
		return core.Person{}, core.ErrNotFound
	}
	return p, nil
}

// set changes the people under the lock.
func (f *fakePeople) set(fn func(map[core.PersonID]core.Person)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.people)
}

func (f *fakePeople) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// fakeGrants is the Grants of the gateway over maps: tokens by the hex of their sha256, grants by id.
type fakeGrants struct {
	mu     sync.Mutex
	tokens map[string]core.Token
	grants map[core.GrantID]core.Grant
	err    error
	looked int // GetToken calls
	// clients are the clients of the grants recorded with connect.
	clients map[core.ClientID]core.OAuthClient
}

func newFakeGrants() *fakeGrants {
	return &fakeGrants{tokens: map[string]core.Token{}, grants: map[core.GrantID]core.Grant{}}
}

// connect records grant g and, unless a is empty, its client as a client of assistant a.
func (f *fakeGrants) connect(g core.Grant, a core.Assistant) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.grants[g.ID] = g
	if a == "" {
		return
	}
	if f.clients == nil {
		f.clients = map[core.ClientID]core.OAuthClient{}
	}
	f.clients[g.ClientID] = core.OAuthClient{ID: g.ClientID, Kind: core.ClientDCR, Assistant: a}
}

// add records the access token tok of grant g, live for an hour.
func (f *fakeGrants) add(tok string, g core.GrantID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sum := sha256.Sum256([]byte(tok))
	now := time.Now()
	f.tokens[hex.EncodeToString(sum[:])] = core.Token{Hash: sum[:], GrantID: g, Kind: core.TokenAccess,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if _, ok := f.grants[g]; !ok {
		f.grants[g] = core.Grant{ID: g, CreatedAt: now}
	}
}

// token changes the record of access token tok; fn may delete it by returning false.
func (f *fakeGrants) token(tok string, fn func(*core.Token) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sum := sha256.Sum256([]byte(tok))
	k := hex.EncodeToString(sum[:])
	t := f.tokens[k]
	if fn(&t) {
		f.tokens[k] = t
	} else {
		delete(f.tokens, k)
	}
}

// grant changes the record of grant g; fn may delete it by returning false.
func (f *fakeGrants) grant(id core.GrantID, fn func(*core.Grant) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g := f.grants[id]
	if fn(&g) {
		f.grants[id] = g
	} else {
		delete(f.grants, id)
	}
}

func (f *fakeGrants) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// lookups is how many times a token was looked up.
func (f *fakeGrants) lookups() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.looked
}

func (f *fakeGrants) GetToken(_ context.Context, hash []byte) (core.Token, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.looked++
	if f.err != nil {
		return core.Token{}, f.err
	}
	t, ok := f.tokens[hex.EncodeToString(hash)]
	if !ok {
		return core.Token{}, core.ErrNotFound
	}
	return t, nil
}

func (f *fakeGrants) GetGrant(_ context.Context, id core.GrantID) (core.Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return core.Grant{}, f.err
	}
	g, ok := f.grants[id]
	if !ok {
		return core.Grant{}, core.ErrNotFound
	}
	return g, nil
}

// ListGrantsByAccount returns the live grants of account a, by id.
func (f *fakeGrants) ListGrantsByAccount(_ context.Context, a core.AccountID) ([]core.Grant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	var out []core.Grant
	for _, g := range f.grants {
		if g.AccountID == a && g.RevokedAt == nil {
			out = append(out, g)
		}
	}
	slices.SortFunc(out, func(x, y core.Grant) int { return strings.Compare(string(x.ID), string(y.ID)) })
	return out, nil
}

func (f *fakeGrants) GetClient(_ context.Context, id core.ClientID) (core.OAuthClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return core.OAuthClient{}, f.err
	}
	c, ok := f.clients[id]
	if !ok {
		return core.OAuthClient{}, core.ErrNotFound
	}
	return c, nil
}

// accounts returns the accounts of the grants.
func (f *fakeGrants) accounts() ([]core.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	var out []core.Account
	for _, g := range f.grants {
		if g.AccountID != "" && !slices.ContainsFunc(out, func(a core.Account) bool { return a.ID == g.AccountID }) {
			out = append(out, core.Account{ID: g.AccountID})
		}
	}
	return out, nil
}

// fakeStore is the core.Store of the Fx test: only People, the OAuth records and the accounts of their grants are
// there.
type fakeStore struct {
	core.Store
	people *fakePeople
	grants *fakeGrants
}

func (s fakeStore) People() core.PersonStore { return personStore{s.people} }
func (s fakeStore) OAuth() core.OAuthStore   { return oauthStore{grants: s.grants} }

func (s fakeStore) Accounts() core.AccountStore { return accountStore{grants: s.grants} }

// oauthStore is a core.OAuthStore that only answers GetToken, GetGrant, ListGrantsByAccount and GetClient.
type oauthStore struct {
	core.OAuthStore
	grants *fakeGrants
}

func (o oauthStore) ListGrantsByAccount(ctx context.Context, a core.AccountID) ([]core.Grant, error) {
	return o.grants.ListGrantsByAccount(ctx, a)
}

func (o oauthStore) GetClient(ctx context.Context, id core.ClientID) (core.OAuthClient, error) {
	return o.grants.GetClient(ctx, id)
}

// accountStore is a core.AccountStore that only answers List: the accounts of the grants.
type accountStore struct {
	core.AccountStore
	grants *fakeGrants
}

func (a accountStore) List(context.Context) ([]core.Account, error) { return a.grants.accounts() }

func (o oauthStore) GetToken(ctx context.Context, hash []byte) (core.Token, error) {
	return o.grants.GetToken(ctx, hash)
}

func (o oauthStore) GetGrant(ctx context.Context, id core.GrantID) (core.Grant, error) {
	return o.grants.GetGrant(ctx, id)
}

// personStore is a core.PersonStore that only answers Get.
type personStore struct {
	*fakePeople
}

func (personStore) Create(context.Context, core.Person) error { panic("not used") }
func (personStore) ListByAccount(context.Context, core.AccountID) ([]core.Person, error) {
	panic("not used")
}
func (personStore) CountSuperadmins(context.Context) (int, error)           { panic("not used") }
func (personStore) Rename(context.Context, core.PersonID, string) error     { panic("not used") }
func (personStore) Disable(context.Context, core.PersonID, time.Time) error { panic("not used") }
func (personStore) SetAccess(context.Context, core.PersonID, *time.Time, []string) error {
	panic("not used")
}
func (personStore) Delete(context.Context, core.PersonID) error { panic("not used") }
func (personStore) SetRecoveryNotice(context.Context, core.PersonID, *core.RecoveryNotice) error {
	panic("not used")
}
func (personStore) Lock(context.Context, core.PersonID) error { panic("not used") }

// The 401 codes of the gatekeeper's access check (mcpguard), which the assistants act on by the WWW-Authenticate
// header.
const (
	codeUnauthorized = "unauthorized"
	codeInvalidToken = "invalid_token"
)

// The limits and the 429 code of the gatekeeper's access check (mcpguard), which the MCP door and the app API share.
const (
	inFlightPerModule  = 16 // calls of one account inside one module at once
	failuresPerAddress = 30 // unknown credentials one address may present a minute
)
