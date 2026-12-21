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

// watchOne updates the incident of the tunnel of key and sends what is due. It reads the tunnel again under writeMu,
// so a profile replaced or a tunnel removed meanwhile is what it decides on.
func (s *Service) watchOne(ctx context.Context, key string, ts deployclient.TunnelStatus,
	routes []deployclient.RouteStatus) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	rec, err := s.Store.Tunnel(ctx, key)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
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
			return s.Store.SetIncident(ctx, rec.Key, nil, nil, nil)
		}
		return nil
	case down && inc == nil:
		inc = &Incident{Since: downSince(now, ts, slices.Concat(blocked, direct)), Blocked: len(blocked) > 0}
		inc.Quiet = rec.LastAlertAt != nil && now.Sub(*rec.LastAlertAt) < s.opts.FlapGuard
		kind := EventDownDirect
		if inc.Blocked {
			kind = EventDownBlocked
		}
		if err := s.Store.SetIncident(ctx, rec.Key, inc, nil, &Event{Kind: kind, At: inc.Since}); err != nil {
			return err
		}
		s.log.Info("tunnels: a tunnel is down while traffic should go through it", zap.String("tunnel", rec.Key),
			zap.Bool("blocked", inc.Blocked), zap.Bool("quiet", inc.Quiet))
	case down && (inc.RecoveredAt != nil || inc.Blocked != (len(blocked) > 0)):
		// Down again before its "restored" went out, or the kill switch changed meanwhile: the same incident.
		inc.RecoveredAt, inc.Blocked = nil, len(blocked) > 0
		if err := s.Store.SetIncident(ctx, rec.Key, inc, nil, nil); err != nil {
			return err
		}
	case !down && inc != nil && back > 0 && inc.RecoveredAt == nil:
		inc.RecoveredAt = &now
		if err := s.Store.SetIncident(ctx, rec.Key, inc, nil, nil); err != nil {
			return err
		}
	}
	if inc == nil {
		return nil
	}
	return s.deliver(ctx, rec, *inc, now, down, blocked, direct)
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

// deliver sends the incident's alert (while the tunnel is down) or its "restored" when one is due, and records it. A
// send that fails is tried again on the next round.
func (s *Service) deliver(ctx context.Context, rec Record, inc Incident, now time.Time, down bool, blocked,
	direct []deployclient.RouteStatus) error {
	switch {
	case inc.RecoveredAt != nil:
		if inc.Notified && !inc.Quiet {
			if err := s.send(ctx, rec, inc, true, nil, nil); err != nil {
				return s.sendFailed(rec, err)
			}
		}
		return s.Store.SetIncident(ctx, rec.Key, nil, nil, &Event{Kind: EventRestored, At: *inc.RecoveredAt})
	case down && !inc.Notified && !inc.Quiet:
		if err := s.send(ctx, rec, inc, false, blocked, direct); err != nil {
			return s.sendFailed(rec, err)
		}
		inc.Notified = true
		return s.Store.SetIncident(ctx, rec.Key, &inc, &now, nil)
	}
	return nil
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

// send sends the incident's alert (restored: its quiet end): to the family's owners for a family's tunnel, to the
// superadmin's Telegram chat for the hub's own.
func (s *Service) send(ctx context.Context, rec Record, inc Incident, restored bool, blocked,
	direct []deployclient.RouteStatus) error {
	if rec.Key == HubKey {
		if s.Admin == nil {
			return alerts.ErrNotConfigured
		}
		return s.Admin.Send(ctx, hubText(inc, restored, blocked, direct), restored)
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
	title, body, kind, ttl := familyText(inc, restored)
	return s.Notifier.SendHubAlert(ctx, notify.HubAlert{Account: rec.Account, People: owners,
		Key:   "tunnel|" + WireID(rec.Key) + "|" + strconv.FormatInt(inc.Since.UnixMilli(), 10) + "|" + kind,
		Title: title, Body: body, Quiet: restored, TTL: ttl})
}

// msgTime is a time in a message: UTC, to the minute, as the admin alerts write it.
func msgTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") + " UTC" }

// clock is a time of the day in a family's push.
func clock(t time.Time) string { return t.UTC().Format("15:04") + " UTC" }

// hubText is the Telegram message of an incident of the hub's tunnel: the module ids and the times, nothing more.
func hubText(inc Incident, restored bool, blocked, direct []deployclient.RouteStatus) string {
	if restored {
		return "Family Hub: the hub tunnel is back at " + msgTime(*inc.RecoveredAt) + "; its traffic goes through it " +
			"again"
	}
	text := "Family Hub: the hub tunnel is down since " + msgTime(inc.Since)
	if l := sources(blocked); l != "" {
		text += "; held back by the kill switch: " + l
	}
	if l := sources(direct); l != "" {
		text += "; going over the server's own line: " + l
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
func familyText(inc Incident, restored bool) (title, body, kind string, ttl time.Duration) {
	if restored {
		return "Home tunnel is back", "The traffic goes through your home connection again since " +
			clock(*inc.RecoveredAt) + ".", "restored", restoredAlertTTL
	}
	body = "No handshake with your home router since " + clock(inc.Since) + ". "
	if inc.Blocked {
		body += "The kill switch holds back the traffic that goes through it until it is back."
	} else {
		body += "Its traffic goes over the server's own line until it is back."
	}
	return "Home tunnel is down", body, "down", downAlertTTL
}
