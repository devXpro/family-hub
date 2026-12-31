package core

import (
	"context"
	"time"

	"github.com/devXpro/mcp-gatekeeper/store"
)

// Store is the hub's persistence; internal/store implements it on MongoDB (a single-node replica set, so Tx can use
// transactions). Everything but the modules and the person erases is the gatekeeper's store (store.Store of MCP
// Gatekeeper): a transaction travels in the context, so Tx(ctx, func(ctx) error) runs fn in one transaction and every
// call made with the context fn gets, on any sub-store, joins it.
type Store interface {
	store.Store
	Modules() ModuleStore
	PersonErases() PersonEraseStore
	ModuleAlerts() ModuleAlertStore
	Settings() SettingsStore
	PersonSetups() PersonSetupStore
	TabPins() TabPinStore
	Tunnels() TunnelStore
	Bundles() BundleStore
}

// The gatekeeper's sub-stores (store.Store of MCP Gatekeeper documents each). Deleting an account also deletes the
// hub's rows of it (internal/store's cascade): the module switches, the account's place in module visibility lists
// and the account's person erases. People().Delete also queues a PersonErase of the person removed (reason
// removed) and pulls the person from every module's access list (ModuleAccess.People), in the same transaction. Deleting an account also deletes its module alerts; deleting a module (ModuleStore)
// deletes that module's alerts.
type (
	// AccountStore keeps accounts.
	AccountStore = store.AccountStore
	// PersonStore keeps people.
	PersonStore = store.PersonStore
	// PasskeyStore keeps passkeys.
	PasskeyStore = store.PasskeyStore
	// SessionStore keeps browser sessions by the sha256 of the cookie.
	SessionStore = store.SessionStore
	// InviteStore keeps one-time links by the sha256 of the token.
	InviteStore = store.InviteStore
	// OAuthStore keeps clients, codes, grants and tokens.
	OAuthStore = store.OAuthStore
	// AuditStore appends and lists audit entries, newest first.
	AuditStore = store.AuditStore
)

// ModuleStore keeps the hub's copy of the deployed modules and the per-account switches.
type ModuleStore interface {
	Put(ctx context.Context, m Module) error
	Get(ctx context.Context, id ModuleID) (Module, error)
	List(ctx context.Context) ([]Module, error)
	Delete(ctx context.Context, id ModuleID) error
	SetAccountModule(ctx context.Context, am AccountModule) error
	GetAccountModule(ctx context.Context, a AccountID, m ModuleID) (AccountModule, error)
	ListAccountModules(ctx context.Context, a AccountID) ([]AccountModule, error)
	// DeleteAccountModule removes the switch of (account, module); a missing one is not an error.
	DeleteAccountModule(ctx context.Context, a AccountID, m ModuleID) error
}

// PersonSetup records that a person's own setup of a person-scoped module (contract.SetupScopePerson) is
// connected: the last setup state the hub relayed for them said configured or carried codes (a login in progress that
// another device may finish). Ids and a time only. It lets a person sign out of such a module while it is switched off
// or hidden for their account.
type PersonSetup struct {
	Account   AccountID
	Module    ModuleID
	Person    PersonID
	UpdatedAt time.Time
}

// PersonSetupStore keeps the PersonSetup records, one per (account, module, person). Deleting an account deletes
// its records, deleting a person (People().Delete) theirs; the caller deletes a module's records when its data is
// wiped (DeleteModule) and a person's record of a module once that module erased them (Delete).
type PersonSetupStore interface {
	// Put inserts or replaces the record of (ps.Account, ps.Module, ps.Person).
	Put(ctx context.Context, ps PersonSetup) error
	// Has reports whether the record of (account, module, person) exists.
	Has(ctx context.Context, a AccountID, m ModuleID, p PersonID) (bool, error)
	// ListByPerson returns the modules where person p of account a has a record, sorted.
	ListByPerson(ctx context.Context, a AccountID, p PersonID) ([]ModuleID, error)
	// Delete removes the record of (account, module, person); a missing one is not an error.
	Delete(ctx context.Context, a AccountID, m ModuleID, p PersonID) error
	// DeleteModule removes every record of module m.
	DeleteModule(ctx context.Context, m ModuleID) error
}

// TabPinStore keeps which module tabs each person has pinned to their tab bar (docs/DESIGN.md, "Tab pins"). A pin
// never set is off; only pinned tabs are stored. Deleting an account deletes its pins, deleting a person
// (People().Delete) theirs; the caller deletes a module's pins when the module is removed (DeleteModule).
type TabPinStore interface {
	// Pinned returns the modules person p of account a has pinned, sorted.
	Pinned(ctx context.Context, a AccountID, p PersonID) ([]ModuleID, error)
	// Set pins or unpins module m for person p of account a; unpinning a tab that is not pinned is not an error.
	Set(ctx context.Context, a AccountID, p PersonID, m ModuleID, pinned bool) error
	// DeleteModule removes every pin of module m.
	DeleteModule(ctx context.Context, m ModuleID) error
}

