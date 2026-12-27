package notify

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	gk "github.com/devXpro/mcp-gatekeeper/core"
	"github.com/devXpro/mcp-gatekeeper/people/actorname"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// Confirmations (docs/CONTRACT.md "Confirmations", docs/PUSH.md "Confirmations"): a module's item of kind
// contract.NotifyConfirm goes as a time-sensitive alert push to the person's phones that registered device keys (with
// a bundle, only to the one whose key agreement key it is sealed to; with a trust or a mint, only to those whose app
// registered that feature), and stays open until a device answers with a
// decision signed by its device key, the person decides on the web (an approval with a fresh passkey step-up, only for
// requires any without a bundle), or it expires. The decision goes to the module once, as every result. The hub keeps
// a confirmation's item exactly as the module wrote it, for the phone hashes what the hub hands it.
//
// Logs hold ids, states and reasons only: never a title, a line, a code, a bundle, a key, a signature, a capability or
// an envelope.

const (
	// confirmGrace is how long after expires_at an answer decided before it is still taken; the confirmation ends
	// expired then.
	confirmGrace = contract.ConfirmAnswerGrace * time.Second
	// confirmRecheck is how often an open confirmation is looked at again for devices that are gone.
	confirmRecheck = time.Minute
	// maxAnswerBody caps the body of a device's answer (an envelope is at most confirm.EnvelopeMaxLen characters, a
	// minted bundle confirm.DeviceMaxValueLen).
	maxAnswerBody = 16 << 10
	// confirmOpen is the state of a confirmation nobody has decided yet (the confirmation routes' "state").
	confirmOpen = "open"
	// actionDeviceKeys is the audit action of a device's keys being set or replaced.
	actionDeviceKeys = "device.keys"
)

// Codes of the confirmation routes' answers.
const (
	codeDecided        = "decided"
	codeExpired        = "expired"
	codeDeviceRequired = "device_required"
	codeStepUpRequired = "step_up_required"
)

var (
	errConfirmExpired = &apiError{status: http.StatusGone, code: codeExpired, message: "the confirmation has expired"}
	errDeviceRequired = &apiError{status: http.StatusForbidden, code: codeDeviceRequired,
		message: "only the person's iPhone can approve this confirmation"}
	errStepUpRequired = &apiError{status: http.StatusForbidden, code: codeStepUpRequired,
		message: "confirm with your passkey first"}
)

// errDecided is the 409 of a confirmation decided (or ended) already, with its state.
func errDecided(state string) *apiError {
	return &apiError{status: http.StatusConflict, code: codeDecided, state: state,
		message: "the confirmation is decided already"}
}

// deliverConfirm runs one round of confirmation it when it is due: the checks, the limits and the devices at the
// first round, the checks and the devices again at every later one, then a push to every device that has not got it
// yet. The confirmation stays open until it is decided or ends (settle).
func (s *Service) deliverConfirm(ctx context.Context, it Item, now time.Time) error {
	if it.Confirm == nil { // Take always sets it: a damaged record is not delivered
		s.finish(&it, Result{State: contract.ResultFailed}, now)
		return s.save(ctx, it)
	}
	if !it.Confirm.Admitted {
		done, err := s.admitConfirm(ctx, &it, now)
		if err != nil || done {
			return err
		}
	} else {
		res, err := s.recheckConfirm(ctx, &it, now)
		if err != nil {
			return err
		}
		if res != nil {
			s.finish(&it, *res, now)
			return s.save(ctx, it)
		}
	}
	var sendable []int
	for i, t := range it.Targets {
		if t.Status == TargetPending && now.Before(it.ExpiresAt) {
			sendable = append(sendable, i)
		}
	}
	if len(sendable) == 0 {
		s.settle(&it, now, now)
		return s.save(ctx, it)
	}
	it.Attempts++
	it.NextAt = earlierOf(now.Add(roundLease), it.ExpiresAt.Add(confirmGrace))
	if err := s.Store.UpdateItem(ctx, it); err != nil {
		if errors.Is(err, core.ErrConflict) {
			return nil
		}
		return err
	}
	it.Version++
	return s.pushRound(ctx, it, sendable, now)
}

