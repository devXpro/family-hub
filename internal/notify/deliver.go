package notify

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	callGrace   = 15 * time.Second // a call ends missed this long after it stops ringing
	capsKeep    = time.Hour        // the capabilities of a call are kept this long after it ends
	roundLease  = time.Minute      // a round that dies in the middle is tried again after this
	sendTimeout = 35 * time.Second // one push through the relay, which may try Apple up to three times
	itemMaxLife = 24 * time.Hour   // an item is tried at most this long after the hub took it
	forgetAfter = 7 * 24 * time.Hour
	retryFirst  = 2 * time.Second // the delay after the first round that sent nothing, doubled each time
	retryMax    = 5 * time.Minute
	priorityNow = 10
	voipSuffix  = ".voip"
)

// Apple's reasons that drop a token with a 400 (docs/PUSH.md, "Delivery").
var droppingReasons = []string{"BadDeviceToken", "DeviceTokenNotForTopic"}

// FCM's error codes that drop a token: the install is gone (404), or the token is another Firebase project's (403).
const (
	fcmUnregistered = "UNREGISTERED"
	fcmMismatch     = "SENDER_ID_MISMATCH"
)

// pauseFCM is the key of the pause of Android pushes in relayState: Google refusing the relay's service account
// pauses those alone, never Apple's environments.
const pauseFCM = "fcm"

// fcmSendTimeout bounds one FCM push through the Android relay, which tries FCM within fcm.SendWithin: shorter than
// sendTimeout, as it holds a delivery worker that the hub's other pushes may be waiting for.
const fcmSendTimeout = 15 * time.Second

// outcome is what became of one push.
type outcome struct {
	status     string        // TargetSent, TargetPending, TargetDropped or TargetFailed
	retryAfter time.Duration // the relay's Retry-After, or the rest of a pause
	pause      bool          // the relay refuses the hub's pushes of env (Apple refuses its key)
	env        string        // the device's environment
	fcm        bool          // an Android phone's push, through FCM
}

// Deliver runs one round of item id when it is due: the checks and the devices at the first round, then a push to
// every device that has not got it yet, then the item's next state. A round that sends something writes the item
// before it sends (the capabilities and a lease) and after; an item another writer changed meanwhile (a call
// answered) keeps that writer's state.
func (s *Service) Deliver(ctx context.Context, id string) error {
	now := s.now()
	it, err := s.Store.GetItem(ctx, id)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if it.State == StateDone || it.NextAt.After(now) {
		return nil
	}
	if it.Kind == contract.NotifyConfirm {
		return s.deliverConfirm(ctx, it, now)
	}
	first := len(it.Targets) == 0
	if first {
		done, err := s.start(ctx, &it, now)
		if err != nil {
			return err
		}
		if done {
			return s.save(ctx, it)
		}
	}
	var sendable []int
	for i, t := range it.Targets {
		if t.Status == TargetPending && now.Before(s.lastTry(it)) {
			sendable = append(sendable, i)
		}
	}
	if !first && !it.Test {
		// A later round that sends again: the switches, the module, the membership and the access are checked again
		// (SR1-19). One that sends nothing checks only that the owner did not leave the person out of the module, so a
		// person left out ends a ringing call at once (AccessLost, and the call's own routes, make it due). A hub alert
		// has no module: a round that sends checks its person only.
		var res *Result
		switch {
		case it.Hub && len(sendable) > 0:
			res, err = s.hubChecks(ctx, it, now, false)
		case it.Hub:
		case len(sendable) > 0:
			res, err = s.checks(ctx, it, now, false)
		default:
			res, err = s.leftOutCheck(ctx, it, now)
		}
		if err != nil {
			return err
		}
		if res != nil {
			if it.Kind == contract.NotifyAlert && slices.ContainsFunc(it.Targets, sentTo) {
				// A device took it already: the module's result stays `delivered`, whatever changed since.
				res = &Result{State: contract.ResultDelivered}
			}
			s.finish(&it, *res, now)
			return s.save(ctx, it)
		}
	}
	if len(sendable) == 0 {
		s.settle(&it, now, now)
		return s.save(ctx, it)
	}

	// Claim the round: the capabilities first (a device may answer as soon as it rings), and a lease.
	for _, i := range sendable {
		if it.Call != nil {
			sum := sha256.Sum256([]byte(s.capFor(it.ID, it.Targets[i].Device)))
			it.Targets[i].CapHash = sum[:]
		}
	}
	it.Attempts++
	it.NextAt = now.Add(roundLease)
	if err := s.Store.UpdateItem(ctx, it); err != nil {
		if errors.Is(err, core.ErrConflict) {
			return nil
		}
		return err
	}
	it.Version++
	return s.pushRound(ctx, it, sendable, now)
}

