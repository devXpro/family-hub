package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/tunnels"
)

// colTunnels keeps the WireGuard tunnels (internal/tunnels): one document per tunnel, _id "hub" (the superadmin's) or
// "acc:<account id>" (a family's, with account_id, so deleting the account deletes it).
const colTunnels = "tunnels"

// tunnelProfileAAD binds a sealed profile to its tunnel: one copied into another tunnel's document does not open.
const tunnelProfileAAD = "family-hub tunnels profile v1|"

// settingsTunnelGeneration is the _id of the generation counter of the desired state in hub_settings.
const settingsTunnelGeneration = "tunnel_generation"

// Tunnels returns the part of the tunnels' store the rest of the hub needs (core.TunnelStore).
func (s *Store) Tunnels() core.TunnelStore { return tunnelStore{s} }

// TunnelStore returns the whole tunnels' store (tunnels.Store), for internal/tunnels.
func (s *Store) TunnelStore() tunnels.Store { return tunnelStore{s} }

type tunnelStore struct{ s *Store }

var _ tunnels.Store = tunnelStore{}

// tunnelDoc is a tunnel. The profile is kept only sealed with the settings key (profile_sealed); facts are its public
// part. Events and the incident hold kinds and times only.
type tunnelDoc struct {
	ID         string                  `bson:"_id"`
	Account    string                  `bson:"account_id,omitempty"`
	Sealed     string                  `bson:"profile_sealed,omitempty"`
	Facts      *tunnelFactsDoc         `bson:"facts,omitempty"`
	ProfileAt  *time.Time              `bson:"profile_at,omitempty"`
	KillSwitch bool                    `bson:"kill_switch"`
	LAN        bool                    `bson:"lan"`
	Modules    map[string]tunnelRowDoc `bson:"modules,omitempty"`
	Events     []tunnelEventDoc        `bson:"events,omitempty"`
	Incident   *tunnelIncidentDoc      `bson:"incident,omitempty"`
	AlertDay   string                  `bson:"alert_day,omitempty"`   // the day (Europe/Warsaw) of the last alert
	AlertsSent int                     `bson:"alerts_sent,omitempty"` // the alerts of that day
	Check      *tunnelCheckDoc         `bson:"check,omitempty"`       // the last exit check, as answered
	CreatedAt  time.Time               `bson:"created_at"`
	UpdatedAt  time.Time               `bson:"updated_at"`
	UpdatedBy  string                  `bson:"updated_by,omitempty"`
}

type tunnelFactsDoc struct {
	Address         string             `bson:"address"`
	EndpointHost    string             `bson:"endpoint_host"`
	EndpointPort    int                `bson:"endpoint_port"`
	PeerFingerprint string             `bson:"peer_fingerprint"`
	PresharedKey    bool               `bson:"preshared_key"`
	Keepalive       int                `bson:"keepalive"`
	MTU             int                `bson:"mtu"`
	Warnings        []tunnelProblemDoc `bson:"warnings,omitempty"`
}

type tunnelProblemDoc struct {
	Code    string `bson:"code"`
	Line    int    `bson:"line"`
	Message string `bson:"message"`
}

type tunnelRowDoc struct {
	On         bool  `bson:"on"`
	KillSwitch *bool `bson:"kill_switch,omitempty"`
	LAN        *bool `bson:"lan,omitempty"`
}

type tunnelEventDoc struct {
	Kind string    `bson:"kind"`
	At   time.Time `bson:"at"`
}

type tunnelIncidentDoc struct {
	Since       time.Time  `bson:"since"`
	Blocked     bool       `bson:"blocked"`
	Notified    bool       `bson:"notified"`
	Muted       bool       `bson:"muted,omitempty"`
	RecoveredAt *time.Time `bson:"recovered_at,omitempty"`
}

type tunnelCheckDoc struct {
	OK      bool      `bson:"ok"`
	ExitIP  string    `bson:"exit_ip,omitempty"`
	Country string    `bson:"country,omitempty"`
	Colo    string    `bson:"colo,omitempty"`
	Error   string    `bson:"error,omitempty"`
	At      time.Time `bson:"at"`
}