// admitConfirm is the first round of confirmation it: the checks of every item (no switch), the limits, and its
// devices, each with its capability. done means it is finished and stored, or another writer changed it. Counting the
// person's open confirmations and storing this one as admitted is one step (confirmMu).
func (s *Service) admitConfirm(ctx context.Context, it *Item, now time.Time) (done bool, err error) {
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	res, err := s.checks(ctx, *it, now, true)
	if err == nil && res == nil {
		res, err = s.confirmLimits(ctx, *it, now)
	}
	var targets []Target
	if err == nil && res == nil {
		targets, err = s.confirmTargets(ctx, *it)
		if err == nil && len(targets) == 0 && needsDevice(*it) {
			res = &Result{State: contract.ResultNoDevices, Reason: noDeviceReason(*it)}
		}
	}
	if err != nil {
		return false, err
	}
	if res != nil {
		s.finish(it, *res, now)
		s.log.Info("notify: a confirmation ended before it was sent", zap.String("notification", it.ID),
			zap.String("module", string(it.Module)), zap.String("state", res.State), zap.String("reason", res.Reason))
		return true, s.save(ctx, *it)
	}
	for i := range targets {
		sum := sha256.Sum256([]byte(s.capFor(it.ID, targets[i].Device)))
		targets[i].CapHash = sum[:]
	}
	// Only the first few confirmations of an hour break through Focus (it.Urgent, the push's time-sensitive level); the
	// rest are ordinary pushes, and a muted module's push none.
	if slices.ContainsFunc(targets, func(t Target) bool { return t.Status == TargetPending }) {
		key := "c|" + string(it.Account) + "|" + string(it.Person) + "|" + string(it.Module)
		it.Urgent, _ = s.urgent.allow(now, []string{key}, []int{contract.ConfirmUrgentPerHour})
	}
	it.Targets, it.Confirm.Admitted = targets, true
	if err := s.Store.UpdateItem(ctx, *it); err != nil {
		if errors.Is(err, core.ErrConflict) {
			return true, nil
		}
		return false, err
	}
	it.Version++
	s.log.Debug("notify: a confirmation is open", zap.String("notification", it.ID),
		zap.String("module", string(it.Module)), zap.Int("devices", len(targets)))
	return false, nil
}

// confirmLimits are the limits of a confirmation (docs/CONTRACT.md, "What the hub does with it"):
// contract.ConfirmMaxPending open at once and contract.ConfirmMaxPer10Min in ten minutes per person and module, and
// the module's items in ten minutes; past any, refused rate_limited. confirmMu is held.
func (s *Service) confirmLimits(ctx context.Context, it Item, now time.Time) (*Result, error) {
	open, err := s.Store.ListOpen(ctx, it.Account, it.Person)
	if err != nil {
		return nil, err
	}
	n := 0
	for _, o := range open {
		if o.ID != it.ID && o.Module == it.Module && o.Confirm != nil && o.Confirm.Admitted {
			n++
		}
	}
	limited := &Result{State: contract.ResultRefused, Reason: contract.RefusedRateLimited}
	if n >= contract.ConfirmMaxPending {
		return limited, nil
	}
	keys := []string{"c|" + string(it.Account) + "|" + string(it.Person) + "|" + string(it.Module), "m|" + string(it.Module)}
	if ok, _ := s.limits.allow(now, keys, []int{contract.ConfirmMaxPer10Min, limitModule}); !ok {
		return limited, nil
	}
	return nil, nil
}

// confirmTargets are the devices of the person of confirmation it that can confirm it (canConfirm) and whose passkey
// is alive: pushed to when they take alerts and the person has not muted the module's confirmations (Switch.Confirm),
// quiet otherwise (they answer from the app's list).
func (s *Service) confirmTargets(ctx context.Context, it Item) ([]Target, error) {
	devices, err := s.Store.ListDevices(ctx, it.Person)
	if err != nil {
		return nil, err
	}
	sw, err := s.switchOf(ctx, it.Account, it.Person, it.Module)
	if err != nil {
		return nil, err
	}
	muted := !switchOn(sw, contract.NotifyConfirm)
	var out []Target
	for _, d := range devices {
		if !s.canConfirm(d, it) {
			continue
		}
		alive, err := s.alive(ctx, d)
		if err != nil {
			return nil, err
		}
		if !alive {
			continue
		}
		status := TargetPending
		if d.alertToken() == "" || muted {
			status = TargetQuiet
		}
		out = append(out, Target{Device: d.ID, Name: d.Name, Status: status})
	}
	return out, nil
}

