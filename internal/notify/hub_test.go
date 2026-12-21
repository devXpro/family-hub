package notify

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// hubItem is the item SendHubAlert queued for person p under key.
func (e *env) hubItem(key string, p core.PersonID) Item {
	e.t.Helper()
	return e.st.byItemID(e.t, "", "hub|"+key+"|"+string(p))
}

// TestHubAlert: a hub alert reaches every device of each person that takes alerts, names no module, keeps the texts
// out of the logs, and reports a result to nobody.
func TestHubAlert(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	watch := e.alertWatch("dAlice-Watch-0000001", alice)
	e.device("dBella-iPhone-000001", bella, false)
	require.NoError(t, e.svc.SendHubAlert(ctx, HubAlert{Account: accA, People: []core.PersonID{alice, bella},
		Key: "tunnel|f-0123456789abcdef|1|down", Title: "Home tunnel is down", Body: "Since 20:15 UTC.",
		TTL: 6 * time.Hour}))

	a := e.hubItem("tunnel|f-0123456789abcdef|1|down", alice)
	assert.True(t, a.Hub)
	assert.Empty(t, a.Module)
	assert.Equal(t, contract.NotifyAlert, a.Kind)
	assert.Equal(t, e.clk.now().Add(6*time.Hour), a.ExpiresAt)
	it := e.deliver(a.ID)
	assert.Equal(t, contract.ResultDelivered, result(t, it))
	assert.False(t, it.ResultPending, "a hub alert reports to no module")
	assert.Empty(t, it.Title+it.Body, "the texts are forgotten once done")
	e.deliver(e.hubItem("tunnel|f-0123456789abcdef|1|down", bella).ID)

	pushes := e.relay.pushes()
	require.Len(t, pushes, 3, "Alice's phone and watch, Bella's phone")
	tokens := map[string]bool{}
	for _, req := range pushes {
		tokens[req.Token] = true
		p, outer := e.open(req)
		assert.Empty(t, p.Module+p.ModuleName, "no module: the app names the hub")
		assert.Equal(t, "alert", p.Kind)
		assert.Equal(t, "Home tunnel is down", p.Title)
		assert.Equal(t, "Since 20:15 UTC.", p.Body)
		apsOf := outer["aps"].(map[string]any)
		assert.Equal(t, "default", apsOf["sound"])
		assert.Equal(t, "active", apsOf["interruption-level"])
	}
	assert.True(t, tokens[phone.AlertToken] && tokens[watch.AlertToken])

	e.svc.sendResults(ctx, "")
	assert.Empty(t, e.mods.gotResults())
	for _, l := range e.logs.All() {
		assert.NotContains(t, l.Message, "Home tunnel")
		for _, v := range l.ContextMap() {
			s, _ := v.(string)
			assert.NotContains(t, s, "Home tunnel")
			assert.NotContains(t, s, "20:15")
		}
	}
}

// TestHubAlertOnce: the same key is queued once per person, so a sender that sends it again (after a restart) sends
// nothing twice.
func TestHubAlertOnce(t *testing.T) {
	e := newEnv(t)
	e.device("dAlice-iPhone-000001", alice, false)
	al := HubAlert{Account: accA, People: []core.PersonID{alice}, Key: "tunnel|hub|1|down", Title: "Down"}
	require.NoError(t, e.svc.SendHubAlert(ctx, al))
	require.NoError(t, e.svc.SendHubAlert(ctx, al))
	n := 0
	for _, it := range e.st.items {
		if it.Hub {
			n++
		}
	}
	assert.Equal(t, 1, n)
}

// TestHubAlertQuiet: a quiet hub alert comes without a sound, and its sealed payload is the same as a loud one's.
func TestHubAlertQuiet(t *testing.T) {
	e := newEnv(t)
	e.device("dAlice-iPhone-000001", alice, false)
	require.NoError(t, e.svc.SendHubAlert(ctx, HubAlert{Account: accA, People: []core.PersonID{alice},
		Key: "tunnel|hub|1|restored", Title: "Home tunnel is back", Quiet: true}))
	it := e.deliver(e.hubItem("tunnel|hub|1|restored", alice).ID)
	assert.Equal(t, contract.ResultDelivered, result(t, it))
	pushes := e.relay.pushes()
	require.Len(t, pushes, 1)
	p, outer := e.open(pushes[0])
	assert.Equal(t, "Home tunnel is back", p.Title)
	apsOf := outer["aps"].(map[string]any)
	_, sound := apsOf["sound"]
	assert.False(t, sound, "no sound")
	assert.Equal(t, "passive", apsOf["interruption-level"])
	assert.NotContains(t, string(pushes[0].Payload), "quiet", "the flag is the hub's own, never in a payload")
}

