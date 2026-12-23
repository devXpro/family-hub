//go:build integration

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// device is a simulated iPhone's keys, kept in the person's file: the push seal key, the device signing and agreement
// keys it registers, and its local bundle key (never registered), as the app has them.
type device struct {
	ID     string `json:"id"`
	Seal   []byte `json:"seal"`
	Sign   []byte `json:"sign"`   // the P-256 scalar
	Agree  []byte `json:"agree"`  // the ECDH private key
	Bundle []byte `json:"bundle"` // the P-256 scalar of the bundle key
	Secret string `json:"secret"`
}

func scalarKey(d []byte) (*ecdsa.PrivateKey, error) {
	return ecdsa.ParseRawPrivateKey(elliptic.P256(), d)
}

func scalarOf(k *ecdsa.PrivateKey) []byte {
	b, err := k.Bytes()
	if err != nil {
		panic(err)
	}
	return b
}

func (d *device) keys() (sign *ecdsa.PrivateKey, agree *ecdh.PrivateKey, bundle *ecdsa.PrivateKey, err error) {
	if sign, err = scalarKey(d.Sign); err != nil {
		return nil, nil, nil, err
	}
	if agree, err = ecdh.P256().NewPrivateKey(d.Agree); err != nil {
		return nil, nil, nil, err
	}
	bundle, err = scalarKey(d.Bundle)
	return sign, agree, bundle, err
}

func cmdPhone(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("phone register|pushes|confirm|add-login|form")
	}
	sub := args[0]
	fs := flag.NewFlagSet("phone "+sub, flag.ContinueOnError)
	dir := dirFlag(fs)
	as := fs.String("as", "", "the person whose phone it is")
	wait := fs.Duration("wait", 0, "pushes: wait this long for one that matches")
	kind := fs.String("kind", "", "pushes: only this kind (alert, call, confirm)")
	module := fs.String("module", "", "pushes: only this module's; add-login, form: the module")
	id := fs.String("id", "", "confirm: the item's id")
	code := fs.String("code", "", "confirm: the code the person typed (a trust confirmation)")
	deny := fs.Bool("deny", false, "confirm: deny instead of approve")
	site := fs.String("site", "", "add-login: the website")
	alias := fs.String("alias", "", "add-login: the short name")
	login := fs.String("login", "", "add-login: the username")
	passFile := fs.String("password-file", "", "add-login: a file that holds the password")
	form := fs.String("form", "", "form: the form id")
	values := fs.String("values", "{}", "form: the values as a JSON object")
	lang := fs.String("lang", "", "register: the app's language (the device's lang), e.g. ru")
	if err := parse(fs, args[1:]); err != nil {
		return err
	}
	s, err := loadState(*dir)
	if err != nil {
		return err
	}
	p, err := s.loadPerson(*as)
	if err != nil {
		return err
	}
	hc, err := s.client(time.Minute)
	if err != nil {
		return err
	}
	switch sub {
	case "register":
		return s.registerPhone(ctx, hc, p, *lang)
	case "pushes":
		return s.showPushes(ctx, p, *kind, *module, *wait)
	case "confirm":
		return s.answerConfirm(ctx, hc, p, *id, *code, *deny)
	case "add-login":
		pw, err := os.ReadFile(*passFile) //nolint:gosec // G304: the caller's own file
		if err != nil {
			return err
		}
		return s.addLogin(ctx, hc, p, *module, *site, *alias, *login, strings.TrimRight(string(pw), "\r\n"))
	case "form":
		var v map[string]string
		if err := json.Unmarshal([]byte(*values), &v); err != nil {
			return fmt.Errorf("-values: %w", err)
		}
		return s.postForm(ctx, hc, p, *module, *form, v, "")
	}
	return fmt.Errorf("unknown phone command %q", sub)
}