// recheckConfirm is a later round's look at admitted confirmation it: its end, the checks of every round (the module,
// the person), and its devices, of which those that cannot confirm it any more (removed, keys replaced) are dropped.
// When none is left, one that needs a device ends no_devices. A result finishes it; nil leaves it open.
func (s *Service) recheckConfirm(ctx context.Context, it *Item, now time.Time) (*Result, error) {
	if !now.Before(it.ExpiresAt.Add(confirmGrace)) {
		return &Result{State: contract.ResultExpired}, nil
	}
	if res, err := s.checks(ctx, *it, now, false); res != nil || err != nil {
		return res, err
	}
	able := 0
	for i, t := range it.Targets {
		d, err := s.Store.GetDevice(ctx, t.Device)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return nil, err
		}
		ok := err == nil && s.canConfirm(d, *it)
		if ok {
			if ok, err = s.alive(ctx, d); err != nil {
				return nil, err
			}
		}
		if !ok {
			it.Targets[i].Status = TargetDropped
			continue
		}
		able++
	}
	if able == 0 && len(it.Targets) > 0 && needsDevice(*it) {
		return &Result{State: contract.ResultNoDevices, Reason: noDeviceReason(*it)}, nil
	}
	return nil, nil
}

// canConfirm reports whether device d can confirm item it: a phone whose keys count (keysCount) of the item's account
// and person, for a bundle the one whose key agreement key the bundle is sealed to, for a trust one whose registration
// lists contract.ConfirmFeatureTrust (an app that does not would not pin the receiver), and for a mint one whose
// registration lists contract.ConfirmFeatureMint (an app that does not would show a plain approval and make nothing).
func (s *Service) canConfirm(d Device, it Item) bool {
	return it.Confirm != nil && d.Account == it.Account && d.Person == it.Person && s.keysCount(d) &&
		(it.Confirm.KID == "" || confirm.KID(d.Keys.Agree) == it.Confirm.KID) &&
		(it.Confirm.Item.Trust == nil || slices.Contains(d.ConfirmFeatures, contract.ConfirmFeatureTrust)) &&
		(it.Confirm.Item.Mint == nil || slices.Contains(d.ConfirmFeatures, contract.ConfirmFeatureMint))
}

// holdsKeys reports whether a device of platform may hold device keys: an iPhone or an Android phone, never a watch.
func holdsKeys(platform string) bool { return platform == PlatformIOS || platform == PlatformAndroid }

// keysCount reports whether device d's keys confirm and take bundles: it has keys, and it is an iPhone, or an Android
// phone of the app FH_APP_BUNDLES names now. An operator who takes the Android app out of FH_APP_BUNDLES takes its
// phones' keys out with it, without deleting a device.
func (s *Service) keysCount(d Device) bool {
	if d.Keys == nil {
		return false
	}
	switch d.Platform {
	case PlatformIOS:
		return true
	case PlatformAndroid:
		return d.Bundle != "" && d.Bundle == s.Config.Bundles[PlatformAndroid]
	}
	return false
}

// needsDevice reports whether confirmation it ends no_devices when no device can confirm it: everything but a
// requires any one, which stays open for the web app.
func needsDevice(it Item) bool {
	return it.Confirm.Item.Requires != contract.RequiresAny || it.Confirm.KID != ""
}

// noDeviceReason is the reason of a confirmation no device can take: key_gone for a bundle (no device holds its key
// any more, so it can never be opened), no_keys otherwise.
func noDeviceReason(it Item) string {
	if it.Confirm.KID != "" {
		return contract.ReasonKeyGone
	}
	return contract.ReasonNoKeys
}

// recheckConfirms makes the open confirmations of person p of account a due now, so that their next round drops the
// devices that cannot confirm them any more (removed, keys replaced) and ends those left with none.
func (s *Service) recheckConfirms(ctx context.Context, a core.AccountID, p core.PersonID) {
	open, err := s.Store.ListOpen(ctx, a, p)
	if err != nil {
		s.log.Warn("notify: cannot list a person's open confirmations", zap.Error(err))
		return
	}
	now := s.now()
	for _, it := range open {
		if it.Confirm == nil || !it.Confirm.Admitted || !it.NextAt.After(now) {
			continue
		}
		it.NextAt = now
		if err := s.Store.UpdateItem(ctx, it); err != nil && !errors.Is(err, core.ErrConflict) {
			s.log.Warn("notify: cannot look at a confirmation again", zap.String("notification", it.ID),
				zap.Error(err))
		}
	}
	kick(s.wake)
}

// HoldsAgreeKey reports whether kid (confirm.KID) is the key agreement key of a device of person p of account a: the
// hub's check of a form's bundle (contract.FormRequest.Bundle, confirm.BundleKID) before it reaches the module.
func (s *Service) HoldsAgreeKey(ctx context.Context, a core.AccountID, p core.PersonID, kid string) (bool, error) {
	if kid == "" {
		return false, nil
	}
	kids, err := s.AgreeKIDs(ctx, a, p)
	if err != nil {
		return false, err
	}
	return slices.Contains(kids, kid), nil
}

