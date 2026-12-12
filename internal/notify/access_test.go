package notify

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Per-person module access: Alice is the account's owner, Bob is picked for the module, Carol is left out.

var (
	bobApp   = who{bob, accA, true}
	carolApp = who{carol, accA, true}
)

// phoneOf is the iPhone id of person p in these tests.
func phoneOf(p core.PersonID) string {
	return map[core.PersonID]string{alice: "dAlice-iPhone-000001", bob: "dBob-iPhone-00000001",
		carol: "dCarol-iPhone-000001"}[p]
}

// moduleResults sends module m's due results and returns what each person's items got, "state" or "state/reason",
// by the module's item id.
func (e *env) moduleResults(m core.ModuleID) map[string]string {
	e.t.Helper()
	e.svc.sendResults(ctx, m)
	out := map[string]string{}
	for _, r := range e.mods.gotResults() {
		if r.Module != m {
			continue
		}
		s := r.Result.State
		if r.Result.Reason != "" {
			s += "/" + r.Result.Reason
		}
		out[r.Result.ID] = s
	}
	return out
}

// pushedTo reports whether any push went to device.
func (e *env) pushedTo(device string) bool {
	e.t.Helper()
	for _, req := range e.relay.pushes() {
		if _, outer := e.open(req); outer["r"] == device {
			return true
		}
	}
	return false
}

// TestNoAccessAtTheFirstRound: an alert, a call and a confirmation for Carol, left out of the module, end refused
// (no_access) at their first round, nothing is pushed to her, and the module gets that result; Alice (the owner) and
// Bob (picked) get theirs. Open to the whole family, Carol gets hers as before.
func TestNoAccessAtTheFirstRound(t *testing.T) {
	for _, kind := range []string{contract.NotifyAlert, contract.NotifyCall, contract.NotifyConfirm} {
		for _, wholeFamily := range []bool{false, true} {
			name := kind + "/selected"
			if wholeFamily {
				name = kind + "/whole family"
			}
			t.Run(name, func(t *testing.T) {
				e := newConfirmEnv(t)
				m := core.ModuleID("notes")
				if kind == contract.NotifyConfirm {
					m = vault
				}
				if !wholeFamily {
					e.reg.leaveOut(m, []core.PersonID{bob})
				}
				ids := map[core.PersonID]string{}
				for _, p := range []core.PersonID{alice, bob, carol} {
					if kind == contract.NotifyConfirm {
						e.keyed(newPhone(t, phoneOf(p)), p)
						ids[p] = e.takeVault(e.confirmItem("i-"+string(p), p, contract.RequiresDevice))[0]
					} else {
						e.device(phoneOf(p), p, false)
						ids[p] = e.take(e.item("i-"+string(p), kind, p))[0]
					}
				}
				for _, p := range []core.PersonID{alice, bob, carol} {
					it := e.deliver(ids[p])
					if p == carol && !wholeFamily {
						assert.Equal(t, "refused/no_access", result(t, it), "Carol is left out")
						assert.Empty(t, it.Targets, "no device was even looked at")
						continue
					}
					switch kind {
					case contract.NotifyAlert:
						assert.Equal(t, contract.ResultDelivered, result(t, it), string(p))
					case contract.NotifyCall:
						assert.Equal(t, StateRinging, it.State, string(p))
					default:
						assert.Equal(t, StatePending, it.State, string(p))
						assert.True(t, it.Confirm.Admitted, string(p))
					}
					assert.True(t, e.pushedTo(phoneOf(p)), string(p))
				}
				assert.Equal(t, wholeFamily, e.pushedTo(phoneOf(carol)), "a push to Carol only while she may use it")
				got := e.moduleResults(m)
				if wholeFamily {
					assert.NotContains(t, got["i-"+string(carol)], "refused")
				} else {
					assert.Equal(t, "refused/no_access", got["i-"+string(carol)], "the module hears why")
				}
			})
		}
	}
}

