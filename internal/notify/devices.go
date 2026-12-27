package notify

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// The device rules of docs/PUSH.md, "Devices".
const (
	maxDevices    = 8
	minTokenBytes = 16
	maxTokenBytes = 100
	secretBytes   = 32
	// DeviceIPhone, DeviceWatch and DeviceAndroid are the kinds of device a device's name may be: never its owner's
	// name for it. DeviceAndroid is the one name of a PlatformAndroid device, phone or tablet.
	DeviceIPhone  = "iPhone"
	DeviceWatch   = "Apple Watch"
	DeviceAndroid = "Android phone"
	// deviceScheme is the Authorization scheme of a device's own updates.
	deviceScheme = "Device"
	// testRing is how long a test call rings (seconds); a test is tried for testLife.
	testRing = contract.ItemRingDefault
	testLife = 2 * time.Minute
)

var devicePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// deviceJSON is a Device as every device API answers it.
type deviceJSON struct {
	ID         string          `json:"id"`
	Platform   string          `json:"platform"`
	Name       string          `json:"name"`
	Ring       bool            `json:"ring"`
	Alerts     bool            `json:"alerts"`
	CreatedAt  string          `json:"created_at"`
	LastUsedAt string          `json:"last_used_at"`
	Keys       *deviceKeysJSON `json:"keys,omitempty"`
	// ConfirmFeatures are the features of Device.ConfirmFeatures; left out when there are none.
	ConfirmFeatures []string `json:"confirm_features,omitempty"`
	// Lang is Device.Lang; left out when the app said none.
	Lang string `json:"lang,omitempty"`
}

// deviceKeysJSON is a device's keys as the device API shows them: their fingerprints (confirm.Fingerprint) and when
// they were set; never the keys themselves.
type deviceKeysJSON struct {
	Sign  string `json:"sign"`
	Agree string `json:"agree"`
	SetAt string `json:"set_at"`
}

func deviceOut(d Device) deviceJSON {
	out := deviceJSON{ID: d.ID, Platform: d.Platform, Name: d.Name, Ring: d.Ring, Alerts: d.alertToken() != "",
		CreatedAt: rfc3339(d.CreatedAt), LastUsedAt: rfc3339(d.LastUsedAt), ConfirmFeatures: d.ConfirmFeatures,
		Lang: d.Lang}
	if k := d.Keys; k != nil {
		out.Keys = &deviceKeysJSON{Sign: confirm.Fingerprint(k.Sign), Agree: confirm.Fingerprint(k.Agree),
			SetAt: rfc3339(k.SetAt)}
	}
	return out
}

// putDeviceBody is PUT /api/me/devices/{device}: every field given replaces the stored one.
type putDeviceBody struct {
	Platform   *string `json:"platform"`
	Bundle     *string `json:"bundle"`
	Env        *string `json:"env"`
	VoIPToken  *string `json:"voip_token"`
	AlertToken *string `json:"alert_token"`
	FCMToken   *string `json:"fcm_token"`
	SealKey    *string `json:"seal_key"`
	Name       *string `json:"name"`
	Ring       *bool   `json:"ring"`
	// Keys are a phone's device keys, an iPhone's or an Android phone's (docs/PUSH.md, "Device keys"): given, they
	// replace the stored ones.
	Keys *confirm.DeviceKeys `json:"keys"`
	// ConfirmFeatures are the kinds of confirmation beyond the basic ones the app can approve: given, the known ones
	// replace the stored ones; unknown ones are ignored.
	ConfirmFeatures *[]string `json:"confirm_features"`
	// Lang is the BCP 47 tag of the language the app shows the hub in (the one it passes as ?lang=), at most
	// maxLangLen characters (langPattern); "" clears it.
	Lang *string `json:"lang"`
}