// AgreeKIDs are the key ids (confirm.KID) of the key agreement keys of person p's phones in account a, sorted and
// without repeats: the keys a form's bundle may be sealed to (HoldsAgreeKey). The app checks that its own key is
// among them before the person fills such a form in; it seals to its own key, never to one of these.
func (s *Service) AgreeKIDs(ctx context.Context, a core.AccountID, p core.PersonID) ([]string, error) {
	devices, err := s.Store.ListDevices(ctx, p)
	if err != nil {
		return nil, err
	}
	kids := []string{}
	for _, d := range devices {
		if d.Account == a && s.keysCount(d) {
			kids = append(kids, confirm.KID(d.Keys.Agree))
		}
	}
	slices.Sort(kids)
	return slices.Compact(kids), nil
}

// confirmOf is confirmation id while its capabilities are kept, or errNoCall.
func (s *Service) confirmOf(ctx context.Context, id string) (Item, error) {
	if !ntfPattern.MatchString(id) {
		return Item{}, errNoCall
	}
	it, err := s.Store.GetItem(ctx, id)
	if errors.Is(err, core.ErrNotFound) {
		return Item{}, errNoCall
	}
	if err != nil {
		return Item{}, err
	}
	if it.Confirm == nil || !it.Confirm.Admitted || it.CapsUntil != nil && !s.now().Before(*it.CapsUntil) {
		return Item{}, errNoCall
	}
	return it, nil
}

// confirmWithCap is the confirmation of the route when capability (of device, when not empty) is one of its own, as
// callWithCap: otherwise the request is charged to its client address and answered 429 or the one 404.
func (s *Service) confirmWithCap(c *gin.Context, capability, device string, write bool) (Item, bool) {
	it, err := s.confirmOf(c.Request.Context(), c.Param("confirm"))
	if err == nil && targetOfCap(it, capability, device) >= 0 {
		return it, true
	}
	if !s.allowPublic(c, write) {
		return Item{}, false
	}
	if err == nil {
		err = errNoCall
	}
	s.failPublic(c, err)
	return Item{}, false
}

// confirmDoc is the document of a confirmation (GET …/confirms/{id}): the hub, ids and the module's item exactly as
// the hub took it while it is open; its state alone once it is settled.
type confirmDoc struct {
	State      string               `json:"state"`
	Hub        string               `json:"hub,omitempty"`
	ID         string               `json:"id,omitempty"`
	Module     string               `json:"module,omitempty"`
	ModuleName string               `json:"module_name,omitempty"`
	Item       *contract.OutboxItem `json:"item,omitempty"`
	// Cap is the device's capability, in the session route only, for a device of the viewer the confirmation went to.
	Cap string `json:"cap,omitempty"`
}

// confirmState is confirmOpen, or the final state of confirmation it (expired once its end has passed, before the
// next round records it).
func (s *Service) confirmState(it Item) string {
	switch {
	case it.State == StateDone && it.Result != nil:
		return it.Result.State
	case !s.now().Before(it.ExpiresAt.Add(confirmGrace)):
		return contract.ResultExpired
	}
	return confirmOpen
}

func (s *Service) confirmDocOf(ctx context.Context, it Item) confirmDoc {
	st := s.confirmState(it)
	if st != confirmOpen {
		return confirmDoc{State: st}
	}
	item := it.Confirm.Item
	return confirmDoc{State: st, Hub: s.Site.PublicURL, ID: it.ID, Module: string(it.Module),
		ModuleName: s.moduleName(ctx, it.Module), Item: &item}
}

// moduleName is how the hub names module m on a confirmation (its "module_name"): its display name, cleaned as an
// alert's text is (no control or format characters, no line breaks), then its id, which the registry gives to one
// module only: "Vault · vault". A module chooses its own name, even another module's, but never its id, and the id
// comes last, so one module cannot pass for another. Without a name it is the id alone.
func (s *Service) moduleName(ctx context.Context, m core.ModuleID) string {
	if mod, _, err := s.Registry.Get(ctx, m); err == nil {
		return moduleLabel(mod.Name, m)
	}
	return string(m)
}

// moduleLabel is the label of module m named name: the cleaned name, " · ", the id.
func moduleLabel(name string, m core.ModuleID) string {
	name = strings.Join(strings.Fields(cleanText(name, false)), " ")
	if name == "" {
		return string(m)
	}
	return name + " · " + string(m)
}

