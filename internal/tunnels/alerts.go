package tunnels

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/notify"
)

// How long a family's alerts are worth delivering.
const (
	downAlertTTL     = 6 * time.Hour
	restoredAlertTTL = time.Hour
)

// watch turns the deployer's status into incidents: a tunnel that has a route blocked (kill switch) or going direct
// is down, which is one alert and, once its routes are back in the tunnel, a quiet "restored". The incident is kept
// in the tunnel's record, so a restart of the hub neither repeats nor loses it.
func (s *Service) watch(ctx context.Context, st deployclient.TunnelsStatus) error {
	recs, err := s.Store.Tunnels(ctx)
	if err != nil {
		return err
	}
	routes := map[string][]deployclient.RouteStatus{}
	for _, r := range st.Routes {
		routes[r.Tunnel] = append(routes[r.Tunnel], r)
	}
	tunnels := map[string]deployclient.TunnelStatus{}
	for _, t := range st.Tunnels {
		tunnels[t.ID] = t
	}
	var errs []error
	for _, rec := range recs {
		id := WireID(rec.Key)
		if err := s.watchOne(ctx, rec.Key, tunnels[id], routes[id]); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// watchOne updates the incident of the tunnel of key and sends what is due. It decides under writeMu, on the tunnel
// read again (a profile replaced or a tunnel removed meanwhile is what it decides on), sends with writeMu released, so
// a slow Telegram or push holds back no upload and no switch, and records what went out under writeMu again.
func (s *Service) watchOne(ctx context.Context, key string, ts deployclient.TunnelStatus,
	routes []deployclient.RouteStatus) error {
	d, ok, err := s.decide(ctx, key, ts, routes)
	if err != nil || !ok {
		return err
	}
	if err := s.send(ctx, d.rec, d.inc, d.restored, d.last, d.blocked, d.direct); err != nil {
		return s.sendFailed(d.rec, err)
	}
	return s.sent(ctx, d)
}

// alertDue is an alert watchOne decided on: the tunnel and its incident as they were then, the tunnel's alert count
// with this alert, and what it says.
type alertDue struct {
	rec             Record
	inc             Incident
	count           AlertCount
	restored, last  bool
	blocked, direct []deployclient.RouteStatus
}

// decide is the part of watchOne under writeMu: it records the incident's changes and says the alert that is due.
func (s *Service) decide(ctx context.Context, key string, ts deployclient.TunnelStatus,
	routes []deployclient.RouteStatus) (alertDue, bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	rec, err := s.Store.Tunnel(ctx, key)
	if errors.Is(err, core.ErrNotFound) {
		return alertDue{}, false, nil
	}
	if err != nil {
		return alertDue{}, false, err
	}
	now := s.now()
	var blocked, direct []deployclient.RouteStatus
	back := 0
	for _, r := range routes {
		switch r.State {
		case deployclient.RouteBlocked:
			blocked = append(blocked, r)
		case deployclient.RouteDirect:
			direct = append(direct, r)
		case deployclient.RouteTunnel:
			back++
		}
	}
	down := len(blocked)+len(direct) > 0
	inc := rec.Incident
	switch {
	case !rec.hasProfile() || !down && len(routes) == 0:
		// No tunnel any more, or nothing goes through it: whatever was open ends without a word.
		if inc != nil {
			return alertDue{}, false, s.Store.SetIncident(ctx, rec.Key, nil, nil, nil)
		}
		return alertDue{}, false, nil
	case down && inc == nil:
		inc = &Incident{Since: downSince(now, ts, slices.Concat(blocked, direct)), Blocked: len(blocked) > 0}
		kind := EventDownDirect
		if inc.Blocked {
			kind = EventDownBlocked
		}
		if err := s.Store.SetIncident(ctx, rec.Key, inc, nil, &Event{Kind: kind, At: inc.Since}); err != nil {
			return alertDue{}, false, err
		}
		s.log.Info("tunnels: a tunnel is down while traffic should go through it", zap.String("tunnel", rec.Key),
			zap.Bool("blocked", inc.Blocked))
	case down && (inc.RecoveredAt != nil || inc.Blocked != (len(blocked) > 0)):
		// Down again before it was back for RestoreAfter, or the kill switch changed meanwhile: the same incident, no
		// new alert and no "restored".
		inc.RecoveredAt, inc.Blocked = nil, len(blocked) > 0
		if err := s.Store.SetIncident(ctx, rec.Key, inc, nil, nil); err != nil {
			return alertDue{}, false, err
		}
	case !down && inc != nil && back > 0 && inc.RecoveredAt == nil:
		inc.RecoveredAt = &now
		if err := s.Store.SetIncident(ctx, rec.Key, inc, nil, nil); err != nil {
			return alertDue{}, false, err
		}
	}
	if inc == nil {
		return alertDue{}, false, nil
	}
	return s.due(ctx, rec, *inc, now, down, blocked, direct)
}

// downSince is when the tunnel went down: its own down_since, else the earliest change of an affected route, else
// now.
func downSince(now time.Time, ts deployclient.TunnelStatus, affected []deployclient.RouteStatus) time.Time {
	since := now
	if !ts.DownSince.IsZero() && ts.DownSince.Before(since) {
		since = ts.DownSince.UTC()
	}
	for _, r := range affected {
		if !r.Since.IsZero() && r.Since.Before(since) {
			since = r.Since.UTC()
		}
	}
	return since.Truncate(time.Millisecond)
}

// due is the alert the incident inc of rec has at now: while the tunnel is down its alert, once the routes have been
// back for RestoreAfter its "restored". Every alert counts against the tunnel's MaxAlertsPerDay: past them an incident
// sends nothing (Muted, recorded here), and a "restored" past them, or of an incident that sent nothing, ends its
// incident here without a word.
func (s *Service) due(ctx context.Context, rec Record, inc Incident, now time.Time, down bool, blocked,
	direct []deployclient.RouteStatus) (alertDue, bool, error) {
	switch {
	case inc.RecoveredAt != nil:
		if now.Sub(*inc.RecoveredAt) < s.opts.RestoreAfter {
			return alertDue{}, false, nil // not settled yet: down again meanwhile, the incident goes on
		}
		done := &Event{Kind: EventRestored, At: *inc.RecoveredAt}
		if !inc.Notified || inc.Muted {
			return alertDue{}, false, s.Store.SetIncident(ctx, rec.Key, nil, nil, done)
		}
		count, last, ok := s.nextAlert(rec, now)
		if !ok {
			return alertDue{}, false, s.Store.SetIncident(ctx, rec.Key, nil, nil, done)
		}
		return alertDue{rec: rec, inc: inc, count: count, restored: true, last: last}, true, nil
	case down && !inc.Notified && !inc.Muted:
		count, last, ok := s.nextAlert(rec, now)
		if !ok {
			inc.Muted = true
			s.log.Info("tunnels: the day's alerts of a tunnel are used up; this incident sends nothing",
				zap.String("tunnel", rec.Key))
			return alertDue{}, false, s.Store.SetIncident(ctx, rec.Key, &inc, nil, nil)
		}
		return alertDue{rec: rec, inc: inc, count: count, last: last, blocked: blocked, direct: direct}, true, nil
	}
	return alertDue{}, false, nil
}

// sent records, under writeMu, the alert d that went out: the tunnel's alert count, and its incident notified or, for
// a "restored", ended. A send that failed records nothing and is tried again on the next round. When the incident
// ended meanwhile (a new profile ends it) only the count is kept; a tunnel removed meanwhile keeps nothing.
func (s *Service) sent(ctx context.Context, d alertDue) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	rec, err := s.Store.Tunnel(ctx, d.rec.Key)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	inc := rec.Incident
	switch {
	case inc == nil || !inc.Since.Equal(d.inc.Since):
		return s.Store.SetIncident(ctx, rec.Key, inc, &d.count, nil)
	case d.restored:
		return s.Store.SetIncident(ctx, rec.Key, nil, &d.count, &Event{Kind: EventRestored, At: *d.inc.RecoveredAt})
	}
	inc.Notified = true
	return s.Store.SetIncident(ctx, rec.Key, inc, &d.count, nil)
}

// nextAlert is the tunnel's alert count with one more alert at now, on its day of Europe/Warsaw, and whether that one
// is the day's last; false when the day's alerts are used up.
func (s *Service) nextAlert(rec Record, now time.Time) (AlertCount, bool, bool) {
	c := rec.Alerts
	if day := now.In(s.zone).Format(time.DateOnly); c.Day != day {
		c = AlertCount{Day: day}
	}
	if c.Sent >= MaxAlertsPerDay {
		return c, false, false
	}
	c.Sent++
	return c, c.Sent == MaxAlertsPerDay, true
}

// sendFailed logs a send that failed (not one that has nowhere to go yet) and lets the next round try again.
func (s *Service) sendFailed(rec Record, err error) error {
	if errors.Is(err, alerts.ErrNotConfigured) || errors.Is(err, errNoOwner) {
		return nil
	}
	s.log.Warn("tunnels: an alert did not go out; tried again on the next round", zap.String("tunnel", rec.Key),
		zap.Error(err))
	return nil
}

// errNoOwner: the family has no active owner to tell.
var errNoOwner = errors.New("tunnels: the family has no active owner")

// send sends the incident's alert (restored: its quiet end; last: the day's last, which says so): to the family's
// active owners for a family's tunnel (notify checks each again when the push goes out), to the superadmin's Telegram
// chat for the hub's own.
func (s *Service) send(ctx context.Context, rec Record, inc Incident, restored, last bool, blocked,
	direct []deployclient.RouteStatus) error {
	if rec.Key == HubKey {
		if s.Admin == nil {
			return alerts.ErrNotConfigured
		}
		return s.Admin.Send(ctx, hubText(inc, restored, last, blocked, direct), restored)
	}
	if s.Notifier == nil {
		return nil
	}
	people, err := s.Hub.People().ListByAccount(ctx, rec.Account)
	if err != nil {
		return err
	}
	var owners []core.PersonID
	for _, p := range people {
		if p.Role == core.RoleOwner && p.Active(s.now()) {
			owners = append(owners, p.ID)
		}
	}
	if len(owners) == 0 {
		return errNoOwner
	}
	title, body, kind, ttl := familyText(inc, restored, last)
	return s.Notifier.SendHubAlert(ctx, notify.HubAlert{Account: rec.Account, People: owners,
		Key:   "tunnel|" + WireID(rec.Key) + "|" + strconv.FormatInt(inc.Since.UnixMilli(), 10) + "|" + kind,
		Title: title, Body: body, Quiet: restored, TTL: ttl, OwnersOnly: true})
}

// msgTime is a time in a message: UTC, to the minute, as the admin alerts write it.
func msgTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") + " UTC" }

// clock is a time of the day in a family's push.
func clock(t time.Time) string { return t.UTC().Format("15:04") + " UTC" }

// lastNote ends the day's last alert of a tunnel.
const lastNote = "Interruptions are frequent today: the next alerts of this tunnel are muted until tomorrow " +
	"(Europe/Warsaw)."

// hubText is the Telegram message of an incident of the hub's tunnel: the module ids and the times, nothing more.
func hubText(inc Incident, restored, last bool, blocked, direct []deployclient.RouteStatus) string {
	var text string
	if restored {
		text = "Family Hub: the hub tunnel is back at " + msgTime(*inc.RecoveredAt) + "; its traffic goes through it " +
			"again"
	} else {
		text = "Family Hub: the hub tunnel is down since " + msgTime(inc.Since)
		if l := sources(blocked); l != "" {
			text += "; held back by the kill switch: " + l
		}
		if l := sources(direct); l != "" {
			text += "; going over the server's own line: " + l
		}
	}
	if last {
		text += ". " + lastNote
	}
	return text
}

// sources lists the routes' modules by id and counts their workers.
func sources(routes []deployclient.RouteStatus) string {
	var mods []string
	workers := 0
	for _, r := range routes {
		switch {
		case r.Source.Module != "":
			mods = append(mods, r.Source.Module)
		case r.Source.Worker != "":
			workers++
		}
	}
	slices.Sort(mods)
	if workers > 0 {
		mods = append(mods, strconv.Itoa(workers)+" worker(s)")
	}
	return strings.Join(mods, ", ")
}

// familyText is the push of an incident of a family's tunnel: its title, body, kind and life.
func familyText(inc Incident, restored, last bool) (title, body, kind string, ttl time.Duration) {
	title, kind, ttl = "Home tunnel is down", "down", downAlertTTL
	switch {
	case restored:
		title, kind, ttl = "Home tunnel is back", "restored", restoredAlertTTL
		body = "The traffic goes through your home connection again since " + clock(*inc.RecoveredAt) + "."
	case inc.Blocked:
		body = "No handshake with your home router since " + clock(inc.Since) + ". The kill switch holds back the " +
			"traffic that goes through it until it is back."
	default:
		body = "No handshake with your home router since " + clock(inc.Since) + ". Its traffic goes over the server's " +
			"own line until it is back."
	}
	if last {
		body += " " + lastNote
	}
	return title, body, kind, ttl
}