// registerPhone registers the person's iPhone as the app does: a seal key for its pushes, its signing and agreement
// keys with their proof, and then the trust feature, so pairings reach it.
func (s *state) registerPhone(ctx context.Context, hc *http.Client, p *person, lang string) error {
	if p.Device == nil {
		seal := make([]byte, 32)
		_, _ = rand.Read(seal)
		sign, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
		agree, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		bundle, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
		p.Device = &device{ID: "d" + p.Name + "-iPhone-e2e-0001", Seal: seal, Sign: scalarOf(sign), Agree: agree.Bytes(),
			Bundle: scalarOf(bundle)}
	}
	d := p.Device
	sign, agree, _, err := d.keys()
	if err != nil {
		return err
	}
	signPub, agreePub := confirm.PublicKey(sign), agree.PublicKey().Bytes()
	proof, err := confirm.Sign(sign, confirm.KeysStatement(s.Hub, d.ID, signPub, agreePub))
	if err != nil {
		return err
	}
	voip, alert := make([]byte, 32), make([]byte, 32)
	_, _ = rand.Read(voip)
	_, _ = rand.Read(alert)
	body := map[string]any{"platform": "ios", "bundle": appBundle, "env": pushrelay.EnvProduction,
		"voip_token": hex.EncodeToString(voip), "alert_token": hex.EncodeToString(alert),
		"seal_key": base64.StdEncoding.EncodeToString(d.Seal), "name": "iPhone",
		"keys": map[string]string{"sign": confirm.Encode(signPub), "agree": confirm.Encode(agreePub),
			"proof": confirm.Encode(proof)}}
	if lang != "" {
		body["lang"] = lang // the app's language, as the app sends it: the hub's own alerts come in it
	}
	b, _ := json.Marshal(body)
	status, raw, err := s.call(ctx, hc, p, http.MethodPut, "/api/me/devices/"+d.ID, b)
	if err != nil || (status != http.StatusCreated && status != http.StatusOK) {
		return failed("register the device", status, raw, err)
	}
	var reg struct {
		Secret string `json:"secret"`
	}
	_ = json.Unmarshal(raw, &reg)
	if reg.Secret != "" {
		d.Secret = reg.Secret
	}
	status, raw, err = s.call(ctx, hc, p, http.MethodPut, "/api/me/devices/"+d.ID,
		[]byte(`{"confirm_features":["trust"]}`))
	if err != nil || status != http.StatusOK {
		return failed("the device's trust feature", status, raw, err)
	}
	if err := p.save(); err != nil {
		return err
	}
	fmt.Printf("%s's iPhone %s registered (signing key %s)\n", p.Name, d.ID, confirm.Fingerprint(signPub))
	return nil
}

// push is one push the relay kept, opened with the person's seal key.
type push struct {
	At    time.Time
	Topic string
	Plain notify.Plain
	// Collapse is the push's apns-collapse-id; Level its outer interruption level ("passive" for a quiet hub alert).
	Collapse, Level string
}

// pushesOf opens every push the relay kept for the person's phone.
func (s *state) pushesOf(p *person) ([]push, error) {
	if p.Device == nil {
		return nil, errors.New("the person has no phone: phone register first")
	}
	f, err := os.Open(s.path("relay", "pushes.jsonl")) //nolint:gosec // G703: the tool's own state directory
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []push
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var line struct {
			At time.Time `json:"at"`
			pushrelay.SendRequest
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		var outer struct {
			R   string `json:"r"`
			S   string `json:"s"`
			APS struct {
				Level string `json:"interruption-level"`
			} `json:"aps"`
		}
		if json.Unmarshal(line.Payload, &outer) != nil || outer.R != p.Device.ID {
			continue
		}
		topic := strings.TrimSuffix(line.Topic, ".voip")
		padded, err := notify.Open(p.Device.Seal, notify.AAD(topic, p.Device.ID), outer.S)
		if err != nil {
			continue
		}
		var pl notify.Plain
		if json.Unmarshal(bytes.TrimRight(padded, "\x00"), &pl) != nil {
			continue
		}
		out = append(out, push{At: line.At, Topic: line.Topic, Plain: pl, Collapse: line.CollapseID, Level: outer.APS.Level})
	}
	return out, sc.Err()
}