// pushRound sends item it to its targets sendable at once, after the round was claimed, and merges the outcomes.
func (s *Service) pushRound(ctx context.Context, it Item, sendable []int, now time.Time) error {
	moduleName := string(it.Module)
	if !it.Test && !it.Hub {
		if m, _, err := s.Registry.Get(ctx, it.Module); err == nil {
			moduleName = m.Name
			if it.Kind == contract.NotifyConfirm {
				moduleName = moduleLabel(m.Name, it.Module) // a confirmation names its module by id too
			}
		}
	}
	outcomes := make(map[string]outcome, len(sendable))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, i := range sendable {
		t := it.Targets[i]
		wg.Go(func() {
			o := s.push(ctx, it, t, moduleName, now)
			mu.Lock()
			outcomes[t.Device] = o
			mu.Unlock()
		})
	}
	wg.Wait()

	// The next round: the backoff, or a relay's Retry-After or pause when it is longer. An Android phone's (another
	// relay's, another operator's) counts only when no other device is still to get the item, so it never postpones an
	// iPhone's or a watch's retry; the Android phone is tried with theirs, its pause still kept by push.
	retryAt := now.Add(backoff(it.Attempts))
	var fcmAt time.Time
	others := false
	for _, o := range outcomes {
		if o.pause {
			s.pause(o.env, now)
		}
		if o.fcm {
			fcmAt = laterOf(fcmAt, now.Add(o.retryAfter))
			continue
		}
		others = others || o.status == TargetPending
		retryAt = laterOf(retryAt, now.Add(o.retryAfter))
	}
	if !others {
		retryAt = laterOf(retryAt, fcmAt)
	}
	return s.merge(ctx, it.ID, outcomes, retryAt)
}

// start runs the checks of the first round and finds the devices; done means the item is finished.
func (s *Service) start(ctx context.Context, it *Item, now time.Time) (done bool, err error) {
	if it.Hub {
		res, err := s.hubChecks(ctx, *it, now, true)
		if err != nil {
			return false, err
		}
		if res != nil {
			s.finish(it, *res, now)
			return true, nil
		}
	}
	if !it.Test && !it.Hub {
		res, err := s.admit(ctx, *it, now)
		if err != nil {
			return false, err
		}
		if res != nil {
			s.finish(it, *res, now)
			return true, nil
		}
		if it.Urgent && it.Kind == contract.NotifyAlert {
			key := string(it.Account) + "|" + string(it.Person) + "|" + string(it.Module)
			if ok, _ := s.urgent.allow(now, []string{key}, []int{limitUrgent}); !ok {
				it.Urgent = false // too many urgent alerts this hour: an ordinary one (SR1-22)
				s.log.Info("notify: an urgent alert goes as an ordinary one: the module sent too many this hour",
					zap.String("notification", it.ID), zap.String("module", string(it.Module)))
			}
		}
	}
	targets, err := s.targets(ctx, *it)
	if err != nil {
		return false, err
	}
	if len(targets) == 0 {
		s.finish(it, Result{State: contract.ResultNoDevices}, now)
		return true, nil
	}
	it.Targets = targets
	if it.Kind == contract.NotifyCall {
		it.Call = &Call{T0: now, Exp: now.Add(ringFor(it.RingFor)), State: CallRinging}
	}
	return false, nil
}

