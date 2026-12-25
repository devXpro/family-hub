package tunnels

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/devXpro/family-hub/internal/core"
)

// HubKey is the key of the hub's own tunnel, the superadmin's.
const HubKey = "hub"

// AccountKey is the key of family a's tunnel.
func AccountKey(a core.AccountID) string { return "acc:" + string(a) }

// WireID is the id the deployer knows the tunnel of key by: "hub", or "f-" and 16 hex digits of a hash of the key, so
// no account id lands on the host. It is stable: the same family always gets the same id.
func WireID(key string) string {
	if key == HubKey {
		return HubKey
	}
	sum := sha256.Sum256([]byte("family-hub tunnel id v1|" + key))
	return "f-" + hex.EncodeToString(sum[:8])
}

// ModuleRow is a tunnel's setting for one module: whether the module goes through it, the override of the tunnel's
// general kill switch (nil: the default) and the module's own home-network switch.
type ModuleRow struct {
	ID         core.ModuleID
	On         bool
	KillSwitch *bool // nil: the module's default, else the tunnel's switch
	// LAN lets the module's route reach the home network behind the tunnel. There is no general switch and no
	// default: only a module whose own LAN is true reaches it, one module at a time.
	LAN bool
}

// empty reports whether the row says nothing the defaults do not.
func (r ModuleRow) empty() bool { return !r.On && r.KillSwitch == nil && !r.LAN }

// Kinds of an Event.
const (
	EventProfile     = "profile"      // a profile was uploaded (or replaced)
	EventDownBlocked = "down_blocked" // the tunnel went down and the kill switch holds traffic back
	EventDownDirect  = "down_direct"  // the tunnel went down and its traffic takes the server's own line
	EventRestored    = "restored"     // the traffic goes through the tunnel again
)

// MaxEvents is how many events a tunnel keeps.
const MaxEvents = 20

// Event is one thing that happened to a tunnel: a kind and a time, nothing more.
type Event struct {
	Kind string
	At   time.Time
}

// Incident is a tunnel that is down while traffic should go through it: a route of it is blocked (kill switch) or goes
// direct. It is one alert, however long it lasts, and a quiet one more once it has been over for a while
// (Options.RestoreAfter): a tunnel that goes down again meanwhile goes on with the same incident.
type Incident struct {
	Since    time.Time
	Blocked  bool // a route is blocked; else they all go direct
	Notified bool // the alert went out
	// Muted holds back both alerts of the incident: the tunnel had sent its MaxAlertsPerDay of the day already.
	Muted bool
	// RecoveredAt is when the routes were seen back in the tunnel, since then without a break; the incident stays until
	// its "restored" went out (or, unannounced, until RestoreAfter passed).
	RecoveredAt *time.Time
}

// MaxAlertsPerDay is how many alerts, "restored" included, a tunnel sends on one calendar day of Europe/Warsaw; the
// last of them says that the rest of the day is muted.
const MaxAlertsPerDay = 6

// AlertCount is how many alerts a tunnel sent on Day (YYYY-MM-DD, Europe/Warsaw).
type AlertCount struct {
	Day  string
	Sent int
}

// Record is a tunnel as the hub keeps it (internal/store, collection tunnels).
type Record struct {
	Key     string
	Account core.AccountID // the family; "" for the hub's own tunnel
	// Profile is the opened profile; nil without one, and when it does not open (Unreadable).
	Profile *Profile
	Facts   *Facts // nil without a profile
	// Unreadable: a sealed profile is stored but does not open with this hub's settings key; it must be uploaded again.
	Unreadable bool
	ProfileAt  time.Time // when the profile was uploaded
	KillSwitch bool      // the general switch; the home network has none, only each module's own (ModuleRow.LAN)
	Modules    map[core.ModuleID]ModuleRow
	Events     []Event // the oldest first, at most MaxEvents
	Incident   *Incident
	Alerts     AlertCount // the alerts of the day the last one went out on
	// Check is the last exit check through the tunnel, as it was answered; nil before any, and once a profile is
	// uploaded or replaced.
	Check     *Check
	UpdatedAt time.Time
	UpdatedBy core.PersonID
}

// Check is an exit check through a tunnel as the hub answered it (its error already the scope's words) and when it
// ran.
type Check struct {
	OK      bool
	ExitIP  string
	Country string
	Colo    string
	Error   string
	At      time.Time
}

// hasProfile reports whether the record holds a profile, readable or not.
func (r Record) hasProfile() bool { return r.Profile != nil || r.Unreadable }

// Change is who changed a tunnel and when.
type Change struct {
	By core.PersonID
	At time.Time
}

// Store keeps the tunnels, one record per key, and the generation of the desired state. Writes are targeted, so a
// profile, the switches, a row and the incident never overwrite each other. Deleting an account deletes its tunnel
// (internal/store's cascade); a module whose data is wiped leaves every tunnel (core.TunnelStore's DeleteModule, which
// internal/modules calls).
type Store interface {
	core.TunnelStore
	// Tunnel returns the tunnel of key, or core.ErrNotFound.
	Tunnel(ctx context.Context, key string) (Record, error)
	// Tunnels returns every tunnel, by key.
	Tunnels(ctx context.Context) ([]Record, error)
	// SetProfile stores p sealed, with its facts f, clears the incident and the last check and adds an EventProfile;
	// it makes the tunnel of key (of account a) when there is none. It keeps no p that fails Profile.Check.
	SetProfile(ctx context.Context, key string, a core.AccountID, p Profile, f Facts, ch Change) error
	// SetSwitches sets the general switches (the kill switch), making the tunnel when there is none.
	SetSwitches(ctx context.Context, key string, a core.AccountID, killSwitch bool, ch Change) error
	// SetModule puts row, or removes it when it says nothing (ModuleRow.empty), making the tunnel when there is none.
	SetModule(ctx context.Context, key string, a core.AccountID, row ModuleRow, ch Change) error
	// SetIncident sets the incident of an existing tunnel (nil clears it), and its alert count and ev when they are set;
	// a tunnel that is gone is core.ErrNotFound and is not made again.
	SetIncident(ctx context.Context, key string, inc *Incident, alerts *AlertCount, ev *Event) error
	// SetCheck keeps c as the last exit check of an existing tunnel; a tunnel that is gone is core.ErrNotFound and is
	// not made again.
	SetCheck(ctx context.Context, key string, c Check) error
	// DeleteTunnel removes the tunnel of key; a missing one is not an error.
	DeleteTunnel(ctx context.Context, key string) error
	// NextGeneration returns a generation above every one it returned before and above after.
	NextGeneration(ctx context.Context, after int64) (int64, error)
}
