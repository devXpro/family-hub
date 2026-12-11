package confirm

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/devXpro/family-hub/pkg/contract"
)

var (
	reCode     = regexp.MustCompile(`^[A-Z0-9]{4,8}$`)
	reName     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	reReceiver = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)
)

// CheckItem reports the first rule of a confirmation (an OutboxItem of kind contract.NotifyConfirm) that it breaks,
// beyond the rules every item follows (id, acc, person, kind declared, created_at): the texts are clean as written,
// the code, requires and the expiry, and the shape of a re-seal request. The error names fields, never their values.
// It does not verify the receiver's key signature: the phone does (CheckReceiverKey), and refuses a bad one.
func CheckItem(it contract.OutboxItem) error {
	if it.Kind != contract.NotifyConfirm {
		return fmt.Errorf("kind is not %q", contract.NotifyConfirm)
	}
	if err := cleanText("title", it.Title, 1, contract.ItemMaxTitle); err != nil {
		return err
	}
	if len(it.Lines) > contract.ConfirmMaxLines {
		return fmt.Errorf("lines has more than %d lines", contract.ConfirmMaxLines)
	}
	for i, l := range it.Lines {
		if err := cleanText(fmt.Sprintf("lines[%d]", i), l, 1, contract.ConfirmMaxLine); err != nil {
			return err
		}
	}
	switch {
	case it.Subtitle != "" || it.Body != "" || it.Speech != "" || it.URL != "" || it.Urgent || it.RingFor != 0:
		return fmt.Errorf("a confirmation has no subtitle, body, speech, url, urgent or ring_for")
	case !reCode.MatchString(it.Code):
		return fmt.Errorf("code must match %s", reCode)
	case it.Requires != contract.RequiresDevice && it.Requires != contract.RequiresAny:
		return fmt.Errorf("requires must be %q or %q", contract.RequiresDevice, contract.RequiresAny)
	}
	created, err := time.Parse(time.RFC3339, it.CreatedAt)
	if err != nil {
		return fmt.Errorf("created_at is not RFC 3339")
	}
	expires, err := time.Parse(time.RFC3339, it.ExpiresAt)
	if err != nil {
		return fmt.Errorf("expires_at is required and must be RFC 3339")
	}
	if life := expires.Sub(created); life < contract.ConfirmLifeMin*time.Second || life > contract.ConfirmLifeMax*time.Second {
		return fmt.Errorf("expires_at must be %d to %d seconds after created_at", contract.ConfirmLifeMin,
			contract.ConfirmLifeMax)
	}
	if it.Reseal != nil {
		if it.Requires != contract.RequiresDevice {
			return fmt.Errorf("a re-seal request requires %q", contract.RequiresDevice)
		}
		if err := checkReseal(*it.Reseal); err != nil {
			return err
		}
	}
	return nil
}

// ResealKID is the key id of the device key that every value of a re-seal request is sealed to (CheckItem made sure
// there is one): the hub pushes the confirmation only to the device that holds it.
func ResealKID(r contract.ConfirmReseal) string {
	if len(r.Values) == 0 {
		return ""
	}
	kid, _, err := ParseDeviceValue(r.Values[0].Value)
	if err != nil {
		return ""
	}
	return kid
}

func checkReseal(r contract.ConfirmReseal) error {
	if len(r.Values) == 0 || len(r.Values) > contract.ConfirmMaxValues {
		return fmt.Errorf("reseal.values must hold 1 to %d values", contract.ConfirmMaxValues)
	}
	names := make(map[string]bool, len(r.Values))
	kid := ""
	for i, v := range r.Values {
		field := fmt.Sprintf("reseal.values[%d]", i)
		switch {
		case !reName.MatchString(v.Name):
			return fmt.Errorf("%s.name must match %s", field, reName)
		case names[v.Name]:
			return fmt.Errorf("%s.name appears more than once", field)
		case !ValidField(v.Field):
			return fmt.Errorf("%s.field must be setup/<key> or form/<form>/<key>", field)
		}
		names[v.Name] = true
		k, _, err := ParseDeviceValue(v.Value)
		switch {
		case err != nil:
			return fmt.Errorf("%s.value is not a device-sealed value", field)
		case kid != "" && k != kid:
			return fmt.Errorf("%s.value is sealed to another device key than the first value", field)
		}
		kid = k
	}
	if len(r.Context) > contract.ConfirmMaxContext || strings.IndexFunc(r.Context, func(c rune) bool {
		return c < 0x20 || c > 0x7e
	}) >= 0 {
		return fmt.Errorf("reseal.context must be at most %d bytes of printable ASCII", contract.ConfirmMaxContext)
	}
	rc := r.Receiver
	if !reReceiver.MatchString(rc.ID) {
		return fmt.Errorf("reseal.receiver.id must match %s", reReceiver)
	}
	if err := cleanText("reseal.receiver.name", rc.Name, 1, contract.ConfirmMaxReceiverName); err != nil {
		return err
	}
	identity, err := DecodeKey(rc.Identity)
	if err != nil {
		return fmt.Errorf("reseal.receiver.identity is not a P-256 public key")
	}
	key, err := DecodeKey(rc.Key)
	if err != nil {
		return fmt.Errorf("reseal.receiver.key is not a P-256 public key")
	}
	if string(identity) == string(key) {
		return fmt.Errorf("reseal.receiver.key must differ from its identity")
	}
	if rc.KeyExp <= 0 {
		return fmt.Errorf("reseal.receiver.key_exp is required")
	}
	if sig, err := Decode(rc.KeySig); err != nil || len(sig) != SigLen {
		return fmt.Errorf("reseal.receiver.key_sig must be a 64-byte signature")
	}
	return nil
}

// cleanText checks that s is valid UTF-8 of minRunes..maxRunes characters, not blank, and holds no control character
// (Cc), no line or paragraph separator and no format character (Cf) but the zero-width joiner and non-joiner. The hub
// refuses such a text in a confirmation rather than cleaning it, since the phone signs the text as written.
func cleanText(field, s string, minRunes, maxRunes int) error {
	n := utf8.RuneCountInString(s)
	if !utf8.ValidString(s) || n < minRunes || n > maxRunes || minRunes > 0 && strings.TrimSpace(s) == "" {
		return fmt.Errorf("%s must be %d to %d characters", field, minRunes, maxRunes)
	}
	if strings.IndexFunc(s, func(r rune) bool {
		return r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Cc, r) ||
			unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d'
	}) >= 0 {
		return fmt.Errorf("%s holds a control, format or line separator character", field)
	}
	return nil
}