// admit is the checks of docs/CONTRACT.md, "Notifications", in their order, and the refusal or the final result of
// the first that fails; nil admits the item. The limits count only an item that passed every other check.
func (s *Service) admit(ctx context.Context, it Item, now time.Time) (*Result, error) {
	if res, err := s.checks(ctx, it, now, true); res != nil || err != nil {
		return res, err
	}
	perPerson := limitAlertsPerson
	if it.Kind == contract.NotifyCall {
		perPerson = limitCallsPerson
	}
	keys := []string{"p|" + string(it.Account) + "|" + string(it.Person) + "|" + string(it.Module) + "|" + it.Kind,
		"m|" + string(it.Module)}
	if ok, _ := s.limits.allow(now, keys, []int{perPerson, limitModule}); !ok {
		return &Result{State: contract.ResultRefused, Reason: contract.RefusedRateLimited}, nil
	}
	return nil, nil
}

// checks are admit's checks but the limits: the kind is declared, the module is switched on for the account and
// visible to it, the person is an active member of the account and may use the module (the owner did not leave them
// out), the item has not expired (first round only: later, an alert fails at its deadline and a call rings to its
// end), and the person's switch is on. Every round that sends runs them (SR1-19), so a switch turned off, a module
// switched off or hidden, a person who left or a person left out of the module stops a retry.
func (s *Service) checks(ctx context.Context, it Item, now time.Time, first bool) (*Result, error) {
	_, man, err := s.Registry.Get(ctx, it.Module)
	if errors.Is(err, core.ErrNotFound) {
		return refusedWith(contract.RefusedNotEnabled), nil
	}
	if err != nil {
		return nil, err
	}
	if !slices.Contains(man.Notify, it.Kind) {
		return refusedWith(contract.RefusedKind), nil
	}
	on, err := s.Registry.Enabled(ctx, it.Account, it.Module)
	if err != nil {
		return nil, err
	}
	if !on {
		return refusedWith(contract.RefusedNotEnabled), nil
	}
	if res, err := s.personChecks(ctx, it, now); res != nil || err != nil {
		return res, err
	}
	if first && !now.Before(it.ExpiresAt) {
		return &Result{State: contract.ResultExpired}, nil
	}
	if it.Kind == contract.NotifyConfirm {
		return nil, nil // no switch: a confirmation is what the person just asked for
	}
	sw, err := s.switchOf(ctx, it.Account, it.Person, it.Module)
	if err != nil {
		return nil, err
	}
	if !switchOn(sw, it.Kind) {
		return &Result{State: contract.ResultOff}, nil
	}
	return nil, nil
}

// personChecks are the checks of item it's person: an active member of the item's account (else refused person) whom
// the owner did not leave out of its module (core.ModuleRegistry.Allowed; else refused no_access).
func (s *Service) personChecks(ctx context.Context, it Item, now time.Time) (*Result, error) {
	p, err := s.Hub.People().Get(ctx, it.Person)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return nil, err
	}
	if err != nil || p.AccountID != it.Account || !p.Active(now) {
		return refusedWith(contract.RefusedPerson), nil
	}
	ok, err := s.Registry.Allowed(ctx, p, it.Module)
	if err != nil {
		return nil, err
	}
	if !ok {
		return refusedWith(contract.RefusedNoAccess), nil
	}
	return nil, nil
}

// leftOutCheck is the check of a later round that sends nothing: refused no_access when the owner left the item's
// person out of its module, nil otherwise. A module switched off for the family, or a person gone or no longer active,
// changes nothing here: those items end as they did before per-person access (the sending rounds, the person's erase).
func (s *Service) leftOutCheck(ctx context.Context, it Item, now time.Time) (*Result, error) {
	res, err := s.personChecks(ctx, it, now)
	if res != nil && res.Reason == contract.RefusedPerson {
		return nil, nil
	}
	return res, err
}

// refusedWith is the result of an item the hub refused for reason.
func refusedWith(reason string) *Result {
	return &Result{State: contract.ResultRefused, Reason: reason}
}