// getConfirm is GET …/confirms/{confirm}?cap=: the confirmation's document for any of its capabilities; the one 404
// when the owner left its person out of its module (publicMay).
func (s *Service) getConfirm(c *gin.Context) {
	it, ok := s.confirmWithCap(c, c.Query("cap"), "", false)
	if !ok || !s.publicMay(c, it, false) {
		return
	}
	c.JSON(http.StatusOK, s.confirmDocOf(c.Request.Context(), it))
}

// confirmAnswerBody is POST …/confirms/{confirm}/answer.
type confirmAnswerBody struct {
	Cap       string `json:"cap"`
	Device    string `json:"device"`
	Decision  string `json:"decision"`
	Reason    string `json:"reason"`
	DecidedAt int64  `json:"decided_at"`
	DeviceKey string `json:"device_key"`
	Envelope  string `json:"envelope"`
	Bundle    string `json:"bundle"`
	Sig       string `json:"sig"`
}

// answerConfirm is a device's answer, POST …/confirms/{confirm}/answer: the first valid answer decides the
// confirmation. A request with a valid capability is not charged to its address. When the owner left the
// confirmation's person out of its module, nothing is decided and the answer is the one 404 (publicMay).
func (s *Service) answerConfirm(c *gin.Context) {
	var body confirmAnswerBody
	if err := decodeBody(c, &body, maxAnswerBody); err != nil {
		if s.allowPublic(c, true) {
			s.fail(c, err)
		}
		return
	}
	if it, ok := s.confirmWithCap(c, body.Cap, body.Device, true); !ok || !s.publicMay(c, it, true) {
		return
	}
	if body.Device == "" {
		s.fail(c, invalid("device is required"))
		return
	}
	if err := s.decideOnDevice(c.Request.Context(), c.Param("confirm"), body); err != nil {
		s.failPublic(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// decideOnDevice records the decision of device b.Device on confirmation id, after every check of docs/PUSH.md: the
// capability of that device, still open, decided before expires_at, a decision and reason of the contract, the device
// still able to confirm it, and for a signed answer the device's signing key, the signature over the request the hub
// handed out and an envelope exactly where one belongs (confirm.VerifyAnswer).
func (s *Service) decideOnDevice(ctx context.Context, id string, b confirmAnswerBody) error {
	for range 5 {
		it, err := s.confirmOf(ctx, id)
		if err != nil {
			return err
		}
		i := targetOfCap(it, b.Cap, b.Device)
		if i < 0 {
			return errNoCall
		}
		now := s.now()
		if err := s.decidable(it, now); err != nil {
			return err
		}
		if b.DecidedAt <= 0 {
			return invalid("decided_at is required")
		}
		if b.DecidedAt > it.ExpiresAt.UnixMilli() {
			return errConfirmExpired
		}
		if err := checkDecision(b.Decision, b.Reason); err != nil {
			return err
		}
		d, err := s.Store.GetDevice(ctx, b.Device)
		if errors.Is(err, core.ErrNotFound) || err == nil && !s.canConfirm(d, it) {
			return invalid("the device cannot confirm this")
		}
		if err != nil {
			return err
		}
		ans, err := s.deviceAnswer(it, d, b)
		if err != nil {
			return err
		}
		s.finish(&it, Result{State: b.Decision, Reason: b.Reason, Device: it.Targets[i].Name, Confirm: ans}, now)
		err = s.Store.UpdateItem(ctx, it)
		if errors.Is(err, core.ErrConflict) {
			continue
		}
		if err == nil {
			s.log.Info("notify: a device decided a confirmation", zap.String("notification", it.ID),
				zap.String("module", string(it.Module)), zap.String("device", b.Device),
				zap.String("state", b.Decision), zap.Bool("signed", ans.Sig != ""))
		}
		return err
	}
	return fmt.Errorf("notify: confirmation %s keeps changing", id)
}

// decidable says whether confirmation it takes a decision at now: 409 decided once it has a result (410 when that is
// expired), 410 once its end has passed.
func (s *Service) decidable(it Item, now time.Time) error {
	if it.State == StateDone {
		if it.Result == nil || it.Result.State == contract.ResultExpired {
			return errConfirmExpired
		}
		return errDecided(it.Result.State)
	}
	if !now.Before(it.ExpiresAt.Add(confirmGrace)) {
		return errConfirmExpired
	}
	return nil
}

// checkDecision checks a device's decision and its reason against the contract's.
func checkDecision(decision, reason string) error {
	ok := false
	switch decision {
	case contract.ResultApproved:
		ok = reason == ""
	case contract.ResultDenied:
		ok = reason == "" || reason == contract.ReasonUntrusted
	case contract.ResultFailed:
		ok = slices.Contains([]string{contract.ReasonMismatch, contract.ReasonReceiverChanged,
			contract.ReasonReceiverKey, contract.ReasonOpen, contract.ReasonTooLarge, contract.ReasonRules}, reason)
	}
	if !ok {
		return invalid("decision must be approved, denied or failed, with a reason of the contract")
	}
	return nil
}

// deviceAnswer is the module's part of device d's answer b to confirmation it. An approval is signed; a denial or a
// failure may be. A signed answer names d's signing key and verifies over the request the hub handed out; an unsigned
// one carries nothing but when. The approval of a mint carries the bundle the phone made: a bundle sealed to d's own
// key agreement key with room for the mint's bound texts (the hub cannot open it; the signed decision covers it).
func (s *Service) deviceAnswer(it Item, d Device, b confirmAnswerBody) (*contract.ConfirmAnswer, error) {
	if b.Decision != contract.ResultApproved && b.Sig == "" && b.DeviceKey == "" {
		if b.Envelope != "" || b.Bundle != "" {
			return nil, invalid("an envelope or a bundle goes only with a signed approval")
		}
		return &contract.ConfirmAnswer{Via: contract.ViaDevice, DecidedAt: b.DecidedAt}, nil
	}
	if b.DeviceKey != confirm.KID(d.Keys.Sign) {
		return nil, invalid("device_key is not the device's signing key")
	}
	switch mint := it.Confirm.Item.Mint; {
	case mint != nil && b.Decision == contract.ResultApproved:
		if !confirm.ValidBundle(b.Bundle) || confirm.BundleKID(b.Bundle) != confirm.KID(d.Keys.Agree) ||
			!confirm.BundleHolds(b.Bundle, mint.Bound) {
			return nil, invalid("the approval of a mint carries the bundle the phone made, sealed to its own key")
		}
	case b.Bundle != "":
		return nil, invalid("a bundle goes only with the approval of a mint")
	}
	hub, module := s.Site.PublicURL, string(it.Module)
	ans := &contract.ConfirmAnswer{Via: contract.ViaDevice, DecidedAt: b.DecidedAt, DeviceKey: b.DeviceKey,
		DevicePub: confirm.Encode(d.Keys.Sign), Request: confirm.Encode(confirm.RequestHash(hub, module, it.Confirm.Item)),
		Sig: b.Sig, Envelope: b.Envelope, Bundle: b.Bundle}
	res := contract.NotifyResult{ID: it.ItemID, State: b.Decision, Reason: b.Reason, Confirm: ans}
	if err := confirm.VerifyAnswer(hub, module, it.Confirm.Item, res); err != nil {
		return nil, invalid("the answer does not verify: a signature over this request by the device's key, an " +
			"envelope only on an approval for a receiver, sealed to its key, and a bundle only on the approval of a mint")
	}
	return ans, nil
}

// confirmEntry is a confirmation of GET /api/me/confirms.
type confirmEntry struct {
	ID         string         `json:"id"`
	Module     string         `json:"module"`
	ModuleName string         `json:"module_name"`
	Title      string         `json:"title"`
	Lines      []string       `json:"lines"`
	Code       string         `json:"code"`
	Requires   string         `json:"requires"`
	CreatedAt  string         `json:"created_at"`
	ExpiresAt  string         `json:"expires_at"`
	Web        bool           `json:"web"`
	Receiver   *receiverEntry `json:"receiver,omitempty"`
}

// receiverEntry is the receiver of a confirmation's bundle, or the one a trust confirmation pairs: its name and its
// identity key's fingerprint.
type receiverEntry struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
}

// webApproves reports whether the web app may approve confirmation it: requires any, without a bundle.
func webApproves(it Item) bool {
	return it.Confirm.Item.Requires == contract.RequiresAny && it.Confirm.Item.Bundle == nil
}

// listConfirms is GET /api/me/confirms: the viewer's open confirmations, but those of modules the owner left them out
// of (core.ModuleRegistry.Allowed), newest first.
func (s *Service) listConfirms(c *gin.Context) {
	v := viewer(c)
	ctx := c.Request.Context()
	open, err := s.Store.ListOpen(ctx, v.Account.ID, v.Person.ID)
	if err != nil {
		s.fail(c, err)
		return
	}
	now := s.now()
	names := map[core.ModuleID]string{}
	may := map[core.ModuleID]bool{}
	var mine []Item
	for _, it := range open {
		if it.Confirm == nil || !it.Confirm.Admitted || !now.Before(it.ExpiresAt) {
			continue
		}
		ok, seen := may[it.Module]
		if !seen {
			if ok, err = s.Registry.Allowed(ctx, v.Person, it.Module); err != nil {
				s.fail(c, err)
				return
			}
			may[it.Module] = ok
		}
		if ok {
			mine = append(mine, it)
		}
	}
	slices.SortFunc(mine, func(a, b Item) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	out := []confirmEntry{}
	for _, it := range mine {
		if _, ok := names[it.Module]; !ok {
			names[it.Module] = s.moduleName(ctx, it.Module)
		}
		oi := it.Confirm.Item
		e := confirmEntry{ID: it.ID, Module: string(it.Module), ModuleName: names[it.Module], Title: oi.Title,
			Lines: append([]string{}, oi.Lines...), Code: oi.Code, Requires: oi.Requires,
			CreatedAt: rfc3339(it.CreatedAt), ExpiresAt: rfc3339(it.ExpiresAt), Web: webApproves(it)}
		if b := oi.Bundle; b != nil && b.Receiver != nil {
			if key, err := confirm.DecodeKey(b.Receiver.Identity); err == nil {
				e.Receiver = &receiverEntry{Name: b.Receiver.Name, Fingerprint: confirm.Fingerprint(key)}
			}
		}
		if m := oi.Mint; m != nil && m.Receiver != nil {
			if key, err := confirm.DecodeKey(m.Receiver.Identity); err == nil {
				e.Receiver = &receiverEntry{Name: m.Receiver.Name, Fingerprint: confirm.Fingerprint(key)}
			}
		}
		if tr := oi.Trust; tr != nil {
			if key, err := confirm.DecodeKey(tr.Identity); err == nil {
				e.Receiver = &receiverEntry{Name: tr.Name, Fingerprint: confirm.Fingerprint(key)}
			}
		}
		out = append(out, e)
	}
	c.JSON(http.StatusOK, gin.H{"confirms": out})
}

// myConfirm is the viewer's admitted confirmation of the route, or errNotFound. One of a module the owner left the
// viewer out of (core.ModuleRegistry.Allowed) is errNotFound too, and is made due to end (leftOut).
func (s *Service) myConfirm(c *gin.Context) (Item, error) {
	v := viewer(c)
	id := c.Param("confirm")
	if !ntfPattern.MatchString(id) {
		return Item{}, errNotFound
	}
	ctx := c.Request.Context()
	it, err := s.Store.GetItem(ctx, id)
	if errors.Is(err, core.ErrNotFound) || err == nil && (it.Confirm == nil || !it.Confirm.Admitted ||
		it.Account != v.Account.ID || it.Person != v.Person.ID) {
		return Item{}, errNotFound
	}
	if err != nil {
		return Item{}, err
	}
	may, err := s.Registry.Allowed(ctx, v.Person, it.Module)
	if err != nil {
		return Item{}, err
	}
	if !may {
		s.leftOut(c, it)
		return Item{}, errNotFound
	}
	return it, nil
}

// getMyConfirm is GET /api/me/confirms/{confirm}?device=: the public route's document, and the capability of device
// when it is a device of the viewer the confirmation went to, so the app opens a confirmation from its list as from a
// push.
func (s *Service) getMyConfirm(c *gin.Context) {
	it, err := s.myConfirm(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	doc := s.confirmDocOf(c.Request.Context(), it)
	if dev := c.Query("device"); doc.State == confirmOpen && dev != "" &&
		slices.ContainsFunc(it.Targets, func(t Target) bool { return t.Device == dev && len(t.CapHash) > 0 }) {
		ok, err := s.sessionHoldsDevice(c.Request.Context(), viewer(c), dev)
		if err != nil {
			s.fail(c, err)
			return
		}
		if ok {
			doc.Cap = s.capFor(it.ID, dev)
		}
	}
	c.JSON(http.StatusOK, doc)
}

// sessionHoldsDevice reports whether the viewer's session is the app of device dev: an app session (never a browser's)
// of the person's own device that sessionOwns. A capability is a device's own power: answering as the phone, even
// unsigned, reaches the module as "from the phone".
func (s *Service) sessionHoldsDevice(ctx context.Context, v core.Viewer, dev string) (bool, error) {
	if v.Session.Kind != gk.SessionApp {
		return false, nil
	}
	d, err := s.Store.GetDevice(ctx, dev)
	if errors.Is(err, core.ErrNotFound) || err == nil && (d.Person != v.Person.ID || d.Account != v.Account.ID) {
		return false, nil
	}
	return err == nil && s.sessionOwns(v, d), err
}

// sessionOwns reports whether the viewer's session is device d's own: it signed in with the passkey d registered with.
// A device that remembers no passkey (registered by a session that did not say) cannot tell, and every app session of
// its person counts as its own.
func (s *Service) sessionOwns(v core.Viewer, d Device) bool {
	return len(d.CredentialID) == 0 || bytes.Equal(d.CredentialID, s.Credential(v))
}

// decideOnWeb is POST /api/me/confirms/{confirm} {"decision": "approved"|"denied"}: any session of the person denies;
// an approval needs requires any without a bundle (else 403 device_required) and a fresh step-up (else 403
// step_up_required).
func (s *Service) decideOnWeb(c *gin.Context) {
	var body struct {
		Decision string `json:"decision"`
	}
	if err := decodeBody(c, &body, maxBody); err != nil {
		s.fail(c, err)
		return
	}
	v := viewer(c)
	ctx := c.Request.Context()
	for range 5 {
		it, err := s.myConfirm(c)
		if err != nil {
			s.fail(c, err)
			return
		}
		if body.Decision != contract.ResultApproved && body.Decision != contract.ResultDenied {
			s.fail(c, invalid("decision must be approved or denied"))
			return
		}
		now := s.now()
		if err := s.decidable(it, now); err != nil {
			s.fail(c, err)
			return
		}
		via := contract.ViaSession
		if body.Decision == contract.ResultApproved {
			switch {
			case !webApproves(it):
				s.fail(c, errDeviceRequired)
				return
			case !now.Before(v.Session.StepUpUntil):
				s.fail(c, errStepUpRequired)
				return
			}
			via = contract.ViaPasskey
		}
		if !now.Before(it.ExpiresAt) {
			s.fail(c, errConfirmExpired)
			return
		}
		s.finish(&it, Result{State: body.Decision,
			Confirm: &contract.ConfirmAnswer{Via: via, DecidedAt: now.UnixMilli()}}, now)
		err = s.Store.UpdateItem(ctx, it)
		if errors.Is(err, core.ErrConflict) {
			continue
		}
		if err != nil {
			s.fail(c, err)
			return
		}
		s.log.Info("notify: a session decided a confirmation", zap.String("notification", it.ID),
			zap.String("module", string(it.Module)), zap.String("state", body.Decision), zap.String("via", via))
		c.Status(http.StatusNoContent)
		return
	}
	s.fail(c, fmt.Errorf("notify: confirmation %s keeps changing", c.Param("confirm")))
}

// setKeys applies the device keys of a PUT to device d (docs/PUSH.md, "Device keys"): only on a phone (holdsKeys),
// two P-256 keys whose proof verifies for this hub and device. New keys replace both; the same keys again change
// nothing. changed reports new keys, rotated that they replaced others.
func (s *Service) setKeys(d *Device, k *confirm.DeviceKeys, now time.Time) (changed, rotated bool, err error) {
	if k == nil {
		if d.Keys != nil && !holdsKeys(d.Platform) {
			return false, false, invalid("keys are for an iPhone or an Android phone only")
		}
		return false, false, nil
	}
	if !holdsKeys(d.Platform) {
		return false, false, invalid("keys are for an iPhone or an Android phone only")
	}
	sign, agree, err := k.Check(s.Site.PublicURL, d.ID)
	if err != nil {
		return false, false, invalid("keys must be two different P-256 keys and a proof by the signing key for this " +
			"hub and device")
	}
	if d.Keys != nil && bytes.Equal(d.Keys.Sign, sign) && bytes.Equal(d.Keys.Agree, agree) {
		return false, false, nil
	}
	rotated = d.Keys != nil
	d.Keys = &DeviceKeys{Sign: sign, Agree: agree, SetAt: now}
	return true, rotated, nil
}

// auditKeys records that device d's keys were set or replaced: the device id and the keys' ids only.
func (s *Service) auditKeys(c *gin.Context, d Device, rotated bool) {
	ctx := c.Request.Context()
	detail := map[string]string{"sign": confirm.KID(d.Keys.Sign), "agree": confirm.KID(d.Keys.Agree)}
	if rotated {
		detail["replaced"] = "true"
	}
	e := core.AuditEntry{At: d.Keys.SetAt, AccountID: d.Account, Actor: d.Person, Action: actionDeviceKeys,
		Target: d.ID, Detail: detail, IP: core.ClientIP(c.Request, s.Site.ClientIP)}
	if err := s.Hub.Audit().Append(ctx, actorname.Stamp(ctx, s.Hub.People(), e)); err != nil {
		s.log.Error("notify: cannot audit a device's keys", zap.String("device", d.ID), zap.Error(err))
	}
}