// The language of a device (putDeviceBody.Lang): a BCP 47 language with up to three subtags of 1-8 letters or digits.
var langPattern = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8}){0,3}$`)

const maxLangLen = 35

// putDevice registers a device of the viewer, or updates one (docs/PUSH.md, PUT /api/me/devices/{device}). Only the
// app's own session registers: a browser session gets 403. Device keys are set only here, with a session, never by the
// device's own secret.
func (s *Service) putDevice(c *gin.Context) {
	v := viewer(c)
	if !s.Config.On() {
		s.fail(c, errPushOff)
		return
	}
	if v.Session.Kind != gk.SessionApp {
		s.fail(c, errForbidden)
		return
	}
	id := c.Param("device")
	if !devicePattern.MatchString(id) {
		s.fail(c, invalid("the device id must match ^[A-Za-z0-9_-]{16,64}$"))
		return
	}
	var body putDeviceBody
	if err := decodeBody(c, &body, maxBody); err != nil {
		s.fail(c, err)
		return
	}
	ctx := c.Request.Context()
	now := s.now()
	d, err := s.Store.GetDevice(ctx, id)
	created := errors.Is(err, core.ErrNotFound)
	switch {
	case created:
		// An Android device has no APNs token: it may register with no push token at all (docs/PUSH.md, "Android").
		android := body.Platform != nil && *body.Platform == PlatformAndroid
		if android && (body.Bundle == nil || body.Env == nil || body.SealKey == nil || body.Name == nil) {
			s.fail(c, invalid("a new android device needs platform, bundle, env, seal_key and name"))
			return
		}
		if body.Platform == nil || body.Bundle == nil || body.Env == nil || body.VoIPToken == nil && !android ||
			body.SealKey == nil || body.Name == nil {
			s.fail(c, invalid("a new device needs platform, bundle, env, voip_token, seal_key and name"))
			return
		}
		mine, err := s.Store.ListDevices(ctx, v.Person.ID)
		if err != nil {
			s.fail(c, err)
			return
		}
		if len(mine) >= maxDevices {
			s.fail(c, errTooManyDevices)
			return
		}
		d = Device{ID: id, Account: v.Account.ID, Person: v.Person.ID, Ring: true, CreatedAt: now}
	case err != nil:
		s.fail(c, err)
		return
	case d.Person != v.Person.ID || d.Account != v.Account.ID:
		s.fail(c, &apiError{status: http.StatusConflict, code: codeDeviceTaken,
			message: "the device id belongs to someone else"})
		return
	case body.Platform != nil && (*body.Platform == PlatformAndroid) != (d.Platform == PlatformAndroid):
		// An entry's keys, secret and passkey are one app's: an iPhone's entry never becomes an Android phone's.
		s.fail(c, invalid("an android device stays android, and another device never becomes one"))
		return
	}
	if err := s.applyDevice(&d, body); err != nil {
		s.fail(c, err)
		return
	}
	keysSet, rotated, err := s.setKeys(&d, body.Keys, now)
	if err != nil {
		s.fail(c, err)
		return
	}
	// The relay's environments are Apple's; an Android device is always production (applyDevice).
	if (created || body.Env != nil) && d.Platform != PlatformAndroid && !s.serves(d.Env) {
		s.fail(c, errEnvUnsupported(d.Env, s.servedEnvs()))
		return
	}
	// An entry is its own passkey's: another app session of the person (an old phone) neither replaces its keys nor
	// takes its passkey over, unless the person steps up with a fresh passkey just now.
	owns := created || s.sessionOwns(v, d)
	fresh := now.Before(v.Session.StepUpUntil)
	if keysSet && !owns && !fresh {
		s.fail(c, errStepUpRequired)
		return
	}
	if cred := s.Credential(v); len(cred) > 0 && (owns || fresh) {
		d.CredentialID = cred
	}
	d.LastUsedAt = now
	var secret string
	if created {
		raw := make([]byte, secretBytes)
		_, _ = rand.Read(raw) // crypto/rand.Read never returns an error since Go 1.24
		secret = base64.RawURLEncoding.EncodeToString(raw)
		sum := sha256.Sum256([]byte(secret))
		d.SecretHash = sum[:]
	}
	if err := s.replaceHolders(c, d); err != nil {
		s.fail(c, err)
		return
	}
	if err := s.writeDevice(ctx, d, created); err != nil {
		s.fail(c, err)
		return
	}
	if keysSet {
		s.auditKeys(c, d, rotated)
		s.log.Info("notify: a device set its keys", zap.String("device", d.ID), zap.Bool("replaced", rotated))
	}
	if rotated {
		s.recheckConfirms(ctx, d.Account, d.Person)
	}
	if created {
		s.log.Info("notify: a device registered", zap.String("device", d.ID), zap.String("person", string(d.Person)),
			zap.String("platform", d.Platform))
		c.JSON(http.StatusCreated, gin.H{"device": deviceOut(d), "secret": secret})
		return
	}
	c.JSON(http.StatusOK, gin.H{"device": deviceOut(d)})
}

// writeDevice stores d: a new device takes one of its person's maxDevices places, which parallel registrations cannot
// overrun (the store's AddDevice); an existing one is replaced.
func (s *Service) writeDevice(ctx context.Context, d Device, created bool) error {
	if !created {
		return s.Store.PutDevice(ctx, d)
	}
	err := s.Store.AddDevice(ctx, d, maxDevices)
	switch {
	case errors.Is(err, ErrTooManyDevices):
		return errTooManyDevices
	case errors.Is(err, core.ErrConflict):
		return &apiError{status: http.StatusConflict, code: codeDeviceTaken,
			message: "the device id was registered meanwhile; try again"}
	}
	return err
}

// applyDevice writes the fields given into d and checks the result against the rules of a device.
func (s *Service) applyDevice(d *Device, b putDeviceBody) error {
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	set(&d.Platform, b.Platform)
	set(&d.Bundle, b.Bundle)
	set(&d.Env, b.Env)
	set(&d.VoIPToken, b.VoIPToken)
	set(&d.AlertToken, b.AlertToken)
	set(&d.FCMToken, b.FCMToken)
	set(&d.Name, b.Name)
	if b.Ring != nil {
		d.Ring = *b.Ring
	}
	if b.ConfirmFeatures != nil {
		d.ConfirmFeatures = knownConfirmFeatures(*b.ConfirmFeatures)
	}
	if l := b.Lang; l != nil {
		if *l != "" && (len(*l) > maxLangLen || !langPattern.MatchString(*l)) {
			return invalid("lang must be a BCP 47 language tag such as en, ru or pt-BR, at most 35 characters")
		}
		d.Lang = *l
	}
	if b.SealKey != nil {
		key, err := base64.StdEncoding.DecodeString(*b.SealKey)
		if err != nil || len(key) != SealKeySize {
			return invalid("seal_key must be standard base64 of 32 bytes")
		}
		d.SealKey = key
	}
	d.VoIPToken, d.AlertToken = strings.ToLower(d.VoIPToken), strings.ToLower(d.AlertToken)
	switch {
	case d.Platform != PlatformIOS && d.Platform != PlatformWatchOS && d.Platform != PlatformAndroid:
		return invalid("platform must be ios, watchos or android")
	case s.Config.Bundles[d.Platform] == "" || d.Bundle != s.Config.Bundles[d.Platform]:
		return invalid("bundle is not the app this hub serves on that platform")
	case d.Env != pushrelay.EnvProduction && d.Env != pushrelay.EnvSandbox:
		return invalid("env must be production or sandbox")
	case d.Platform == PlatformAndroid:
		return androidRules(*d)
	case d.FCMToken != "":
		return invalid("fcm_token is an android device's only")
	case !token(d.VoIPToken):
		return invalid("voip_token must be hex of 16 to 100 bytes")
	case d.AlertToken != "" && !token(d.AlertToken):
		return invalid("alert_token must be hex of 16 to 100 bytes")
	case len(d.SealKey) != SealKeySize:
		return invalid("seal_key must be standard base64 of 32 bytes")
	case d.Name != DeviceIPhone && d.Name != DeviceWatch:
		return invalid("name must be iPhone or Apple Watch")
	}
	return nil
}

// confirmFeatures are the confirmation features this hub knows (docs/PUSH.md, "confirm_features").
var confirmFeatures = []string{contract.ConfirmFeatureTrust, contract.ConfirmFeatureMint}

// knownConfirmFeatures are the features of list this hub knows, sorted, without repeats; nil when there are none. An
// app may list features of a newer hub: they are dropped, never refused.
func knownConfirmFeatures(list []string) []string {
	var out []string
	for _, f := range list {
		if slices.Contains(confirmFeatures, f) && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out
}

// androidRules are the rules of an Android device that differ from Apple's: no APNs token but an optional FCM token,
// production only, and its own name. The rest applyDevice checked.
func androidRules(d Device) error {
	switch {
	case d.Env != pushrelay.EnvProduction:
		return invalid("env must be production on android")
	case d.VoIPToken != "" || d.AlertToken != "":
		return invalid("an android device has no voip_token or alert_token")
	case d.FCMToken != "" && !pushrelay.ValidFCMToken(d.FCMToken):
		return invalid("fcm_token must be an FCM registration token: 16 to 1024 letters, digits, '_', '-' or ':'")
	case len(d.SealKey) != SealKeySize:
		return invalid("seal_key must be standard base64 of 32 bytes")
	case d.Name != DeviceAndroid:
		return invalid("name must be " + DeviceAndroid + " on android")
	}
	return nil
}

// token reports whether t is hex of minTokenBytes to maxTokenBytes bytes.
func token(t string) bool {
	b, err := hex.DecodeString(t)
	return err == nil && len(b) >= minTokenBytes && len(b) <= maxTokenBytes
}

// replaceHolders settles the other devices of the hub that hold one of d's tokens (a token belongs to one install of
// the app). A device of d's own person is d's reinstall: it is deleted. On another person's device only the token is
// cleared (SR1-08): a token someone else has seen never deletes a stranger's device, and the latest registration of an
// install is the one that gets its pushes.
func (s *Service) replaceHolders(c *gin.Context, d Device) error {
	ctx := c.Request.Context()
	tokens, find, clearOn := []string{d.VoIPToken, d.AlertToken}, s.Store.DevicesWithToken, s.Store.ClearToken
	if d.Platform == PlatformAndroid {
		// An FCM token is matched against FCM tokens only: an APNs token in hex is a valid FCM token too.
		tokens, find, clearOn = []string{d.FCMToken}, s.Store.DevicesWithFCMToken, s.Store.ClearFCMToken
	}
	for _, t := range tokens {
		if t == "" {
			continue
		}
		holders, err := find(ctx, t)
		if err != nil {
			return err
		}
		for _, h := range holders {
			switch {
			case h.ID == d.ID:
				continue
			case h.Person == d.Person && h.Account == d.Account:
				if err := s.Store.DeleteDevice(ctx, h.ID); err != nil && !errors.Is(err, core.ErrNotFound) {
					return err
				}
				s.log.Info("notify: a device was replaced by another of its person with its token",
					zap.String("device", h.ID), zap.String("by", d.ID))
			default:
				if err := clearOn(ctx, h.ID, t); err != nil {
					return err
				}
				s.log.Warn("notify: another person's device registered a token a device held; the token was cleared "+
					"on the older device", zap.String("device", h.ID), zap.String("person", string(h.Person)),
					zap.String("by", d.ID), zap.String("by_person", string(d.Person)))
			}
		}
	}
	return nil
}

// mine is the viewer's device id, or errNotFound.
func (s *Service) mine(c *gin.Context) (Device, error) {
	v := viewer(c)
	d, err := s.Store.GetDevice(c.Request.Context(), c.Param("device"))
	if errors.Is(err, core.ErrNotFound) || err == nil && (d.Person != v.Person.ID || d.Account != v.Account.ID) {
		return Device{}, errNotFound
	}
	return d, err
}

// listDevices is GET /api/me/devices: the viewer's own devices on this hub.
func (s *Service) listDevices(c *gin.Context) {
	out, err := s.devicesOf(c, viewer(c))
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"devices": out})
}

func (s *Service) devicesOf(c *gin.Context, v core.Viewer) ([]deviceJSON, error) {
	list, err := s.Store.ListDevices(c.Request.Context(), v.Person.ID)
	if err != nil {
		return nil, err
	}
	out := []deviceJSON{}
	for _, d := range list {
		if d.Account == v.Account.ID {
			out = append(out, deviceOut(d))
		}
	}
	return out, nil
}

// patchDevice is PATCH /api/me/devices/{device} {"ring": bool}.
func (s *Service) patchDevice(c *gin.Context) {
	var body struct {
		Ring *bool `json:"ring"`
	}
	if err := decodeBody(c, &body, maxBody); err != nil {
		s.fail(c, err)
		return
	}
	if body.Ring == nil {
		s.fail(c, invalid("ring is required"))
		return
	}
	d, err := s.mine(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	d.Ring = *body.Ring
	if err := s.Store.PutDevice(c.Request.Context(), d); err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"device": deviceOut(d)})
}

// deleteDevice is DELETE /api/me/devices/{device}.
func (s *Service) deleteDevice(c *gin.Context) {
	d, err := s.mine(c)
	if err == nil {
		err = s.Store.DeleteDevice(c.Request.Context(), d.ID)
	}
	if errors.Is(err, core.ErrNotFound) {
		err = errNotFound
	}
	if err != nil {
		s.fail(c, err)
		return
	}
	s.log.Info("notify: a device was deleted by its person", zap.String("device", d.ID))
	if d.Keys != nil {
		s.recheckConfirms(c.Request.Context(), d.Account, d.Person)
	}
	c.Status(http.StatusNoContent)
}

// testDevice is POST /api/me/devices/{device}/test {"kind": "call"|"alert"}: the hub's own test push to that device,
// at most limitTests per person in ten minutes.
func (s *Service) testDevice(c *gin.Context) {
	if !s.Config.On() {
		s.fail(c, errPushOff)
		return
	}
	var body struct {
		Kind string `json:"kind"`
	}
	if err := decodeBody(c, &body, maxBody); err != nil {
		s.fail(c, err)
		return
	}
	if body.Kind != contract.NotifyCall && body.Kind != contract.NotifyAlert {
		s.fail(c, invalid("kind must be call or alert"))
		return
	}
	d, err := s.mine(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	if body.Kind == contract.NotifyAlert && d.alertToken() == "" {
		s.fail(c, invalid("the device takes no alerts"))
		return
	}
	if body.Kind == contract.NotifyCall && d.Platform == PlatformAndroid && d.callToken() == "" {
		s.fail(c, invalid("the device takes no calls"))
		return
	}
	now := s.now()
	if ok, wait := s.tests.allow(now, []string{string(d.Person)}, []int{limitTests}); !ok {
		s.fail(c, &apiError{status: http.StatusTooManyRequests, code: codeRateLimited,
			message: "too many test pushes; try again later", wait: wait})
		return
	}
	id := core.NewID("ntf")
	it := Item{ID: id, ItemID: id, Account: d.Account, Person: d.Person, Kind: body.Kind, Test: true, Device: d.ID,
		RingFor: testRing, CreatedAt: now, TakenAt: now, ExpiresAt: now.Add(testLife), State: StatePending,
		NextAt: now, ForgetAt: now.Add(forgetAfter)}
	if err := s.Store.InsertItem(c.Request.Context(), it); err != nil {
		s.fail(c, err)
		return
	}
	kick(s.wake)
	c.JSON(http.StatusAccepted, gin.H{"id": id})
}

// tokensBody is POST …/devices/{device}/tokens: each optional; "" clears the alert token, and an Android device's FCM
// token.
type tokensBody struct {
	VoIPToken  *string `json:"voip_token"`
	AlertToken *string `json:"alert_token"`
	FCMToken   *string `json:"fcm_token"`
}

// deviceTokens is the device's own token update with its secret (docs/PUSH.md, "The device's own updates").
func (s *Service) deviceTokens(c *gin.Context) {
	if !s.allowPublic(c, true) {
		return
	}
	d, err := s.byDeviceSecret(c)
	if err != nil {
		s.failPublic(c, err)
		return
	}
	var body tokensBody
	if err := decodeBody(c, &body, maxPublicBody); err != nil {
		s.fail(c, err)
		return
	}
	if d.Platform == PlatformAndroid && (body.VoIPToken != nil && *body.VoIPToken != "" ||
		body.AlertToken != nil && *body.AlertToken != "") {
		s.fail(c, invalid("an android device has no voip_token or alert_token"))
		return
	}
	if d.Platform == PlatformAndroid { // an empty one is none
		body.VoIPToken, body.AlertToken = nil, nil
	}
	if body.FCMToken != nil {
		t := *body.FCMToken
		switch {
		case d.Platform != PlatformAndroid && t != "":
			s.fail(c, invalid("fcm_token is an android device's only"))
			return
		case t != "" && !pushrelay.ValidFCMToken(t):
			s.fail(c, invalid("fcm_token must be an FCM registration token: 16 to 1024 letters, digits, '_', '-' or ':'"))
			return
		}
		d.FCMToken = t
	}
	if body.VoIPToken != nil {
		if !token(strings.ToLower(*body.VoIPToken)) {
			s.fail(c, invalid("voip_token must be hex of 16 to 100 bytes"))
			return
		}
		d.VoIPToken = strings.ToLower(*body.VoIPToken)
	}
	if body.AlertToken != nil {
		t := strings.ToLower(*body.AlertToken)
		if t != "" && !token(t) {
			s.fail(c, invalid("alert_token must be hex of 16 to 100 bytes"))
			return
		}
		d.AlertToken = t
	}
	d.LastUsedAt = s.now()
	if err := s.replaceHolders(c, d); err != nil {
		s.fail(c, err)
		return
	}
	if err := s.Store.PutDevice(c.Request.Context(), d); err != nil {
		s.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// deviceGone is the device's own DELETE with its secret.
func (s *Service) deviceGone(c *gin.Context) {
	if !s.allowPublic(c, true) {
		return
	}
	d, err := s.byDeviceSecret(c)
	if err == nil {
		err = s.Store.DeleteDevice(c.Request.Context(), d.ID)
		if errors.Is(err, core.ErrNotFound) {
			err = errNoCall
		}
	}
	if err != nil {
		s.failPublic(c, err)
		return
	}
	s.log.Info("notify: a device deleted itself", zap.String("device", d.ID))
	if d.Keys != nil {
		s.recheckConfirms(c.Request.Context(), d.Account, d.Person)
	}
	c.Status(http.StatusNoContent)
}

// byDeviceSecret is the device of the route whose secret the Authorization header holds, or errNoCall: an unknown
// device and a wrong secret are the same.
func (s *Service) byDeviceSecret(c *gin.Context) (Device, error) {
	scheme, secret, _ := strings.Cut(c.GetHeader("Authorization"), " ")
	sum := sha256.Sum256([]byte(strings.TrimSpace(secret)))
	id := c.Param("device")
	if !devicePattern.MatchString(id) {
		return Device{}, errNoCall
	}
	d, err := s.Store.GetDevice(c.Request.Context(), id)
	if errors.Is(err, core.ErrNotFound) {
		return Device{}, errNoCall
	}
	if err != nil {
		return Device{}, err
	}
	ok := subtle.ConstantTimeCompare(d.SecretHash, sum[:]) == 1
	if !ok || !strings.EqualFold(scheme, deviceScheme) || secret == "" {
		return Device{}, errNoCall
	}
	return d, nil
}

// callToken is the token device d rings by: an Apple device's VoIP token, an Android device's FCM token; "" for none.
func (d Device) callToken() string {
	if d.Platform == PlatformAndroid {
		return d.FCMToken
	}
	return d.VoIPToken
}

// alertToken is the token device d takes alerts and confirmations by: an Apple device's alert token, an Android
// device's FCM token; "" for none.
func (d Device) alertToken() string {
	if d.Platform == PlatformAndroid {
		return d.FCMToken
	}
	return d.AlertToken
}