// targets are the devices of the item's person that take its kind (docs/PUSH.md, "Delivery"); a test's is its one
// device, whatever its ring switch. A device whose passkey is gone is dropped on the way.
func (s *Service) targets(ctx context.Context, it Item) ([]Target, error) {
	devices, err := s.Store.ListDevices(ctx, it.Person)
	if err != nil {
		return nil, err
	}
	var out []Target
	for _, d := range devices {
		switch {
		case d.Account != it.Account:
			continue
		case it.Test && d.ID != it.Device:
			continue
		case it.Kind == contract.NotifyCall && (d.callToken() == "" || !d.Ring && !it.Test):
			continue
		case it.Kind == contract.NotifyAlert && d.alertToken() == "":
			continue
		}
		alive, err := s.alive(ctx, d)
		if err != nil {
			return nil, err
		}
		if !alive {
			continue
		}
		out = append(out, Target{Device: d.ID, Name: d.Name, Status: TargetPending})
	}
	return out, nil
}

// alive reports whether the passkey device d was registered with still exists and is its person's; a device that
// knows no passkey is alive. A device that is not is deleted.
func (s *Service) alive(ctx context.Context, d Device) (bool, error) {
	if len(d.CredentialID) == 0 {
		return true, nil
	}
	pk, err := s.Hub.Passkeys().GetByCredentialID(ctx, d.CredentialID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return false, err
	}
	if err == nil && pk.PersonID == d.Person {
		return true, nil
	}
	if err := s.Store.DeleteDevice(ctx, d.ID); err != nil && !errors.Is(err, core.ErrNotFound) {
		return false, err
	}
	s.log.Info("notify: dropped a device whose passkey is gone", zap.String("device", d.ID),
		zap.String("person", string(d.Person)))
	return false, nil
}

