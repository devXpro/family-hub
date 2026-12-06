package alerts_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	botToken = "123456:AAH-secret_bot_token_value" //nolint:gosec // G101: a fake token the tests look for
	chatID   = "-1001234"
)

// clock is a settable core.Clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// minute moves the clock a minute on.
func (c *clock) minute() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Minute)
}

// telegram is a fake Bot API: it records the messages it accepts, or fails while fail is set.
type telegram struct {
	t    *testing.T
	srv  *httptest.Server
	mu   sync.Mutex
	sent []string
	fail bool
}

func newTelegram(t *testing.T) *telegram {
	tg := &telegram{t: t}
	tg.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/bot"+botToken+"/sendMessage", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		var body map[string]any
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, chatID, body["chat_id"])
		assert.Len(t, body, 2, "chat_id and text only")
		tg.mu.Lock()
		defer tg.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if tg.fail {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"ok":false,"error_code":502,"description":"Bad Gateway"}`)
			return
		}
		tg.sent = append(tg.sent, body["text"].(string))
		_, _ = io.WriteString(w, `{"ok":true,"result":{}}`)
	}))
	t.Cleanup(tg.srv.Close)
	return tg
}

func (tg *telegram) messages() []string {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	return append([]string(nil), tg.sent...)
}

func (tg *telegram) setFail(v bool) {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	tg.fail = v
}

type env struct {
	st     *admintest.Store
	dep    *admintest.Deployer
	caller *admintest.Caller
	mods   *modules.Service
	tg     *telegram
	clk    *clock
	w      *alerts.Watcher
	logs   *observer.ObservedLogs
}

// newEnv has school (watched: the superadmin picked it) and photos (not watched) running, the Telegram
// settings saved and a fake Bot API behind them.
func newEnv(t *testing.T) *env {
	t.Helper()
	obs, logs := observer.New(zapcore.DebugLevel)
	log := zap.New(obs)
	st, dep, caller := admintest.NewStore(), admintest.NewDeployer(), admintest.NewCaller()
	for _, id := range []string{"school", "photos"} {
		dep.SetInfo(deployapi.ModuleInfo{ID: id, Commit: strings.Repeat("1", 40), State: "running",
			Manifest: contract.Manifest{ID: id, Name: id}})
	}
	mods := modules.New(st, dep, nil, nil, modules.Options{})
	t.Cleanup(func() { _ = mods.OnStop(context.Background()) })
	require.NoError(t, mods.Sync(t.Context()))
	require.NoError(t, st.Settings().PutTelegram(t.Context(), core.TelegramSettings{BotToken: botToken,
		ChatID: chatID}))
	require.NoError(t, st.Settings().PutAlerts(t.Context(), core.AlertSettings{Watched: []core.ModuleID{"school"}}))
	tg := newTelegram(t)
	clk := &clock{t: time.Date(2026, 11, 30, 14, 5, 0, 0, time.UTC)}
	w := alerts.New(st, caller, mods, alerts.NewTelegram(tg.srv.URL), log, clk.now, alerts.Options{})
	return &env{st: st, dep: dep, caller: caller, mods: mods, tg: tg, clk: clk, w: w, logs: logs}
}

// family makes an account with an owner and switches module m on and configured there.
func (e *env) family(t *testing.T, name string, m core.ModuleID) (core.AccountID, core.PersonID) {
	t.Helper()
	acc := core.Account{ID: core.AccountID(core.NewID(core.PrefixAccount)), Name: name, CreatedAt: time.Now()}
	require.NoError(t, e.st.Accounts().Create(t.Context(), acc))
	p := core.Person{ID: core.PersonID(core.NewID(core.PrefixPerson)), AccountID: acc.ID, Name: name + "-Owner",
		Role: core.RoleOwner, CreatedAt: time.Now()}
	require.NoError(t, e.st.People().Create(t.Context(), p))
	require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{AccountID: acc.ID,
		ModuleID: m, Enabled: true, Configured: true}))
	return acc.ID, p.ID
}

func (e *env) status(m core.ModuleID, a core.AccountID, healthy bool) {
	e.caller.SetStatus(m, a, contract.Status{Configured: true, Healthy: healthy, Detail: "status-secret"})
}

// tick runs one round at the current time, then moves the clock a minute on.
func (e *env) tick(t *testing.T) {
	t.Helper()
	require.NoError(t, e.w.Run(t.Context()))
	e.clk.minute()
}

func (e *env) ticks(t *testing.T, n int) {
	t.Helper()
	for range n {
		e.tick(t)
	}
}

// allLogs is every captured log line with its fields.
func (e *env) allLogs() string {
	var b strings.Builder
	for _, en := range e.logs.All() {
		b.WriteString(en.Message)
		for k, v := range en.ContextMap() {
			fmt.Fprintf(&b, " %s=%v", k, v)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (e *env) active(t *testing.T) []core.ModuleAlert {
	t.Helper()
	out, err := e.w.Active(t.Context())
	require.NoError(t, err)
	return out
}

// TestDownIsAnnouncedOnceAfterFifteenMinutes: unhealthy for less than 15 minutes says nothing; at 15 minutes one
// DOWN goes out, with the module, the account and the time; staying down stays silent.
func TestDownIsAnnouncedOnceAfterFifteenMinutes(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.family(t, "Kowalscy", "school")
	e.status("school", acc, false)
	start := e.clk.now()

	e.ticks(t, 14) // minutes 0..13
	assert.Empty(t, e.active(t), "not an alert yet at minute 14")
	e.tick(t) // minute 14
	assert.Empty(t, e.tg.messages(), "not yet 15 minutes")

	e.tick(t) // minute 15
	require.Equal(t, []string{"Family Hub: module school unhealthy for account " + string(acc) +
		" since 2026-11-30 14:05 UTC"}, e.tg.messages())
	got := e.active(t)
	require.Len(t, got, 1)
	assert.Equal(t, core.ModuleAlert{Module: "school", Account: acc, DownSince: start, NotifiedDown: true}, got[0])

	e.ticks(t, 30)
	assert.Len(t, e.tg.messages(), 1, "no repeats while it stays down")

	for _, c := range e.caller.Calls() {
		assert.Equal(t, "HubStatus", c.Method)
		assert.Equal(t, acc, c.Account)
		assert.Equal(t, owner, c.Person, "sub is the account's owner")
	}
}

// TestRecoveryIsAnnouncedOnce: the first healthy answer after an announced DOWN sends one UP and clears the alert.
func TestRecoveryIsAnnouncedOnce(t *testing.T) {
	e := newEnv(t)
	acc, _ := e.family(t, "Kowalscy", "school")
	e.status("school", acc, false)
	e.ticks(t, 20)
	e.status("school", acc, true)
	at := e.clk.now()
	e.tick(t)
	require.Equal(t, []string{
		"Family Hub: module school unhealthy for account " + string(acc) + " since 2026-11-30 14:05 UTC",
		"Family Hub: module school recovered for account " + string(acc) + " at " +
			at.Format("2006-01-02 15:04") + " UTC",
	}, e.tg.messages())
	assert.Empty(t, e.active(t))
	assert.Empty(t, e.st.Alerts(), "a resolved alert is deleted")
	e.ticks(t, 5)
	assert.Len(t, e.tg.messages(), 2)
}

// TestShortOutageRecoversSilently: a DOWN that was never announced recovers without a message, and a later outage
// counts its 15 minutes from its own start.
func TestShortOutageRecoversSilently(t *testing.T) {
	e := newEnv(t)
	acc, _ := e.family(t, "Kowalscy", "school")
	e.status("school", acc, false)
	e.ticks(t, 10)
	e.status("school", acc, true)
	e.tick(t)
	assert.Empty(t, e.tg.messages())
	assert.Empty(t, e.st.Alerts())

	e.status("school", acc, false)
	e.ticks(t, 15)
	assert.Empty(t, e.tg.messages(), "a new outage starts its own 15 minutes")
	e.tick(t)
	assert.Len(t, e.tg.messages(), 1)
}

// TestTelegramFailureIsRetried: a DOWN or an UP that Telegram refused goes out on a later tick, once.
func TestTelegramFailureIsRetried(t *testing.T) {
	e := newEnv(t)
	acc, _ := e.family(t, "Kowalscy", "school")
	e.status("school", acc, false)
	e.ticks(t, 15)
	e.tg.setFail(true)
	require.Error(t, e.w.Run(t.Context()), "the failed delivery is the round's error")
	e.clk.minute()
	assert.Empty(t, e.tg.messages())
	require.Len(t, e.active(t), 1, "the alert shows even when Telegram fails")
	assert.False(t, e.active(t)[0].NotifiedDown)

	e.tg.setFail(false)
	e.tick(t)
	assert.Len(t, e.tg.messages(), 1, "retried on the next tick")
	e.tick(t)
	assert.Len(t, e.tg.messages(), 1)

	e.status("school", acc, true)
	e.tg.setFail(true)
	require.Error(t, e.w.Run(t.Context()))
	e.clk.minute()
	e.tg.setFail(false)
	e.tick(t)
	e.tick(t)
	msgs := e.tg.messages()
	require.Len(t, msgs, 2, "the UP goes out once Telegram takes it")
	assert.Contains(t, msgs[1], "recovered")
	assert.Empty(t, e.st.Alerts())
	assert.NotContains(t, e.allLogs(), botToken)
}

// TestNoTelegramStillShowsAlerts: without settings nothing is sent, the alert is still active, and the DOWN goes out
// once settings appear.
func TestNoTelegramStillShowsAlerts(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.st.Settings().PutTelegram(t.Context(), core.TelegramSettings{}))
	acc, _ := e.family(t, "Kowalscy", "school")
	e.status("school", acc, false)
	e.ticks(t, 20)
	assert.Len(t, e.active(t), 1)
	require.NoError(t, e.st.Settings().PutTelegram(t.Context(), core.TelegramSettings{BotToken: botToken,
		ChatID: chatID}))
	e.tick(t)
	assert.Len(t, e.tg.messages(), 1)
}

// TestOnlyWatchedConfiguredFamilies: a module that is not watched is never asked; a family that switched school
// off, never configured it, or whose status says configured=false gets no alert; an alert of a family that leaves
// the watch goes without a message.
func TestOnlyWatchedConfiguredFamilies(t *testing.T) {
	e := newEnv(t)
	notes, _ := e.family(t, "Notes", "photos")
	e.status("photos", notes, false)
	off, _ := e.family(t, "Off", "school")
	require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{AccountID: off,
		ModuleID: "school", Enabled: false, Configured: true}))
	e.status("school", off, false)
	unset, _ := e.family(t, "Unset", "school")
	require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{AccountID: unset,
		ModuleID: "school", Enabled: true, Configured: false}))
	e.status("school", unset, false)
	says, _ := e.family(t, "Says", "school")
	e.caller.SetStatus("school", says, contract.Status{Configured: false})
	leaves, _ := e.family(t, "Leaves", "school")
	e.status("school", leaves, false)

	e.ticks(t, 20)
	got := e.active(t)
	require.Len(t, got, 1)
	assert.Equal(t, leaves, got[0].Account)
	for _, c := range e.caller.Calls() {
		assert.Equal(t, core.ModuleID("school"), c.Module, "photos is not watched")
		assert.NotContains(t, []core.AccountID{off, unset}, c.Account)
	}

	e.caller.SetStatus("school", leaves, contract.Status{Configured: false})
	e.tick(t)
	assert.Empty(t, e.st.Alerts())
	assert.Len(t, e.tg.messages(), 1, "the DOWN only: leaving the watch is no recovery")
}

// TestModuleThatDoesNotAnswer: when no family gets an answer (errors, or the module is not running) there is one
// alert for the module, not one per family; its recovery is one UP.
func TestModuleThatDoesNotAnswer(t *testing.T) {
	e := newEnv(t)
	a, _ := e.family(t, "A", "school")
	b, _ := e.family(t, "B", "school")
	e.status("school", a, true)
	e.status("school", b, true)
	e.caller.SetErr("HubStatus", "school", errors.New("module school: call failed with status 503"))
	start := e.clk.now()
	e.ticks(t, 16)
	require.Equal(t, []string{"Family Hub: module school does not answer since 2026-11-30 14:05 UTC"},
		e.tg.messages())
	got := e.active(t)
	require.Len(t, got, 1)
	assert.Equal(t, core.ModuleAlert{Module: "school", DownSince: start, NotifiedDown: true}, got[0])

	e.caller.SetErr("HubStatus", "school", nil)
	e.tick(t)
	require.Len(t, e.tg.messages(), 2)
	assert.True(t, strings.HasPrefix(e.tg.messages()[1], "Family Hub: module school answers again at "))
	assert.Empty(t, e.st.Alerts())

	// A stopped module is not asked and counts as not answering.
	e.dep.SetInfo(deployapi.ModuleInfo{ID: "school", Commit: strings.Repeat("1", 40), State: "stopped",
		Manifest: contract.Manifest{ID: "school", Name: "school"}})
	require.NoError(t, e.mods.Sync(t.Context()))
	calls := len(e.caller.Calls())
	e.ticks(t, 16)
	assert.Len(t, e.caller.Calls(), calls)
	assert.Len(t, e.tg.messages(), 3)
	assert.Contains(t, e.tg.messages()[2], "does not answer")
}

// TestOneFamilyFailing: a family whose call fails while others answer is that family's alert, not the module's.
func TestOneFamilyFailing(t *testing.T) {
	e := newEnv(t)
	a, _ := e.family(t, "A", "school")
	b, _ := e.family(t, "B", "school")
	e.status("school", a, true)
	e.status("school", b, true)
	failing := &failOne{Caller: e.caller, acc: b}
	w := alerts.New(e.st, failing, e.mods, alerts.NewTelegram(e.tg.srv.URL), nil, e.clk.now, alerts.Options{})
	for range 16 {
		require.NoError(t, w.Run(t.Context()))
		e.clk.minute()
	}
	require.Len(t, e.tg.messages(), 1)
	assert.Contains(t, e.tg.messages()[0], "unhealthy for account "+string(b))
}

// failOne fails the calls for one account.
type failOne struct {
	*admintest.Caller
	acc core.AccountID
}

func (f *failOne) HubStatus(ctx context.Context, m core.ModuleID, a core.AccountID, owner core.PersonID) (
	contract.Status, error) {
	if a == f.acc {
		return contract.Status{}, errors.New("module school: call failed with status 500")
	}
	return f.Caller.HubStatus(ctx, m, a, owner)
}

// TestNoDetailAnywhere: a status detail and the family's names never reach a message, a stored alert or a log line.
func TestNoDetailAnywhere(t *testing.T) {
	e := newEnv(t)
	acc, _ := e.family(t, "Kowalscy-Secret", "school")
	e.status("school", acc, false)
	e.ticks(t, 16)
	e.status("school", acc, true)
	e.tick(t)
	require.Len(t, e.tg.messages(), 2)
	for _, m := range e.tg.messages() {
		assert.NotContains(t, m, "status-secret")
		assert.NotContains(t, m, "Kowalscy-Secret")
	}
	assert.NotContains(t, fmt.Sprintf("%+v", e.st.Alerts()), "status-secret")
	assert.NotContains(t, e.allLogs(), "status-secret")
	assert.NotContains(t, e.allLogs(), "Kowalscy-Secret")
	assert.NotContains(t, e.allLogs(), botToken)
}

// TestAccountDeletionDropsItsAlerts: deleting a family removes its alert rows with it.
func TestAccountDeletionDropsItsAlerts(t *testing.T) {
	e := newEnv(t)
	acc, _ := e.family(t, "Kowalscy", "school")
	e.status("school", acc, false)
	e.ticks(t, 16)
	require.Len(t, e.st.Alerts(), 1)
	require.NoError(t, e.st.Accounts().Delete(t.Context(), acc))
	assert.Empty(t, e.st.Alerts())
	e.tick(t)
	assert.Len(t, e.tg.messages(), 1, "no recovery message for a family that is gone")
}

// TestWatcherRunsInTheBackground: OnStart checks without a call to Run; OnStop waits for it.
func TestWatcherRunsInTheBackground(t *testing.T) {
	e := newEnv(t)
	acc, _ := e.family(t, "Kowalscy", "school")
	e.status("school", acc, true)
	w := alerts.New(e.st, e.caller, e.mods, alerts.NewTelegram(e.tg.srv.URL), nil, e.clk.now,
		alerts.Options{Every: 10 * time.Millisecond})
	require.NoError(t, w.OnStart(context.Background()))
	assert.Eventually(t, func() bool { return len(e.caller.Calls()) >= 2 }, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, w.OnStop(context.Background()))
}

// TestTelegramSettings: GET never has the token; a PUT changes the keys it carries ("" clears) and reports their
// names; bad values are refused; the test message goes to the chat.
func TestTelegramSettings(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	got, err := e.w.TelegramSettings(ctx)
	require.NoError(t, err)
	assert.Equal(t, alerts.TelegramView{ChatID: chatID, TokenSet: true}, got)

	other := "42"
	changed, err := e.w.SetTelegram(ctx, &other, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"chat_id"}, changed)
	saved, err := e.st.Settings().Telegram(ctx)
	require.NoError(t, err)
	assert.Equal(t, botToken, saved.BotToken, "an absent token stays")
	assert.Equal(t, "42", saved.ChatID)

	empty := ""
	changed, err = e.w.SetTelegram(ctx, nil, &empty)
	require.NoError(t, err)
	assert.Equal(t, []string{"token"}, changed)
	got, _ = e.w.TelegramSettings(ctx)
	assert.Equal(t, alerts.TelegramView{ChatID: "42"}, got)
	require.ErrorIs(t, e.w.SendTest(ctx), alerts.ErrNotConfigured)

	for _, bad := range []struct{ chat, token string }{
		{chat: "not a chat"}, {chat: "1", token: "no-colon"}, {chat: "1", token: "1:abc/../x"},
		{chat: "1", token: "1:" + strings.Repeat("a", 200)},
	} {
		chat, token := bad.chat, bad.token
		_, err := e.w.SetTelegram(ctx, &chat, &token)
		require.ErrorIs(t, err, alerts.ErrInvalid, bad)
	}

	tok, chat := botToken, chatID
	changed, err = e.w.SetTelegram(ctx, &chat, &tok)
	require.NoError(t, err)
	assert.Equal(t, []string{"chat_id", "token"}, changed)
	require.NoError(t, e.w.SendTest(ctx))
	require.Len(t, e.tg.messages(), 1)
	assert.Contains(t, e.tg.messages()[0], "Family Hub: test message")

	e.tg.setFail(true)
	err = e.w.SendTest(ctx)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), botToken)
}

// TestTelegramErrorsHideTheToken: a transport error (Go's *url.Error carries the URL with the token) and a refusal
// never show the token.
func TestTelegramErrorsHideTheToken(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close() // nothing listens there now
	err := alerts.NewTelegram(base).Send(t.Context(), botToken, chatID, "hello")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), botToken)
	assert.NotContains(t, err.Error(), "AAH-secret")

	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		// The fake echoes the path, token and all, to prove that the error cuts it out.
		_, _ = io.WriteString(w, `{"ok":false,"error_code":401,"description":"Unauthorized `+r.URL.Path+`"}`) //nolint:gosec // G705: a test fake
	}))
	t.Cleanup(refuse.Close)
	err = alerts.NewTelegram(refuse.URL).Send(t.Context(), botToken, chatID, "hello")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "401")
	assert.Contains(t, err.Error(), "Unauthorized")
	assert.NotContains(t, err.Error(), botToken)
}

// TestNothingIsWatchedUntilPicked: without alert settings the Watcher asks no module, whatever its id; the
// superadmin's pick starts the checks, and taking a module off the list drops its alerts without a message.
func TestNothingIsWatchedUntilPicked(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.st.Settings().PutAlerts(t.Context(), core.AlertSettings{}))
	acc, _ := e.family(t, "Alice's family", "photos")
	e.status("photos", acc, false)
	other, _ := e.family(t, "Bob's family", "school")
	e.status("school", other, false)
	e.ticks(t, 20)
	assert.Empty(t, e.caller.Calls(), "no module is watched by its id")
	assert.Empty(t, e.st.Alerts())

	changed, err := e.w.SetWatched(t.Context(), []core.ModuleID{"photos"})
	require.NoError(t, err)
	assert.True(t, changed)
	e.ticks(t, 16)
	require.Len(t, e.tg.messages(), 1)
	assert.Contains(t, e.tg.messages()[0], "module photos unhealthy for account "+string(acc))
	for _, c := range e.caller.Calls() {
		assert.Equal(t, core.ModuleID("photos"), c.Module)
	}

	changed, err = e.w.SetWatched(t.Context(), nil)
	require.NoError(t, err)
	assert.True(t, changed)
	calls := len(e.caller.Calls())
	e.tick(t)
	assert.Len(t, e.caller.Calls(), calls)
	assert.Empty(t, e.st.Alerts(), "an alert of a module that leaves the watch goes")
	assert.Len(t, e.tg.messages(), 1, "without a message")
}

// TestSetWatched: the list is module ids only, sorted and without repeats, at most MaxWatched; the same list again
// changes nothing; a module that is not installed may be on it.
func TestSetWatched(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	changed, err := e.w.SetWatched(ctx, []core.ModuleID{"notes", "school", "notes"})
	require.NoError(t, err)
	assert.True(t, changed)
	got, err := e.w.Watched(ctx)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"notes", "school"}, got)
	changed, err = e.w.SetWatched(ctx, []core.ModuleID{"school", "notes"})
	require.NoError(t, err)
	assert.False(t, changed)

	for _, bad := range [][]core.ModuleID{{"Notes"}, {"no such"}, {""}, {"../x"}} {
		_, err := e.w.SetWatched(ctx, bad)
		require.ErrorIs(t, err, alerts.ErrInvalid, "%q", bad)
	}
	many := make([]core.ModuleID, alerts.MaxWatched+1)
	for i := range many {
		many[i] = core.ModuleID(fmt.Sprintf("m%d", i))
	}
	_, err = e.w.SetWatched(ctx, many)
	require.ErrorIs(t, err, alerts.ErrInvalid)
	got, _ = e.w.Watched(ctx)
	assert.Equal(t, []core.ModuleID{"notes", "school"}, got, "a refused list changes nothing")

	require.NoError(t, e.st.Settings().PutAlerts(ctx, core.AlertSettings{}))
	got, err = e.w.Watched(ctx)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{}, got)
}

// TestStatusCallsNameAnActiveOwner: the status call names the family's oldest owner who may act now; a
// disabled owner or one past their term is skipped, and a family without an active owner is not checked.
func TestStatusCallsNameAnActiveOwner(t *testing.T) {
	e := newEnv(t)
	acc, first := e.family(t, "Alice's family", "school")
	e.status("school", acc, true)
	second := core.Person{ID: core.PersonID(core.NewID(core.PrefixPerson)), AccountID: acc, Name: "Bella",
		Role: core.RoleOwner, CreatedAt: time.Now().Add(time.Hour)}
	require.NoError(t, e.st.People().Create(t.Context(), second))
	lone, only := e.family(t, "Bob's family", "school")
	e.status("school", lone, true)

	e.tick(t)
	byAccount := map[core.AccountID]core.PersonID{}
	for _, c := range e.caller.Calls() {
		byAccount[c.Account] = c.Person
	}
	assert.Equal(t, map[core.AccountID]core.PersonID{acc: first, lone: only}, byAccount, "the oldest owner, as before")

	require.NoError(t, e.st.People().Disable(t.Context(), first, time.Now()))
	until := e.clk.now().Add(-time.Minute)
	require.NoError(t, e.st.People().SetAccess(t.Context(), only, &until, nil))
	calls := len(e.caller.Calls())
	e.tick(t)
	got := e.caller.Calls()[calls:]
	require.Len(t, got, 1, "the family without an active owner is not checked")
	assert.Equal(t, acc, got[0].Account)
	assert.Equal(t, second.ID, got[0].Person, "the next owner who may act")
}

// TestPersonScopedModulesAreNotWatched: a watched module whose setup is person-scoped gets no status call and no
// alert, and an alert it had before goes silently; the account-scoped modules are watched as before.
func TestPersonScopedModulesAreNotWatched(t *testing.T) {
	e := newEnv(t)
	e.dep.SetInfo(deployapi.ModuleInfo{ID: "notes", Commit: strings.Repeat("2", 40), State: "running",
		Manifest: contract.Manifest{ID: "notes", Name: "notes", SetupScope: contract.SetupScopePerson,
			PersonDelete: true}})
	require.NoError(t, e.mods.Sync(t.Context()))
	_, err := e.w.SetWatched(t.Context(), []core.ModuleID{"notes", "school"})
	require.NoError(t, err)
	acc, _ := e.family(t, "Kowalscy", "notes")
	require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{AccountID: acc,
		ModuleID: "school", Enabled: true, Configured: true}))
	e.status("notes", acc, false)
	e.status("school", acc, false)
	require.NoError(t, e.st.ModuleAlerts().Put(t.Context(), core.ModuleAlert{Module: "notes", Account: acc,
		DownSince: e.clk.now().Add(-time.Hour), NotifiedDown: true}))

	e.ticks(t, 16)
	for _, c := range e.caller.Calls() {
		assert.Equal(t, core.ModuleID("school"), c.Module, "no call to the person-scoped module")
	}
	require.Len(t, e.active(t), 1)
	assert.Equal(t, core.ModuleID("school"), e.active(t)[0].Module)
	for _, m := range e.tg.messages() {
		assert.NotContains(t, m, "module notes")
	}
}