// sealedProfile is the JSON a profile is sealed as.
type sealedProfile struct {
	PrivateKey   string `json:"private_key"`
	Address      string `json:"address"`
	MTU          int    `json:"mtu,omitempty"`
	PeerKey      string `json:"peer_key"`
	PresharedKey string `json:"preshared_key,omitempty"`
	EndpointHost string `json:"endpoint_host"`
	EndpointPort int    `json:"endpoint_port"`
	Keepalive    int    `json:"keepalive,omitempty"`
}

// sealProfile seals p for the tunnel of key.
func (t tunnelStore) sealProfile(key string, p tunnels.Profile) (string, error) {
	if t.s.key == nil {
		return "", errors.New("store: no settings key to seal a tunnel profile")
	}
	b, err := json.Marshal(sealedProfile{PrivateKey: p.PrivateKey, Address: p.Address.String(), MTU: p.MTU, //nolint:gosec // G117: sealed at once, never kept or sent in clear
		PeerKey: p.PeerKey, PresharedKey: p.PresharedKey, EndpointHost: p.EndpointHost, EndpointPort: p.EndpointPort,
		Keepalive: p.Keepalive})
	if err != nil {
		return "", fmt.Errorf("store: seal a tunnel profile: %w", err)
	}
	return t.s.key.sealFor(tunnelProfileAAD+key, string(b))
}

// openProfile opens the sealed profile of the tunnel of key; false when it does not open (another settings key, or a
// value of another tunnel).
func (t tunnelStore) openProfile(key, sealed string) (tunnels.Profile, bool) {
	if t.s.key == nil {
		return tunnels.Profile{}, false
	}
	plain, err := t.s.key.openFor(tunnelProfileAAD+key, sealed)
	if err != nil {
		return tunnels.Profile{}, false
	}
	var sp sealedProfile
	if json.Unmarshal([]byte(plain), &sp) != nil {
		return tunnels.Profile{}, false
	}
	addr, err := netip.ParsePrefix(sp.Address)
	if err != nil {
		return tunnels.Profile{}, false
	}
	return tunnels.Profile{PrivateKey: sp.PrivateKey, Address: addr, MTU: sp.MTU, PeerKey: sp.PeerKey,
		PresharedKey: sp.PresharedKey, EndpointHost: sp.EndpointHost, EndpointPort: sp.EndpointPort,
		Keepalive: sp.Keepalive}, true
}

func (t tunnelStore) record(d tunnelDoc) tunnels.Record {
	r := tunnels.Record{Key: d.ID, Account: core.AccountID(d.Account), KillSwitch: d.KillSwitch, LAN: d.LAN,
		Alerts: tunnels.AlertCount{Day: d.AlertDay, Sent: d.AlertsSent}, UpdatedAt: utc(d.UpdatedAt),
		UpdatedBy: core.PersonID(d.UpdatedBy),
		Modules:   make(map[core.ModuleID]tunnels.ModuleRow, len(d.Modules))}
	if d.Sealed != "" {
		if p, ok := t.openProfile(d.ID, d.Sealed); ok {
			r.Profile = &p
		} else {
			r.Unreadable = true
		}
	}
	if f := d.Facts; f != nil {
		facts := tunnels.Facts{Address: f.Address, EndpointHost: f.EndpointHost, EndpointPort: f.EndpointPort,
			PeerFingerprint: f.PeerFingerprint, PresharedKey: f.PresharedKey, Keepalive: f.Keepalive, MTU: f.MTU}
		for _, w := range f.Warnings {
			facts.Warnings = append(facts.Warnings, tunnels.Problem{Code: w.Code, Line: w.Line, Message: w.Message,
				Warning: true})
		}
		r.Facts = &facts
	}
	if d.ProfileAt != nil {
		r.ProfileAt = utc(*d.ProfileAt)
	}
	for id, row := range d.Modules {
		r.Modules[core.ModuleID(id)] = tunnels.ModuleRow{ID: core.ModuleID(id), On: row.On, KillSwitch: row.KillSwitch,
			LAN: row.LAN}
	}
	for _, e := range d.Events {
		r.Events = append(r.Events, tunnels.Event{Kind: e.Kind, At: utc(e.At)})
	}
	if inc := d.Incident; inc != nil {
		r.Incident = &tunnels.Incident{Since: utc(inc.Since), Blocked: inc.Blocked, Notified: inc.Notified,
			Muted: inc.Muted, RecoveredAt: optTime(inc.RecoveredAt)}
	}
	if c := d.Check; c != nil {
		r.Check = &tunnels.Check{OK: c.OK, ExitIP: c.ExitIP, Country: c.Country, Colo: c.Colo, Error: c.Error,
			At: utc(c.At)}
	}
	return r
}