// push sends item it to target t once and says what became of it.
func (s *Service) push(ctx context.Context, it Item, t Target, moduleName string, now time.Time) (o outcome) {
	log := s.log.With(zap.String("notification", it.ID), zap.String("device", t.Device))
	d, err := s.Store.GetDevice(ctx, t.Device)
	if errors.Is(err, core.ErrNotFound) {
		return outcome{status: TargetDropped}
	}
	if err != nil {
		log.Warn("notify: cannot read a device", zap.Error(err))
		return outcome{status: TargetPending}
	}
	if alive, err := s.alive(ctx, d); err != nil {
		log.Warn("notify: cannot check a device's passkey", zap.Error(err))
		return outcome{status: TargetPending}
	} else if !alive {
		return outcome{status: TargetDropped}
	}
	pushType, token, topic := pushrelay.PushAlert, d.alertToken(), d.Bundle
	expiration := s.deadline(it)
	if it.Call != nil {
		pushType, token, topic, expiration = pushrelay.PushVoIP, d.callToken(), d.Bundle+voipSuffix, it.Call.Exp
	}
	if token == "" {
		return outcome{status: TargetDropped}
	}
	if len(d.SealKey) != SealKeySize {
		log.Warn("notify: the device's seal key cannot be read (a new settings key?); it gets no pushes")
		return outcome{status: TargetFailed}
	}
	android := d.Platform == PlatformAndroid
	defer func() { o.fcm = android }()
	shape, pause := pushType, d.Env
	if android {
		shape, pause, topic = shapeFCM, pauseFCM, d.Bundle
	}
	payload, err := buildPayload(s.plain(it, t, moduleName), shape,
		sealTarget{key: d.SealKey, bundle: d.Bundle, device: d.ID})
	if err != nil {
		log.Warn("notify: cannot build a payload", zap.Error(err))
		return outcome{status: TargetFailed}
	}
	relay := s.relayOf(d)
	if relay == nil {
		log.Warn("notify: no push relay client is wired")
		return outcome{status: TargetPending}
	}
	if until, paused := s.paused(pause, now); paused {
		return outcome{status: TargetPending, retryAfter: until.Sub(now), env: pause}
	}
	timeout := sendTimeout
	if android {
		// A slow or hanging Android relay holds at most half the delivery workers, each for at most fcmSendTimeout: the
		// other half keeps delivering everyone's pushes. A push that finds that half taken waits for its next round
		// without sending, so it holds no worker.
		select {
		case s.fcmSends <- struct{}{}:
			defer func() { <-s.fcmSends }()
		default:
			log.Debug("notify: every FCM slot is taken; the push waits for its next round")
			return outcome{status: TargetPending}
		}
		timeout = fcmSendTimeout
	}
	sctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req := pushrelay.SendRequest{Token: token, Env: d.Env, PushType: pushType, Topic: topic, Priority: priorityNow,
		Expiration: expiration.Unix(), ID: apnsID(it.ID, d.ID), Payload: payload}
	switch {
	case android:
		// FCM has no environment, apns-id or collapse id: the sealed payload carries the collapse (Plain.collapse).
		req.Service, req.Env, req.ID = pushrelay.ServiceFCM, "", ""
	case it.Call == nil:
		// A second push of the same alert replaces the first on the device, and so does a later alert of its group.
		req.CollapseID = cmp.Or(it.Collapse, it.ID)
	}
	ans, err := relay.Send(sctx, req)
	if err != nil {
		o = s.refused(log, err)
		o.env = pause
		return o
	}
	switch {
	case ans.Status == 200:
		if err := s.Store.TouchDevice(ctx, d.ID, now); err != nil {
			log.Warn("notify: cannot touch a device", zap.Error(err))
		}
		log.Debug("notify: push sent", zap.String("type", pushType))
		return outcome{status: TargetSent}
	case android && (ans.Status == 404 && ans.Reason == fcmUnregistered || ans.Status == 403 && ans.Reason == fcmMismatch):
		s.dropToken(ctx, log, d, pushType, ans)
		return outcome{status: TargetDropped}
	case android && (ans.Status == 429 || ans.Status >= 500):
		log.Info("notify: FCM asks to try again", zap.Int("status", ans.Status), zap.String("reason", ans.Reason))
		return outcome{status: TargetPending}
	case android:
		log.Warn("notify: FCM refused a push", zap.Int("status", ans.Status), zap.String("reason", ans.Reason))
		return outcome{status: TargetFailed}
	case ans.Status == 410 || ans.Status == 400 && slices.Contains(droppingReasons, ans.Reason):
		s.dropToken(ctx, log, d, pushType, ans)
		return outcome{status: TargetDropped}
	case ans.Status == 429 || ans.Status >= 500:
		log.Info("notify: Apple asks to try again", zap.Int("status", ans.Status), zap.String("reason", ans.Reason))
		return outcome{status: TargetPending}
	}
	log.Warn("notify: Apple refused a push", zap.Int("status", ans.Status), zap.String("reason", ans.Reason))
	return outcome{status: TargetFailed}
}

// refused maps the relay's refusal of one push (*pushrelay.RefusalError); any other error is an unreachable relay.
func (s *Service) refused(log *zap.Logger, err error) outcome {
	var r *pushrelay.RefusalError
	if !errors.As(err, &r) {
		log.Warn("notify: the push relay did not answer", zap.Error(err))
		return outcome{status: TargetPending}
	}
	code := r.Refusal.Error
	switch {
	case code == pushrelay.RefusedRateLimited || r.Status == http.StatusTooManyRequests:
		log.Info("notify: the push relay limits the hub", zap.Duration("retry_after", r.RetryAfter))
		return outcome{status: TargetPending, retryAfter: r.RetryAfter}
	case code == pushrelay.RefusedKey:
		return outcome{status: TargetPending, pause: true}
	case code == pushrelay.RefusedUnreachable:
		log.Warn("notify: the push relay cannot reach Apple")
		return outcome{status: TargetPending}
	case code == pushrelay.RefusedFCMUnreachable:
		log.Warn("notify: the push relay cannot reach FCM")
		return outcome{status: TargetPending}
	case code == pushrelay.RefusedUnauthorized:
		// Most likely the hub's clock: it may be right again soon.
		log.Error("notify: the push relay refuses the hub's signature; check the hub's clock")
		return outcome{status: TargetPending}
	case code == pushrelay.RefusedEnv || code == pushrelay.RefusedTopic:
		// About this device only (a development build, an app the relay does not serve): never a pause.
		log.Warn("notify: the push relay does not serve the device's environment or topic; it gets no pushes",
			zap.String("code", code))
		return outcome{status: TargetFailed}
	case code == "" || r.Status >= http.StatusInternalServerError:
		// Not the relay's own answer (a proxy's page), or a server error: tried again while the item lives.
		log.Warn("notify: the push relay's address answers with an error", zap.Int("status", r.Status))
		return outcome{status: TargetPending}
	default:
		log.Warn("notify: the push relay refused a push", zap.String("code", code), zap.Int("status", r.Status))
		return outcome{status: TargetFailed}
	}
}