// TestHubAlertRefusals: a person who left, was disabled or belongs to another account gets nothing; an expired alert
// goes nowhere; an alert that breaks an item's rules is refused; with pushes off nothing is queued.
func TestHubAlertRefusals(t *testing.T) {
	e := newEnv(t)
	e.device("dDana-iPhone-0000001", dana, false)
	e.device("dBella-iPhone-000001", bella, false)
	require.NoError(t, e.svc.SendHubAlert(ctx, HubAlert{Account: accA, People: []core.PersonID{dana, bella},
		Key: "k1", Title: "Down"}))
	it := e.deliver(e.hubItem("k1", dana).ID)
	assert.Equal(t, "refused/person", result(t, it), "Dana is of account B")

	disabled := e.clk.now().Add(-time.Minute)
	b := e.hub.people[bella]
	b.DisabledAt = &disabled
	e.hub.people[bella] = b
	it = e.deliver(e.hubItem("k1", bella).ID)
	assert.Equal(t, "refused/person", result(t, it), "Bella is disabled")

	e.device("dAlice-iPhone-000001", alice, false)
	require.NoError(t, e.svc.SendHubAlert(ctx, HubAlert{Account: accA, People: []core.PersonID{alice}, Key: "k2",
		Title: "Down", TTL: time.Minute}))
	e.clk.add(2 * time.Minute)
	it = e.deliver(e.hubItem("k2", alice).ID)
	assert.Equal(t, contract.ResultExpired, result(t, it))
	assert.Empty(t, e.relay.pushes())

	for name, al := range map[string]HubAlert{
		"no key":       {Account: accA, People: []core.PersonID{alice}, Title: "Down"},
		"a bad key":    {Account: accA, People: []core.PersonID{alice}, Key: "a key", Title: "Down"},
		"no title":     {Account: accA, People: []core.PersonID{alice}, Key: "k3"},
		"a long title": {Account: accA, People: []core.PersonID{alice}, Key: "k4", Title: strings.Repeat("x", 200)},
		"a long body":  {Account: accA, People: []core.PersonID{alice}, Key: "k5", Title: "x", Body: strings.Repeat("x", 5000)},
	} {
		assert.ErrorIs(t, e.svc.SendHubAlert(ctx, al), errHubAlert, name)
	}

	off := newEnvWith(t, "off")
	require.NoError(t, off.svc.SendHubAlert(ctx, HubAlert{Account: accA, People: []core.PersonID{alice}, Key: "k6",
		Title: "Down"}))
	assert.Empty(t, off.st.items, "pushes off: nothing queued")
}

// TestHubAlertOwnersOnly: an alert to owners only is checked again when it goes out: a person who is no longer an
// owner then gets nothing, an owner gets it.
func TestHubAlertOwnersOnly(t *testing.T) {
	e := newEnv(t)
	e.device("dAlice-iPhone-000001", alice, false)
	e.device("dBella-iPhone-000001", bella, false)
	require.NoError(t, e.svc.SendHubAlert(ctx, HubAlert{Account: accA, People: []core.PersonID{alice, bella},
		Key: "tunnel|f-0123456789abcdef|1|down", Title: "Home tunnel is down", OwnersOnly: true}))
	assert.True(t, e.hubItem("tunnel|f-0123456789abcdef|1|down", alice).OwnersOnly)

	it := e.deliver(e.hubItem("tunnel|f-0123456789abcdef|1|down", bella).ID)
	assert.Equal(t, "refused/person", result(t, it), "Bella is a member, not an owner")
	it = e.deliver(e.hubItem("tunnel|f-0123456789abcdef|1|down", alice).ID)
	assert.Equal(t, contract.ResultDelivered, result(t, it))
	require.Len(t, e.relay.pushes(), 1, "Alice's phone only")

	// Demoted after it was queued: refused when it goes out.
	require.NoError(t, e.svc.SendHubAlert(ctx, HubAlert{Account: accA, People: []core.PersonID{alice},
		Key: "tunnel|f-0123456789abcdef|2|down", Title: "Home tunnel is down", OwnersOnly: true}))
	a := e.hub.people[alice]
	a.Role = core.RoleMember
	e.hub.people[alice] = a
	it = e.deliver(e.hubItem("tunnel|f-0123456789abcdef|2|down", alice).ID)
	assert.Equal(t, "refused/person", result(t, it), "Alice is no longer an owner")
	assert.Len(t, e.relay.pushes(), 1, "nothing more went out")
}