func (t tunnelStore) Tunnel(ctx context.Context, key string) (tunnels.Record, error) {
	d, err := findOne[tunnelDoc](ctx, t.s.c(colTunnels), idIs(key))
	if err != nil {
		return tunnels.Record{}, err
	}
	return t.record(d), nil
}

func (t tunnelStore) Tunnels(ctx context.Context) ([]tunnels.Record, error) {
	docs, err := findAll[tunnelDoc](ctx, t.s.c(colTunnels), bson.D{}, bson.D{{Key: "_id", Value: 1}})
	if err != nil {
		return nil, err
	}
	out := make([]tunnels.Record, len(docs))
	for i, d := range docs {
		out[i] = t.record(d)
	}
	return out, nil
}

// upsert applies update to the tunnel of key, making it (of account a) when there is none.
func (t tunnelStore) upsert(ctx context.Context, key string, a core.AccountID, at time.Time, update bson.D) error {
	onInsert := bson.D{{Key: "created_at", Value: at}}
	if a != "" {
		onInsert = append(onInsert, bson.E{Key: "account_id", Value: string(a)})
	}
	update = append(update, bson.E{Key: "$setOnInsert", Value: onInsert})
	c := t.s.c(colTunnels)
	if _, err := c.c.UpdateOne(ctx, idIs(key), update, options.UpdateOne().SetUpsert(true)); err != nil {
		return c.wrap("update", err)
	}
	return nil
}

// changed is the $set of who changed a tunnel and when, with more.
func changed(ch tunnels.Change, more ...bson.E) bson.D {
	return append(bson.D{{Key: "updated_at", Value: ch.At}, {Key: "updated_by", Value: string(ch.By)}}, more...)
}

// pushEvent is the $push of ev that keeps the last tunnels.MaxEvents.
func pushEvent(ev tunnels.Event) bson.E {
	return bson.E{Key: "$push", Value: bson.D{{Key: "events", Value: bson.D{
		{Key: "$each", Value: bson.A{tunnelEventDoc{Kind: ev.Kind, At: ev.At}}},
		{Key: "$slice", Value: -tunnels.MaxEvents}}}}}
}

func (t tunnelStore) SetProfile(ctx context.Context, key string, a core.AccountID, p tunnels.Profile, f tunnels.Facts,
	ch tunnels.Change) error {
	if err := p.Check(); err != nil {
		return fmt.Errorf("store: a tunnel profile is not kept: %w", err) // no part of the profile in the text
	}
	sealed, err := t.sealProfile(key, p)
	if err != nil {
		return err
	}
	facts := &tunnelFactsDoc{Address: f.Address, EndpointHost: f.EndpointHost, EndpointPort: f.EndpointPort,
		PeerFingerprint: f.PeerFingerprint, PresharedKey: f.PresharedKey, Keepalive: f.Keepalive, MTU: f.MTU}
	for _, w := range f.Warnings {
		facts.Warnings = append(facts.Warnings, tunnelProblemDoc{Code: w.Code, Line: w.Line, Message: w.Message})
	}
	return t.upsert(ctx, key, a, ch.At, bson.D{
		{Key: "$set", Value: changed(ch, bson.E{Key: "profile_sealed", Value: sealed}, bson.E{Key: "facts", Value: facts},
			bson.E{Key: "profile_at", Value: ch.At})},
		{Key: "$unset", Value: bson.D{{Key: "incident", Value: ""}, {Key: "check", Value: ""}}},
		pushEvent(tunnels.Event{Kind: tunnels.EventProfile, At: ch.At}),
	})
}

func (t tunnelStore) SetCheck(ctx context.Context, key string, ck tunnels.Check) error {
	c := t.s.c(colTunnels)
	res, err := c.c.UpdateOne(ctx, idIs(key), bson.D{{Key: "$set", Value: bson.D{{Key: "check", Value: tunnelCheckDoc{
		OK: ck.OK, ExitIP: ck.ExitIP, Country: ck.Country, Colo: ck.Colo, Error: ck.Error, At: ck.At}}}}})
	if err != nil {
		return c.wrap("update", err)
	}
	if res.MatchedCount == 0 {
		return c.notFound("update")
	}
	return nil
}