// relayOf is the relay the pushes of device d go through: an Android device's own (FH_PUSH_RELAY_ANDROID) when the hub
// has one, else the hub's.
func (s *Service) relayOf(d Device) Relay {
	if d.Platform == PlatformAndroid && s.AndroidRelay != nil {
		return s.AndroidRelay
	}
	return s.Relay
}

// dropToken forgets the token Apple (or FCM) refused for good: a device without a VoIP token is dropped, an alert token
// cleared. On Android, UNREGISTERED (the app is gone, its Keystore keys with it) drops the device, as Apple's refusal of
// a VoIP token drops an iPhone, and its person's open confirmations are looked at again; SENDER_ID_MISMATCH (the token
// is another Firebase project's: most likely the relay's setting, for every device) clears the token only, so the
// phone keeps its keys and confirms from the list. Only that token: a device that sent a new one while the push was on
// its way (a watch updating its tokens) keeps it.
func (s *Service) dropToken(ctx context.Context, log *zap.Logger, d Device, pushType string, ans pushrelay.Answer) {
	var err error
	switch {
	case d.Platform == PlatformAndroid && ans.Reason == fcmUnregistered:
		err = s.Store.DeleteDeviceWithFCMToken(ctx, d.ID, d.FCMToken)
		log.Info("notify: FCM says the app is gone; the device is dropped", zap.Int("status", ans.Status),
			zap.String("reason", ans.Reason))
		if err == nil && d.Keys != nil {
			s.recheckConfirms(ctx, d.Account, d.Person)
		}
	case d.Platform == PlatformAndroid:
		err = s.Store.ClearFCMToken(ctx, d.ID, d.FCMToken)
		log.Warn("notify: FCM says the device's token is another Firebase project's (check the Android relay); "+
			"the token is cleared", zap.Int("status", ans.Status), zap.String("reason", ans.Reason))
	case pushType == pushrelay.PushVoIP:
		err = s.Store.DeleteDeviceWithVoIPToken(ctx, d.ID, d.VoIPToken)
		log.Info("notify: Apple refused the device's VoIP token; the device is dropped", zap.Int("status", ans.Status),
			zap.String("reason", ans.Reason))
	default:
		err = s.Store.ClearToken(ctx, d.ID, d.AlertToken)
		log.Info("notify: Apple refused the device's alert token; it is cleared", zap.Int("status", ans.Status),
			zap.String("reason", ans.Reason))
	}
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		log.Warn("notify: cannot drop a token", zap.Error(err))
	}
}