// TestNoAccessAtALaterRound: an alert waiting for a retry, a ringing call and an open confirmation, all admitted for
// Bob, end refused (no_access) once the owner leaves him out: at their next round, which AccessLost's work makes due at
// once. Nothing is sent again, the call reads missed and the module gets the result. Alice's items of the module, and
// Bob's of another module, are left alone; the work may run again for the same people.
func TestNoAccessAtALaterRound(t *testing.T) {
	e := newConfirmEnv(t)
	phone := e.device(phoneOf(bob), bob, false)
	keyed := e.keyed(newPhone(t, "dBob-iPhone-00000002"), bob)
	e.device(phoneOf(alice), alice, false)
	for _, d := range []Device{phone, keyed} {
		e.relay.answer(d.AlertToken, relayAnswer{ans: pushrelay.Answer{Status: 503}})
	}
	alert := e.take(e.item("a1", contract.NotifyAlert, bob))[0]
	call := e.take(e.item("c1", contract.NotifyCall, bob))[0]
	aliceCall := e.take(e.item("c2", contract.NotifyCall, alice))[0]
	conf := e.takeVault(e.confirmItem("v1", bob, contract.RequiresDevice))[0]
	assert.Equal(t, StatePending, e.deliver(alert).State, "Apple asked for a retry")
	assert.Equal(t, StateRinging, e.deliver(call).State)
	assert.Equal(t, StateRinging, e.deliver(aliceCall).State)
	assert.Equal(t, StatePending, e.deliver(conf).State)
	callCap := e.capOf(phone.ID)
	pushes := len(e.relay.pushes())
	now := e.clk.now()
	for _, id := range []string{alert, call, aliceCall, conf} {
		require.True(t, e.st.item(t, id).NextAt.After(now), "nothing is due yet")
	}

	e.reg.leaveOut("notes", []core.PersonID{}) // the owner alone
	select {
	case <-e.svc.wake:
	default:
	}
	e.svc.endAccess(ctx, accA, "notes", []core.PersonID{bob, carol})
	e.svc.endAccess(ctx, accA, "notes", []core.PersonID{bob, carol}) // again: nothing changes
	assert.Len(t, e.svc.wake, 1, "the dispatcher is woken")
	for _, id := range []string{alert, call} {
		assert.Equal(t, now, e.st.item(t, id).NextAt, "Bob's items of notes are due now")
	}
	assert.True(t, e.st.item(t, aliceCall).NextAt.After(now), "the owner's are not touched")
	assert.True(t, e.st.item(t, conf).NextAt.After(now), "another module's are not touched")

	assert.Equal(t, "refused/no_access", result(t, e.deliver(alert)))
	ended := e.deliver(call)
	assert.Equal(t, "refused/no_access", result(t, ended))
	assert.Equal(t, CallMissed, ended.Call.State, "the call no longer rings")
	assert.Equal(t, StateRinging, e.deliver(aliceCall).State, "the owner's call still rings")
	assert.Len(t, e.relay.pushes(), pushes, "nothing is sent again")
	a := e.do(nobody, http.MethodGet, PublicPrefix+"/calls/"+call+"?cap="+callCap, nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Equal(t, map[string]any{"state": "missed"}, a.body)
	assert.Equal(t, map[string]string{"a1": "refused/no_access", "c1": "refused/no_access"}, e.moduleResults("notes"))

	// Bob left out of the vault too: his open confirmation ends the same way.
	e.reg.leaveOut(vault, []core.PersonID{})
	e.svc.endAccess(ctx, accA, vault, []core.PersonID{bob})
	assert.Equal(t, "refused/no_access", result(t, e.deliver(conf)))
	assert.Equal(t, map[string]string{"v1": "refused/no_access"}, e.moduleResults(vault))
}

// TestAccessLostIsDetached: AccessLost returns at once and does its work after the owner's request is gone.
func TestAccessLostIsDetached(t *testing.T) {
	e := newEnv(t)
	e.device(phoneOf(bob), bob, false)
	call := e.take(e.item("c1", contract.NotifyCall, bob))[0]
	require.Equal(t, StateRinging, e.deliver(call).State)
	e.reg.leaveOut("notes", []core.PersonID{})

	gone, cancel := context.WithCancel(ctx)
	cancel() // the owner's client went away
	e.svc.AccessLost(gone, accA, "notes", []core.PersonID{bob})
	require.Eventually(t, func() bool {
		return !e.st.item(t, call).NextAt.After(e.clk.now())
	}, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, "refused/no_access", result(t, e.deliver(call)))
}

// TestNoAccessSwitches: GET /api/me/notify lists a module only to the people who may use it, and PUT
// /api/me/notify/{module} is 404 for anyone else; open to the whole family again, it is back.
func TestNoAccessSwitches(t *testing.T) {
	e := newEnv(t)
	ids := func(w who) []string {
		t.Helper()
		a := e.do(w, http.MethodGet, "/api/me/notify", nil)
		require.Equal(t, http.StatusOK, a.code, "%v", a.body)
		var out []string
		for _, m := range a.body["modules"].([]any) {
			out = append(out, m.(map[string]any)["id"].(string))
		}
		return out
	}
	put := func(w who) int {
		t.Helper()
		return e.do(w, http.MethodPut, "/api/me/notify/notes", map[string]any{"call": false}).code
	}
	e.reg.leaveOut("notes", []core.PersonID{bob})
	assert.Equal(t, []string{"notes"}, ids(aliceApp), "the owner")
	assert.Equal(t, []string{"notes"}, ids(bobApp), "picked")
	assert.Empty(t, ids(carolApp), "left out")
	assert.Equal(t, http.StatusNoContent, put(aliceApp))
	assert.Equal(t, http.StatusNoContent, put(bobApp))
	a := e.do(carolApp, http.MethodPut, "/api/me/notify/notes", map[string]any{"call": false})
	assert.Equal(t, http.StatusNotFound, a.code)
	assert.Equal(t, "not_found", a.body["error"])
	sws, err := e.st.ListSwitches(ctx, accA, carol)
	require.NoError(t, err)
	assert.Empty(t, sws, "nothing stored for Carol")

	e.reg.leaveOut("notes", nil)
	assert.Equal(t, []string{"notes"}, ids(carolApp), "the whole family again")
	assert.Equal(t, http.StatusNoContent, put(carolApp))
}

// TestNoAccessConfirmRoutes: a confirmation admitted for Carol while she could use the vault, after the owner left her
// out: the phone's GET and answer are the one 404, the web's list drops it and its GET and decision are 404; nothing
// is decided, each refusal makes it due, and its next round ends it refused (no_access). Bob's own goes on as before.
func TestNoAccessConfirmRoutes(t *testing.T) {
	e := newConfirmEnv(t)
	kc := newPhone(t, phoneOf(carol))
	e.keyed(kc, carol)
	kb := newPhone(t, phoneOf(bob))
	e.keyed(kb, bob)
	ids := e.takeVault(e.confirmItem("v-carol", carol, contract.RequiresAny),
		e.confirmItem("v-bob", bob, contract.RequiresAny))
	for _, id := range ids {
		e.deliver(id)
	}
	capC := e.capOfItem(kc.id, ids[0])
	_, item := e.fetch(ids[0], capC)
	e.reg.leaveOut(vault, []core.PersonID{bob})

	open := func() Item {
		t.Helper()
		it := e.st.item(t, ids[0])
		require.Equal(t, StatePending, it.State, "nothing decided")
		require.Nil(t, it.Result)
		return it
	}
	notFound := func(a answer, what string) {
		t.Helper()
		assert.Equal(t, http.StatusNotFound, a.code, what)
		assert.Equal(t, "not_found", a.body["error"], what)
	}
	notFound(e.do(nobody, http.MethodGet, PublicPrefix+"/confirms/"+ids[0]+"?cap="+capC, nil), "the phone's GET")
	assert.Equal(t, e.clk.now(), open().NextAt, "made due")
	notFound(e.answerConfirm(ids[0], kc.answerBody(t, capC, item, contract.ResultApproved, "", ms(e.clk.now()), "",
		true)), "the phone's approval")
	open()
	a := e.do(carolApp, http.MethodGet, "/api/me/confirms", nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Equal(t, map[string]any{"confirms": []any{}}, a.body, "dropped from her list")
	notFound(e.do(carolApp, http.MethodGet, "/api/me/confirms/"+ids[0]+"?device="+kc.id, nil), "the web's GET")
	notFound(e.do(carolApp, http.MethodPost, "/api/me/confirms/"+ids[0], map[string]any{"decision": "denied"}),
		"the web's denial")
	open()
	assert.Equal(t, "refused/no_access", result(t, e.deliver(ids[0])))
	assert.Equal(t, "refused/no_access", e.moduleResults(vault)["v-carol"])

	// Bob, picked, as before.
	a = e.do(bobApp, http.MethodGet, "/api/me/confirms", nil)
	require.Len(t, a.body["confirms"], 1)
	capB := e.capOfItem(kb.id, ids[1])
	body, bobItem := e.fetch(ids[1], capB)
	assert.Equal(t, "open", body["state"])
	a = e.answerConfirm(ids[1], kb.answerBody(t, capB, bobItem, contract.ResultApproved, "", ms(e.clk.now()), "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	assert.Equal(t, contract.ResultApproved, e.moduleResults(vault)["v-bob"])
}

// TestNoAccessCallRoutes: a call ringing for Carol when the owner leaves her out reads missed to her devices (so they
// stop ringing), takes no answer or decline (the one 404), and is made due, so its next round ends it refused
// (no_access). Bob's call is answered as before.
func TestNoAccessCallRoutes(t *testing.T) {
	e := newEnv(t)
	pc := e.device(phoneOf(carol), carol, false)
	pb := e.device(phoneOf(bob), bob, false)
	ids := e.take(e.item("c-carol", contract.NotifyCall, carol), e.item("c-bob", contract.NotifyCall, bob))
	for _, id := range ids {
		require.Equal(t, StateRinging, e.deliver(id).State)
	}
	capC, capB := e.capOf(pc.ID), e.capOf(pb.ID)
	e.reg.leaveOut("notes", []core.PersonID{bob})

	call := PublicPrefix + "/calls/" + ids[0]
	a := e.do(nobody, http.MethodGet, call+"?cap="+capC, nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Equal(t, map[string]any{"state": "missed"}, a.body)
	assert.Equal(t, e.clk.now(), e.st.item(t, ids[0]).NextAt, "made due")
	for _, verb := range []string{"/answer", "/decline"} {
		a = e.do(nobody, http.MethodPost, call+verb, map[string]any{"cap": capC, "device": pc.ID})
		assert.Equal(t, http.StatusNotFound, a.code, verb)
		assert.Equal(t, "not_found", a.body["error"], verb)
	}
	it := e.st.item(t, ids[0])
	assert.Equal(t, CallRinging, it.Call.State, "nothing decided")
	assert.Nil(t, it.Result)
	assert.Equal(t, "refused/no_access", result(t, e.deliver(ids[0])))
	a = e.do(nobody, http.MethodGet, call+"?cap="+capC, nil)
	assert.Equal(t, map[string]any{"state": "missed"}, a.body)
	assert.Equal(t, "refused/no_access", e.moduleResults("notes")["c-carol"])

	a = e.do(nobody, http.MethodGet, PublicPrefix+"/calls/"+ids[1]+"?cap="+capB, nil)
	assert.Equal(t, map[string]any{"state": "ringing"}, a.body)
	a = e.do(nobody, http.MethodPost, PublicPrefix+"/calls/"+ids[1]+"/answer", map[string]any{"cap": capB,
		"device": pb.ID})
	require.Equal(t, http.StatusNoContent, a.code)
	assert.Equal(t, contract.ResultAnswered, e.moduleResults("notes")["c-bob"])
}

// TestNoAccessCheckFails: a store error of the access check is an error, never an answer either way.
func TestNoAccessCheckFails(t *testing.T) {
	e := newEnv(t)
	e.device(phoneOf(bob), bob, false)
	ids := e.take(e.item("a1", contract.NotifyAlert, bob))
	e.reg.failMay = errBoom
	require.ErrorIs(t, e.svc.Deliver(ctx, ids[0]), errBoom)
	assert.Equal(t, StatePending, e.st.item(t, ids[0]).State, "nothing decided")
	assert.Equal(t, http.StatusInternalServerError, e.do(bobApp, http.MethodGet, "/api/me/notify", nil).code)
	e.reg.failMay = nil
	assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[0])))
}

// TestSwitchedOffCallsAsBefore: a module switched off for the whole family is not a person left out. A call that rings
// when the family switches the module off still reads ringing, takes an answer, and, unanswered, ends missed at its end
// (not refused); none of it is made due early.
func TestSwitchedOffCallsAsBefore(t *testing.T) {
	e := newEnv(t)
	pc := e.device(phoneOf(carol), carol, false)
	ids := e.take(e.item("c1", contract.NotifyCall, carol), e.item("c2", contract.NotifyCall, carol))
	for _, id := range ids {
		require.Equal(t, StateRinging, e.deliver(id).State)
	}
	capC := e.capOf(pc.ID)
	var cap2 string
	for _, req := range e.relay.pushes() {
		if p, _ := e.open(req); p.ID == ids[1] {
			cap2 = p.Cap
		}
	}
	end := e.st.item(t, ids[1]).NextAt
	e.reg.enable(accA, "notes", false)

	a := e.do(nobody, http.MethodGet, PublicPrefix+"/calls/"+ids[0]+"?cap="+capC, nil)
	assert.Equal(t, map[string]any{"state": "ringing"}, a.body)
	assert.Equal(t, end, e.st.item(t, ids[0]).NextAt, "not made due")
	a = e.do(nobody, http.MethodPost, PublicPrefix+"/calls/"+ids[0]+"/answer", map[string]any{"cap": capC,
		"device": pc.ID})
	require.Equal(t, http.StatusNoContent, a.code)

	a = e.do(nobody, http.MethodGet, PublicPrefix+"/calls/"+ids[1]+"?cap="+cap2, nil)
	assert.Equal(t, map[string]any{"state": "ringing"}, a.body)
	assert.Equal(t, end, e.st.item(t, ids[1]).NextAt, "not made due")
	e.clk.add(end.Sub(e.clk.now()))
	assert.Equal(t, contract.ResultMissed, result(t, e.deliver(ids[1])), "missed at its end, as before")
	assert.Equal(t, map[string]string{"c1": contract.ResultAnswered, "c2": contract.ResultMissed},
		e.moduleResults("notes"))
}

// TestSwitchedOffConfirmsAsBefore: an open confirmation of a module the family switched off is still listed, and can
// still be decided on the web and by the phone, as before per-person access.
func TestSwitchedOffConfirmsAsBefore(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, phoneOf(carol))
	e.keyed(k, carol)
	ids := e.takeVault(e.confirmItem("v1", carol, contract.RequiresAny), e.confirmItem("v2", carol, contract.RequiresAny))
	for _, id := range ids {
		require.Equal(t, StatePending, e.deliver(id).State)
	}
	capability := e.capOfItem(k.id, ids[1])
	e.reg.enable(accA, vault, false)

	a := e.do(carolApp, http.MethodGet, "/api/me/confirms", nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Len(t, a.body["confirms"], 2, "still listed")
	a = e.do(carolApp, http.MethodGet, "/api/me/confirms/"+ids[0], nil)
	assert.Equal(t, http.StatusOK, a.code)
	a = e.do(carolApp, http.MethodPost, "/api/me/confirms/"+ids[0], map[string]any{"decision": "denied"})
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)

	_, item := e.fetch(ids[1], capability)
	a = e.answerConfirm(ids[1], k.answerBody(t, capability, item, contract.ResultApproved, "", ms(e.clk.now()), "",
		true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	assert.Equal(t, map[string]string{"v1": contract.ResultDenied, "v2": contract.ResultApproved},
		e.moduleResults(vault))
}