func (t tunnelStore) SetSwitches(ctx context.Context, key string, a core.AccountID, killSwitch, lan bool,
	ch tunnels.Change) error {
	return t.upsert(ctx, key, a, ch.At, bson.D{{Key: "$set", Value: changed(ch,
		bson.E{Key: "kill_switch", Value: killSwitch}, bson.E{Key: "lan", Value: lan})}})
}

func (t tunnelStore) SetModule(ctx context.Context, key string, a core.AccountID, row tunnels.ModuleRow,
	ch tunnels.Change) error {
	field := "modules." + string(row.ID)
	if !row.On && row.KillSwitch == nil && row.LAN == nil {
		// Nothing to keep: the row goes, and a tunnel that does not exist is not made for it.
		c := t.s.c(colTunnels)
		_, err := c.c.UpdateOne(ctx, idIs(key), bson.D{{Key: "$unset", Value: bson.D{{Key: field, Value: ""}}},
			{Key: "$set", Value: changed(ch)}})
		if err != nil {
			return c.wrap("update", err)
		}
		return nil
	}
	return t.upsert(ctx, key, a, ch.At, bson.D{{Key: "$set", Value: changed(ch, bson.E{Key: field,
		Value: tunnelRowDoc{On: row.On, KillSwitch: row.KillSwitch, LAN: row.LAN}})}})
}

func (t tunnelStore) SetIncident(ctx context.Context, key string, inc *tunnels.Incident, alerts *tunnels.AlertCount,
	ev *tunnels.Event) error {
	var set, unset bson.D
	if inc == nil {
		unset = bson.D{{Key: "incident", Value: ""}}
	} else {
		set = bson.D{{Key: "incident", Value: tunnelIncidentDoc{Since: inc.Since, Blocked: inc.Blocked,
			Notified: inc.Notified, Muted: inc.Muted, RecoveredAt: optTime(inc.RecoveredAt)}}}
	}
	if alerts != nil {
		set = append(set, bson.E{Key: "alert_day", Value: alerts.Day}, bson.E{Key: "alerts_sent", Value: alerts.Sent})
	}
	var update bson.D
	if len(set) > 0 {
		update = append(update, bson.E{Key: "$set", Value: set})
	}
	if len(unset) > 0 {
		update = append(update, bson.E{Key: "$unset", Value: unset})
	}
	if ev != nil {
		update = append(update, pushEvent(*ev))
	}
	c := t.s.c(colTunnels)
	res, err := c.c.UpdateOne(ctx, idIs(key), update)
	if err != nil {
		return c.wrap("update", err)
	}
	if res.MatchedCount == 0 {
		return c.notFound("update")
	}
	return nil
}

func (t tunnelStore) DeleteTunnel(ctx context.Context, key string) error {
	return t.s.c(colTunnels).deleteMany(ctx, idIs(key))
}

// DeleteModule removes module m's row from every tunnel.
func (t tunnelStore) DeleteModule(ctx context.Context, m core.ModuleID) error {
	field := "modules." + string(m)
	return t.s.c(colTunnels).updateMany(ctx, bson.D{{Key: field, Value: bson.D{{Key: "$exists", Value: true}}}},
		bson.D{{Key: "$unset", Value: bson.D{{Key: field, Value: ""}}}})
}

// NextGeneration adds one to the larger of the stored counter and after, in one step.
func (t tunnelStore) NextGeneration(ctx context.Context, after int64) (int64, error) {
	c := t.s.c(colHubSettings)
	next := bson.D{{Key: "$add", Value: bson.A{
		bson.D{{Key: "$max", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$n", int64(0)}}}, after}}},
		int64(1)}}}
	var out struct {
		N int64 `bson:"n"`
	}
	err := c.c.FindOneAndUpdate(ctx, idIs(settingsTunnelGeneration),
		mongo.Pipeline{{{Key: "$set", Value: bson.D{{Key: "n", Value: next}}}}},
		options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&out)
	if err != nil {
		return 0, c.wrap("next generation", err)
	}
	return out.N, nil
}