// plain is the sealed JSON of item it for target t.
func (s *Service) plain(it Item, t Target, moduleName string) Plain {
	p := Plain{V: PayloadVersion, Hub: s.Site.PublicURL, Kind: it.Kind, ID: it.ID}
	switch {
	case it.Test:
		p.Kind = KindTest
	case it.Hub:
		p.Title, p.Body, p.quiet = it.Title, it.Body, it.Quiet // no module: the app names the hub as the sender
	default:
		p.Module, p.ModuleName = string(it.Module), moduleName
		p.Title, p.Subtitle, p.Body, p.Speech, p.URL, p.Urgent = it.Title, it.Subtitle, it.Body, it.Speech, it.URL,
			it.Urgent
		p.Live = it.Live
	}
	if it.Call != nil {
		p.T0, p.Exp = it.Call.T0.UnixMilli(), it.Call.Exp.UnixMilli()
		p.Cap, p.API = s.capFor(it.ID, t.Device), s.Site.PublicURL+PublicPrefix
	} else {
		p.T0 = it.TakenAt.UnixMilli() // an alert: when the hub took it, the same in every push of it
		p.collapse = it.Collapse      // sealed for an Android phone only (fcmPlain): its group's
	}
	if c := it.Confirm; c != nil {
		// A confirmation: the code and the end, and the device's capability to fetch the rest; never its lines or its
		// bundle.
		p.Code, p.Exp = c.Item.Code, it.ExpiresAt.UnixMilli()
		p.Cap, p.API = s.capFor(it.ID, t.Device), s.Site.PublicURL+PublicPrefix
	}
	return p
}