// BundleChoice is what person p ticked for their bundle: Modules, and Seen, the modules the card showed when p last
// saved (a module shown now but not in Seen is new to p). Both are sorted by id and hold no duplicates.
type BundleChoice struct {
	Modules   []ModuleID
	Seen      []ModuleID
	UpdatedAt time.Time
}

// BundleStore keeps each person's bundle choice, one per (account, person) (docs/DESIGN.md, "Bundle choices"). A
// person who never chose has none. Deleting an account deletes its choices, deleting a person (People().Delete)
// theirs; the caller deletes a module from the choices when the module is removed (DeleteModule).
type BundleStore interface {
	// Get returns the choice of person p of account a; false: p never chose.
	Get(ctx context.Context, a AccountID, p PersonID) (BundleChoice, bool, error)
	// Put inserts or replaces the choice of p. It stores the ids sorted and without duplicates, and UpdatedAt in UTC.
	Put(ctx context.Context, a AccountID, p PersonID, c BundleChoice) error
	// DeleteModule pulls module m from Modules and Seen of every choice.
	DeleteModule(ctx context.Context, m ModuleID) error
}

// Reasons of a PersonErase.
const (
	EraseRemoved  = "removed"  // the person was removed from the account (their row is gone)
	EraseInactive = "inactive" // the person is disabled or past their access term (core.Person.Active is false)
)

// PersonErase is a person whose data every module of their account that declares person_delete must erase
// (DELETE /hub/v1/person/{person}, docs/CONTRACT.md). internal/people works the queue: it calls the
// modules not in Done, and on a failure tries again at NextAt.
type PersonErase struct {
	Person    PersonID
	Account   AccountID
	Reason    string     // EraseRemoved or EraseInactive
	Done      []ModuleID // the modules that erased the person
	Attempts  int        // the failed rounds so far
	NextAt    time.Time  // the next round, at the earliest; zero is now
	LastError string     // the last failure, for the operator: module and status, never personal data
	CreatedAt time.Time
	Finished  *time.Time // every module erased the person; kept only for a person who stays (EraseInactive)
}

// PersonEraseStore keeps the person erases by person.
type PersonEraseStore interface {
	// Put inserts or replaces the erase of e.Person.
	Put(ctx context.Context, e PersonErase) error
	Get(ctx context.Context, p PersonID) (PersonErase, error)
	// ListDue returns at most limit unfinished erases whose NextAt is not after now, the oldest NextAt first.
	ListDue(ctx context.Context, now time.Time, limit int) ([]PersonErase, error)
	// Delete removes the erase of p; a missing one is not an error.
	Delete(ctx context.Context, p PersonID) error
}

// ModuleAlert is a watched module that is unhealthy for one account, or (Account empty) does not answer at all: the
// admin alerts of internal/alerts. It holds ids and times only, never a module's status detail or a family's name.
type ModuleAlert struct {
	Module       ModuleID
	Account      AccountID // empty: the module as a whole does not answer
	DownSince    time.Time
	NotifiedDown bool       // the DOWN message reached Telegram
	RecoveredAt  *time.Time // healthy again; the row stays only until the UP message reaches Telegram
}

// ModuleAlertStore keeps the alerts by (module, account).
type ModuleAlertStore interface {
	// Put inserts or replaces the alert of (a.Module, a.Account).
	Put(ctx context.Context, a ModuleAlert) error
	// List returns every alert, by module, then account.
	List(ctx context.Context) ([]ModuleAlert, error)
	// Delete removes the alert of (m, a); a missing one is not an error.
	Delete(ctx context.Context, m ModuleID, a AccountID) error
}

// TelegramSettings is where the admin alerts go: a bot token and a chat id. The token is a secret: it is never
// logged, audited or answered.
type TelegramSettings struct {
	BotToken  string
	ChatID    string
	UpdatedAt time.Time
}

// AlertSettings are the admin alerts' own settings: the modules the watcher checks, which the superadmin picks.
type AlertSettings struct {
	Watched   []ModuleID
	UpdatedAt time.Time
}

// SettingsStore keeps the hub's own settings (one document each).
type SettingsStore interface {
	// Telegram returns the Telegram settings, or ErrNotFound when none were saved.
	Telegram(ctx context.Context) (TelegramSettings, error)
	// PutTelegram inserts or replaces the Telegram settings.
	PutTelegram(ctx context.Context, t TelegramSettings) error
	// Alerts returns the alert settings, or ErrNotFound when none were saved.
	Alerts(ctx context.Context) (AlertSettings, error)
	// PutAlerts inserts or replaces the alert settings.
	PutAlerts(ctx context.Context, a AlertSettings) error
}

// TunnelStore is what the rest of the hub needs of the tunnels' store (internal/tunnels keeps the rest of it).
// Deleting an account deletes its tunnel; the caller deletes a module's rows when the module's data is wiped
// (DeleteModule).
type TunnelStore interface {
	// DeleteModule removes module m's row from every tunnel.
	DeleteModule(ctx context.Context, m ModuleID) error
}