// showPushes prints the person's pushes as JSON lines, without their capabilities.
func (s *state) showPushes(ctx context.Context, p *person, kind, module string, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		all, err := s.pushesOf(p)
		if err != nil {
			return err
		}
		var match []push
		for _, ps := range all {
			if (kind == "" || ps.Plain.Kind == kind) && (module == "" || ps.Plain.Module == module) {
				match = append(match, ps)
			}
		}
		if len(match) > 0 || !time.Now().Before(deadline) {
			for _, ps := range match {
				b, _ := json.Marshal(map[string]any{"at": ps.At, "kind": ps.Plain.Kind, "id": ps.Plain.ID,
					"module": ps.Plain.Module, "title": ps.Plain.Title, "body": ps.Plain.Body, "live": ps.Plain.Live,
					"code": ps.Plain.Code, "urgent": ps.Plain.Urgent, "cap": ps.Plain.Cap != "",
					"collapse_id": ps.Collapse, "level": ps.Level})
				fmt.Println(string(b))
			}
			if len(match) == 0 && wait > 0 {
				return errors.New("no push matched")
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// answerConfirm is the person's Face ID on a confirmation: the phone fetches the item with its capability, and for
// a trust confirmation checks the receiver's key against the code the person typed; for a login it opens the bundle,
// checks expect and the receiver's key statement, and seals the values to the receiver; then it signs the decision.
func (s *state) answerConfirm(ctx context.Context, hc *http.Client, p *person, id, code string, deny bool) error {
	all, err := s.pushesOf(p)
	if err != nil {
		return err
	}
	var pl *notify.Plain
	for i := range all {
		if all[i].Plain.ID == id && all[i].Plain.Kind == contract.NotifyConfirm {
			pl = &all[i].Plain
		}
	}
	if pl == nil {
		return fmt.Errorf("no confirmation %s reached the phone", id)
	}
	path := notify.PublicPrefix + "/confirms/" + url.PathEscape(pl.ID)
	status, raw, err := s.callOnce(ctx, hc, nil, http.MethodGet, path+"?cap="+url.QueryEscape(pl.Cap), nil)
	if err != nil || status != http.StatusOK {
		return failed("fetch the confirmation", status, raw, err)
	}
	var doc struct {
		State  string              `json:"state"`
		Hub    string              `json:"hub"`
		Module string              `json:"module"`
		Item   contract.OutboxItem `json:"item"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	if doc.State != "open" {
		return fmt.Errorf("the confirmation is %s", doc.State)
	}
	if err := confirm.CheckItem(doc.Item); err != nil {
		return fmt.Errorf("the item breaks the contract: %w", err)
	}
	sign, agree, bundleKey, err := p.Device.keys()
	if err != nil {
		return err
	}
	item, decision, envelope := doc.Item, contract.ResultApproved, ""
	switch {
	case deny:
		decision = contract.ResultDenied
	case item.Trust != nil:
		key, err := confirm.DecodeKey(item.Trust.Identity)
		if err != nil {
			return err
		}
		if normCode(confirm.Fingerprint(key)) != normCode(code) {
			return errors.New("the receiver's key does not match the code the person typed: denied by the phone")
		}
	case item.Bundle != nil:
		opened, err := confirm.OpenBundle(agree, confirm.PublicKey(bundleKey), item.Bundle.Value, doc.Hub, doc.Module,
			item.Account, item.Person, item.Bundle.Form)
		if err != nil {
			return fmt.Errorf("the bundle does not open: %w", err)
		}
		if !confirm.CheckExpect(opened, item.Bundle.Expect) {
			return errors.New("the bundle's bound values are not what the confirmation expects")
		}
		if item.Bundle.Receiver == nil {
			return errors.New("the confirmation names no receiver")
		}
		_, rkey, err := confirm.CheckReceiverKey(doc.Hub, doc.Module, *item.Bundle.Receiver, time.Now())
		if err != nil {
			return fmt.Errorf("the receiver's key statement: %w", err)
		}
		envelope, err = confirm.SealEnvelope(sign, rkey, confirm.Envelope{V: 1, Confirm: item.ID,
			Request: confirm.Encode(confirm.RequestHash(doc.Hub, doc.Module, item)), Context: item.Bundle.Context,
			Values: opened.Values, Bound: opened.Bound, ApprovedAt: time.Now().UnixMilli()}, doc.Hub, doc.Module,
			item.Bundle.Receiver.ID)
		if err != nil {
			return err
		}
	}
	signPub := confirm.PublicKey(sign)
	d := confirm.Decision{Request: confirm.RequestHash(doc.Hub, doc.Module, item), Decision: decision,
		DeviceKey: confirm.KID(signPub), DecidedAt: time.Now().UnixMilli(), Envelope: envelope}
	sig, err := confirm.Sign(sign, d.Statement())
	if err != nil {
		return err
	}
	body := map[string]any{"cap": pl.Cap, "device": p.Device.ID, "decision": decision, "decided_at": d.DecidedAt,
		"device_key": d.DeviceKey, "sig": confirm.Encode(sig)}
	if envelope != "" {
		body["envelope"] = envelope
	}
	b, _ := json.Marshal(body)
	status, raw, err = s.callOnce(ctx, hc, nil, http.MethodPost, path+"/answer", b)
	if err != nil || status != http.StatusNoContent {
		return failed("answer", status, raw, err)
	}
	what := "login"
	if item.Trust != nil {
		what = "pairing of " + item.Trust.Name
	}
	fmt.Printf("%s %s (%s)\n", decision, item.ID, what)
	// What the phone showed: the title and the detail lines (no values: those are sealed in the bundle).
	fmt.Printf("  shown: %s | %s\n", item.Title, strings.Join(item.Lines, " | "))
	return nil
}

func normCode(c string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "", " ", "").Replace(c))
}

// addLogin adds a login through the module's add form as the app does: the username and the password sealed to the
// phone's own agreement key with its local bundle key, the site and the short name bound in.
func (s *state) addLogin(ctx context.Context, hc *http.Client, p *person, module, site, alias, login, password string) error {
	if p.Device == nil {
		return errors.New("the person has no phone: phone register first")
	}
	_, agree, bundleKey, err := p.Device.keys()
	if err != nil {
		return err
	}
	values := map[string]string{"site": site, "alias": alias, "hint": ""}
	bound := map[string]string{"site": site}
	if alias != "" {
		bound["alias"] = alias
	}
	b, err := confirm.SealBundle(bundleKey, agree.PublicKey().Bytes(), confirm.Bundle{V: confirm.BundleVersion,
		Values: map[string]string{"login": login, "password": password}, Bound: bound}, s.Hub, module, p.Account, p.ID, "add")
	if err != nil {
		return err
	}
	return s.postForm(ctx, hc, p, module, "add", values, b)
}

// postForm sends a module's form as the app does.
func (s *state) postForm(ctx context.Context, hc *http.Client, p *person, module, form string, values map[string]string,
	bundle string) error {
	body := map[string]any{"section": "", "row": "", "action": form, "values": values}
	if bundle != "" {
		body["bundle"] = bundle
	}
	b, _ := json.Marshal(body)
	status, raw, err := s.call(ctx, hc, p, http.MethodPost, "/api/account/modules/"+module+"/forms/"+form+"?lang=en", b)
	if err != nil || status != http.StatusOK {
		return failed("the form "+form, status, raw, err)
	}
	res, err := contract.ParseTabActionResult(raw)
	if err != nil {
		return err
	}
	fmt.Printf("form %s sent: %q\n", form, res.Toast)
	return nil
}