// capFor is the capability of device for call or confirmation id: an HMAC under the hub's key of capabilities
// (CapKeyFile), in base64url without padding, so the same push sent again carries the same one. Only its sha256 is
// stored.
func (s *Service) capFor(id, device string) string {
	m := hmac.New(sha256.New, s.capKey)
	m.Write([]byte(id + "|" + device))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// merge writes the outcomes of a round into the item as it is now, and its next state.
func (s *Service) merge(ctx context.Context, id string, outcomes map[string]outcome, retryAt time.Time) error {
	for range 5 {
		it, err := s.Store.GetItem(ctx, id)
		if errors.Is(err, core.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		for i, t := range it.Targets {
			if o, ok := outcomes[t.Device]; ok && t.Status == TargetPending {
				it.Targets[i].Status = o.status
			}
		}
		s.settle(&it, s.now(), retryAt)
		err = s.Store.UpdateItem(ctx, it)
		if !errors.Is(err, core.ErrConflict) {
			return err
		}
	}
	return fmt.Errorf("notify: item %s keeps changing", id)
}

// settle sets the item's next state from its targets at now: finished, or when to look at it again. retryAt is the
// next round for devices that are still to get it.
func (s *Service) settle(it *Item, now, retryAt time.Time) {
	if it.State == StateDone {
		return
	}
	sent, pending := 0, 0
	for _, t := range it.Targets {
		switch t.Status {
		case TargetSent:
			sent++
		case TargetPending:
			pending++
		}
	}
	if it.Kind == contract.NotifyConfirm {
		// Open until a device or the web app decides it (decideOnDevice, decideOnWeb), or its end; looked at again every
		// confirmRecheck for devices that are gone, and sooner for a push to send again.
		end := it.ExpiresAt.Add(confirmGrace)
		if !now.Before(end) {
			s.finish(it, Result{State: contract.ResultExpired}, now)
			return
		}
		next := earlierOf(end, now.Add(confirmRecheck))
		if pending > 0 && now.Before(it.ExpiresAt) {
			next = earlierOf(next, laterOf(retryAt, now))
		}
		it.State, it.NextAt = StatePending, next
		return
	}
	if it.Call == nil {
		// An alert stays open for the targets that have not taken it until its deadline, whatever the others did; the
		// first device that took it decides `delivered`, which the module hears when the item finishes.
		deadline := s.deadline(*it)
		switch {
		case pending > 0 && now.Before(deadline):
			it.State, it.NextAt = StatePending, earlierOf(laterOf(retryAt, now), deadline)
		case sent > 0:
			s.finish(it, Result{State: contract.ResultDelivered}, now)
		default:
			s.finish(it, Result{State: contract.ResultFailed}, now)
		}
		return
	}
	c := it.Call
	end := c.Exp.Add(callGrace)
	switch {
	case c.State != CallRinging:
		s.finish(it, Result{State: c.State, Device: c.By}, now)
	case !now.Before(end) && sent > 0:
		s.finish(it, Result{State: contract.ResultMissed}, now)
	case sent == 0 && (pending == 0 || !now.Before(c.Exp)):
		s.finish(it, Result{State: contract.ResultFailed}, now)
	default:
		it.State, it.NextAt = StatePending, end
		if sent > 0 {
			it.State = StateRinging
		}
		if pending > 0 && now.Before(c.Exp) {
			it.NextAt = earlierOf(laterOf(retryAt, now), c.Exp)
		}
	}
}

// finish gives the item its result at now: a module's item queues the result for the module, a call ends (missed
// unless answered or declined), and the texts are forgotten, a confirmation's item with them; the capabilities of a
// call or a confirmation are kept capsKeep longer.
func (s *Service) finish(it *Item, r Result, now time.Time) {
	r.At = now
	it.State, it.Result, it.NextAt = StateDone, &r, now
	it.ResultPending, it.ResultNextAt = !it.Test && !it.Hub, now
	if c := it.Call; c != nil {
		if c.State == CallRinging {
			c.State = CallMissed
		}
		ended, until := now, now.Add(capsKeep)
		c.EndedAt, it.CapsUntil = &ended, &until
	}
	if c := it.Confirm; c != nil {
		until := now.Add(capsKeep)
		it.CapsUntil = &until
		c.Item = contract.OutboxItem{}
	}
	it.Title, it.Subtitle, it.Body, it.Speech, it.URL = "", "", "", "", ""
	if !it.Test && !it.Hub {
		s.kickResults(it.Module)
	}
}

// save writes the item over the version it read; a write that lost to another is dropped, as that one wins.
func (s *Service) save(ctx context.Context, it Item) error {
	if err := s.Store.UpdateItem(ctx, it); err != nil && !errors.Is(err, core.ErrConflict) {
		return err
	}
	return nil
}

// sentTo reports whether target t took its push.
func sentTo(t Target) bool { return t.Status == TargetSent }

// lastTry is the moment after which a pending target is not pushed to again: a call's ring end, an alert's deadline.
func (s *Service) lastTry(it Item) time.Time {
	if it.Call != nil {
		return it.Call.Exp
	}
	return s.deadline(it)
}

// deadline is the last moment an alert is tried: its expiry, at most itemMaxLife after the hub took it.
func (s *Service) deadline(it Item) time.Time {
	return earlierOf(it.ExpiresAt, it.TakenAt.Add(itemMaxLife))
}

// switchOf is person p's switch of module m in account a; the zero Switch when never set.
func (s *Service) switchOf(ctx context.Context, a core.AccountID, p core.PersonID, m core.ModuleID) (Switch, error) {
	list, err := s.Store.ListSwitches(ctx, a, p)
	if err != nil {
		return Switch{}, err
	}
	for _, sw := range list {
		if sw.Module == m {
			return sw, nil
		}
	}
	return Switch{Account: a, Person: p, Module: m}, nil
}

// switchOn reports whether sw lets kind through: a switch never set is on.
func switchOn(sw Switch, kind string) bool {
	v := sw.Alert
	switch kind {
	case contract.NotifyCall:
		v = sw.Call
	case contract.NotifyConfirm:
		v = sw.Confirm
	}
	return v == nil || *v
}

// backoff is the delay after the n-th round: retryFirst, doubled each time, at most retryMax.
func backoff(n int) time.Duration {
	d := retryFirst
	for i := 1; i < n && d < retryMax; i++ {
		d *= 2
	}
	return min(d, retryMax)
}

func earlierOf(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func laterOf(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// apnsID is the apns-id of the push of notification id to device: a UUID (version 8, RFC 9562) made of the SHA-256
// of both, so a push sent again carries the same one.
func apnsID(id, device string) string {
	sum := sha256.Sum256([]byte("family hub apns-id v1|" + id + "|" + device))
	b := sum[:16]
	b[6] = b[6]&0x0f | 0x80
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
