// Package alerts tells the hub's superadmin when a watched module stops working for a family: a background Watcher
// asks the module's status as the hub about once a minute for every family that has it on and configured, and when a
// family's status stays unhealthy for 15 minutes the superadmin gets one Telegram message, and one more when it
// recovers. A module that answers no family at all (or is not running) is one alert for the module, not one per
// family. The admin UI lists the active alerts (GET /api/admin/alerts). The superadmin picks the watched modules
// (core.AlertSettings in hub_settings); none are watched until they do.
//
// Privacy (docs/SECURITY.md, "The no-data-path rule"): an alert holds the module id, the account id and the times,
// nothing more. The status detail is dropped by the caller (core.ModuleCaller.HubStatus) and never stored, logged or
// shown; a family's name never appears.
package alerts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sync"
	"time"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// MaxWatched bounds the watch list.
const MaxWatched = 64

var (
	// ErrInvalid is wrapped by the refusals of SetTelegram and SetWatched.
	ErrInvalid = errors.New("invalid")
	// ErrNotConfigured is SendTest without a bot token or a chat id.
	ErrNotConfigured = errors.New("telegram is not configured")
)

// Options tune the Watcher. The zero value is the production setting.
type Options struct {
	Every time.Duration // how often the modules are checked; 0 means a minute
	After time.Duration // how long a module must stay unhealthy before the DOWN message; 0 means 15 minutes

	// Resources is the deployer's resources API, for the resource alerts (resources.go); nil: none.
	Resources ResourceSource
	// ResourceEvery is how often the memory is checked; 0 means 3 minutes. DiskEvery is the disk's; 0 means 5.
	ResourceEvery, DiskEvery time.Duration
	// ResourceAfter is how long a container must stay above (or below) its threshold; 0 means 3 minutes.
	ResourceAfter time.Duration
}

func (o Options) withDefaults() Options {
	o.Every = cmp.Or(o.Every, time.Minute)
	o.After = cmp.Or(o.After, 15*time.Minute)
	return o.resourceDefaults()
}

// Watcher checks the watched modules, keeps their alerts (core.ModuleAlertStore) and sends the messages. Its
// settings methods serve the admin API.
type Watcher struct {
	st      core.Store
	caller  core.ModuleCaller
	modules core.ModuleRegistry
	tg      *Telegram
	log     *zap.Logger
	now     core.Clock
	opts    Options
	res     resources

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New returns a Watcher. A nil clock is the system clock; a nil logger discards.
func New(st core.Store, caller core.ModuleCaller, mods core.ModuleRegistry, tg *Telegram, log *zap.Logger,
	clock core.Clock, o Options) *Watcher {
	if log == nil {
		log = zap.NewNop()
	}
	if clock == nil {
		clock = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Watcher{st: st, caller: caller, modules: mods, tg: tg, log: log,
		now: func() time.Time { return clock().UTC() }, opts: o.withDefaults(), res: resources{alerts: map[string]*resAlert{}},
		ctx: ctx, cancel: cancel}
}

// Params is what the fx module needs.
type Params struct {
	fx.In

	Store   core.Store
	Caller  core.ModuleCaller
	Modules core.ModuleRegistry
	Log     *zap.Logger
	Clock   core.Clock `optional:"true"`
	// Deployer is optional: the resource alerts run only when it has the resources API (ResourceSource).
	Deployer core.Deployer `optional:"true"`
}

// Module provides *Watcher, talking to the real Bot API, and runs it while the app runs.
var Module = fx.Module("alerts",
	fx.Provide(func(p Params) *Watcher {
		src, _ := p.Deployer.(ResourceSource)
		return New(p.Store, p.Caller, p.Modules, NewTelegram(""), p.Log.Named("alerts"), p.Clock,
			Options{Resources: src})
	}),
	fx.Invoke(func(lc fx.Lifecycle, w *Watcher) { lc.Append(fx.Hook{OnStart: w.OnStart, OnStop: w.OnStop}) }),
)

// OnStart runs a round now and then every Every, in the background, until OnStop; with a ResourceSource, the resource
// checks too.
func (w *Watcher) OnStart(context.Context) error {
	if w.opts.Resources != nil {
		w.wg.Go(func() { w.runResources(w.ctx) })
	}
	w.wg.Go(func() {
		t := time.NewTicker(w.opts.Every)
		defer t.Stop()
		for {
			if err := w.Run(w.ctx); err != nil && w.ctx.Err() == nil {
				w.log.Warn("alerts: a round failed", zap.Error(err))
			}
			select {
			case <-w.ctx.Done():
				return
			case <-t.C:
			}
		}
	})
	return nil
}

// OnStop stops the background work and waits for it.
func (w *Watcher) OnStop(ctx context.Context) error {
	w.cancel()
	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// key is (module, account) of an alert; an empty account is the module as a whole.
type key struct {
	module  core.ModuleID
	account core.AccountID
}

// round is the state of one Run: the stored alerts, changed in place, and the keys still watched.
type round struct {
	now    time.Time
	alerts map[key]core.ModuleAlert
	keep   map[key]bool
	dirty  map[key]bool
}

// down records that k is unhealthy now: a new alert starts its time; an alert that recovered but whose UP was not
// sent yet is down again, with its old start and no new message.
func (r *round) down(k key) {
	r.keep[k] = true
	a, ok := r.alerts[k]
	switch {
	case !ok:
		r.alerts[k] = core.ModuleAlert{Module: k.module, Account: k.account, DownSince: r.now}
	case a.RecoveredAt != nil:
		a.RecoveredAt = nil
		r.alerts[k] = a
	default:
		return
	}
	r.dirty[k] = true
}

// up records that k is healthy now: an alert never announced goes without a message; an announced one waits for
// its UP.
func (r *round) up(k key) {
	a, ok := r.alerts[k]
	if !ok {
		return
	}
	if !a.NotifiedDown {
		return // not kept: deleted silently
	}
	r.keep[k] = true
	if a.RecoveredAt == nil {
		now := r.now
		a.RecoveredAt = &now
		r.alerts[k] = a
		r.dirty[k] = true
	}
}

// Run is one round: check every watched module, update the alerts, and send the messages that are due (a message
// Telegram refused is sent again on the next round). It is not safe to run concurrently with itself.
func (w *Watcher) Run(ctx context.Context) error {
	stored, err := w.st.ModuleAlerts().List(ctx)
	if err != nil {
		return fmt.Errorf("alerts: list: %w", err)
	}
	watched, err := w.Watched(ctx)
	if err != nil {
		return err
	}
	r := &round{now: w.now(), alerts: map[key]core.ModuleAlert{}, keep: map[key]bool{}, dirty: map[key]bool{}}
	for _, a := range stored {
		r.alerts[key{a.Module, a.Account}] = a
	}
	for _, id := range watched {
		if err := w.check(ctx, r, id); err != nil {
			return err
		}
	}
	for k, a := range r.alerts {
		var err error
		switch {
		case !r.keep[k]:
			err = w.st.ModuleAlerts().Delete(ctx, k.module, k.account)
			delete(r.alerts, k)
		case r.dirty[k]:
			err = w.st.ModuleAlerts().Put(ctx, a)
		}
		if err != nil {
			return fmt.Errorf("alerts: save: %w", err)
		}
	}
	return w.deliver(ctx, r)
}

// target is a family to check: its account and the person the call names.
type target struct {
	account core.AccountID
	owner   core.PersonID
}

// check asks module id's status for every family that has it on and configured. When no family got an answer the
// module as a whole is down and the families' alerts stay as they are. A module with a person-scoped setup is not
// watched: its status is each person's own, and the hub's call names the owner (its alerts, if any, go silently).
func (w *Watcher) check(ctx context.Context, r *round, id core.ModuleID) error {
	mod, man, err := w.modules.Get(ctx, id)
	if errors.Is(err, core.ErrNotFound) {
		return nil // not deployed: nothing to watch (its alerts went with it)
	}
	if err != nil {
		return fmt.Errorf("alerts: module %s: %w", id, err)
	}
	if man.SetupScope == contract.SetupScopePerson {
		return nil
	}
	targets, err := w.targets(ctx, id)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return nil
	}
	type answer struct {
		ok         bool // the module answered
		configured bool
		healthy    bool
	}
	answers := make([]answer, len(targets))
	answered := false
	if mod.State == core.ModuleRunning {
		for i, t := range targets {
			st, err := w.caller.HubStatus(ctx, id, t.account, t.owner)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				w.log.Debug("alerts: a status call failed", zap.String("module", string(id)),
					zap.String("account", string(t.account)), zap.Error(err))
				continue
			}
			answered = true
			answers[i] = answer{ok: true, configured: st.Configured, healthy: st.Healthy}
		}
	}
	whole := key{id, ""}
	if !answered {
		r.down(whole)
		for k := range r.alerts {
			if k.module == id {
				r.keep[k] = true // unknown while the module does not answer
			}
		}
		return nil
	}
	r.up(whole)
	for i, t := range targets {
		k, a := key{id, t.account}, answers[i]
		switch {
		case !a.ok || a.configured && !a.healthy:
			r.down(k)
		case a.configured:
			r.up(k)
		}
		// configured=false: the family's own setup to finish; any alert of it goes silently.
	}
	return nil
}

// targets are the families with module id switched on and configured, each with the person its status call names:
// the family's oldest owner who may act now (core.Person.Active: not disabled, within their term). The call is the
// hub's own, but the module sees a person of the family, so it is always one the hub would let call status
// themselves; a family without such an owner is not checked. While the oldest owner is active, it is the same person
// as before the watch list existed.
func (w *Watcher) targets(ctx context.Context, id core.ModuleID) ([]target, error) {
	accounts, err := w.st.Accounts().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("alerts: list the accounts: %w", err)
	}
	now := w.now()
	var out []target
	for _, acc := range accounts {
		am, err := w.st.Modules().GetAccountModule(ctx, acc.ID, id)
		if errors.Is(err, core.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("alerts: get a switch: %w", err)
		}
		if !am.Enabled || !am.Configured {
			continue
		}
		people, err := w.st.People().ListByAccount(ctx, acc.ID)
		if err != nil {
			return nil, fmt.Errorf("alerts: list the people of an account: %w", err)
		}
		i := slices.IndexFunc(people, func(p core.Person) bool { return p.Role == core.RoleOwner && p.Active(now) })
		if i < 0 {
			continue
		}
		out = append(out, target{account: acc.ID, owner: people[i].ID})
	}
	return out, nil
}

// deliver sends the DOWN messages that are due and the UP messages, and records each one Telegram took.
func (w *Watcher) deliver(ctx context.Context, r *round) error {
	tg, err := w.st.Settings().Telegram(ctx)
	if errors.Is(err, core.ErrNotFound) || err == nil && (tg.BotToken == "" || tg.ChatID == "") {
		return nil // nowhere to send: the alerts show in the admin UI, and wait
	}
	if err != nil {
		return fmt.Errorf("alerts: the Telegram settings: %w", err)
	}
	keys := make([]key, 0, len(r.alerts))
	for k := range r.alerts {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(x, y key) int {
		return cmp.Or(cmp.Compare(x.module, y.module), cmp.Compare(x.account, y.account))
	})
	var errs []error
	for _, k := range keys {
		a := r.alerts[k]
		var text string
		switch {
		case a.RecoveredAt != nil:
			text = upText(a)
		case !a.NotifiedDown && r.now.Sub(a.DownSince) >= w.opts.After && !wholeDown(r, a):
			text = downText(a)
		default:
			continue
		}
		if err := w.tg.Send(ctx, tg.BotToken, tg.ChatID, text); err != nil {
			errs = append(errs, fmt.Errorf("alerts: send for module %s: %w", a.Module, err))
			continue
		}
		if a.RecoveredAt != nil {
			err = w.st.ModuleAlerts().Delete(ctx, a.Module, a.Account)
		} else {
			a.NotifiedDown = true
			err = w.st.ModuleAlerts().Put(ctx, a)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("alerts: record a sent message: %w", err))
		}
		w.log.Info("alerts: message sent", zap.String("module", string(a.Module)),
			zap.String("account", string(a.Account)), zap.Bool("recovered", a.RecoveredAt != nil))
	}
	return errors.Join(errs...)
}

// wholeDown reports whether a is a family's alert of a module that does not answer at all: its DOWN waits, as the
// module's own alert says it all.
func wholeDown(r *round, a core.ModuleAlert) bool {
	whole, ok := r.alerts[key{a.Module, ""}]
	return a.Account != "" && ok && whole.RecoveredAt == nil
}

// msgTime is the time in a message.
func msgTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") + " UTC" }

func downText(a core.ModuleAlert) string {
	if a.Account == "" {
		return "Family Hub: module " + string(a.Module) + " does not answer since " + msgTime(a.DownSince)
	}
	return "Family Hub: module " + string(a.Module) + " unhealthy for account " + string(a.Account) + " since " +
		msgTime(a.DownSince)
}

func upText(a core.ModuleAlert) string {
	if a.Account == "" {
		return "Family Hub: module " + string(a.Module) + " answers again at " + msgTime(*a.RecoveredAt)
	}
	return "Family Hub: module " + string(a.Module) + " recovered for account " + string(a.Account) + " at " +
		msgTime(*a.RecoveredAt)
}

// Active returns the alerts the admin sees: down for After or longer and not recovered, by module, then account.
func (w *Watcher) Active(ctx context.Context) ([]core.ModuleAlert, error) {
	all, err := w.st.ModuleAlerts().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("alerts: list: %w", err)
	}
	now := w.now()
	return slices.DeleteFunc(all, func(a core.ModuleAlert) bool {
		return a.RecoveredAt != nil || now.Sub(a.DownSince) < w.opts.After
	}), nil
}

// Watched returns the modules the Watcher checks, as the superadmin picked them: none until they do.
func (w *Watcher) Watched(ctx context.Context) ([]core.ModuleID, error) {
	a, err := w.st.Settings().Alerts(ctx)
	if errors.Is(err, core.ErrNotFound) {
		return []core.ModuleID{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("alerts: the alert settings: %w", err)
	}
	if a.Watched == nil {
		return []core.ModuleID{}, nil
	}
	return a.Watched, nil
}

// CleanWatched checks a watch list and returns it sorted, without repeats: module ids only, at most MaxWatched. A
// module that is not installed may be on it; the Watcher skips it while it is not.
func CleanWatched(ids []core.ModuleID) ([]core.ModuleID, error) {
	list := slices.Clone(ids)
	for _, id := range list {
		if !modules.ValidID(id) {
			return nil, fmt.Errorf("%w: watched must hold module ids", ErrInvalid)
		}
	}
	slices.Sort(list)
	list = slices.Compact(list)
	if len(list) > MaxWatched {
		return nil, fmt.Errorf("%w: at most %d watched modules", ErrInvalid, MaxWatched)
	}
	if list == nil {
		list = []core.ModuleID{}
	}
	return list, nil
}

// SetWatched replaces the modules the Watcher checks (CleanWatched). It reports whether the list changed.
func (w *Watcher) SetWatched(ctx context.Context, ids []core.ModuleID) (bool, error) {
	list, err := CleanWatched(ids)
	if err != nil {
		return false, err
	}
	before, err := w.Watched(ctx)
	if err != nil {
		return false, err
	}
	if slices.Equal(before, list) {
		return false, nil
	}
	if err := w.st.Settings().PutAlerts(ctx, core.AlertSettings{Watched: list, UpdatedAt: w.now()}); err != nil {
		return false, fmt.Errorf("alerts: save the alert settings: %w", err)
	}
	return true, nil
}

// TelegramView is what the admin API shows of the Telegram settings: never the token.
type TelegramView struct {
	ChatID   string
	TokenSet bool
}

// TelegramSettings returns the chat id and whether a token is set.
func (w *Watcher) TelegramSettings(ctx context.Context) (TelegramView, error) {
	tg, err := w.st.Settings().Telegram(ctx)
	if errors.Is(err, core.ErrNotFound) {
		return TelegramView{}, nil
	}
	if err != nil {
		return TelegramView{}, fmt.Errorf("alerts: the Telegram settings: %w", err)
	}
	return TelegramView{ChatID: tg.ChatID, TokenSet: tg.BotToken != ""}, nil
}

var (
	// tokenPattern is a Bot API token, e.g. 123456:AAH…; it goes into a URL path, so nothing else passes.
	tokenPattern = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{1,100}$`)
	// chatPattern is a numeric chat id or a public @channel.
	chatPattern = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,32})$`)
)

// SetTelegram changes the settings the way a module setup does: a nil key stays, "" clears, a value replaces. It
// returns the names of the keys it was given ("chat_id", "token"), for the audit.
func (w *Watcher) SetTelegram(ctx context.Context, chatID, token *string) ([]string, error) {
	if chatID != nil && *chatID != "" && !chatPattern.MatchString(*chatID) {
		return nil, fmt.Errorf("%w: chat_id must be a numeric chat id or an @channel", ErrInvalid)
	}
	if token != nil && *token != "" && !tokenPattern.MatchString(*token) {
		return nil, fmt.Errorf("%w: token must be a Telegram bot token (digits, a colon, then letters, digits, _ "+
			"or -)", ErrInvalid)
	}
	tg, err := w.st.Settings().Telegram(ctx)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return nil, fmt.Errorf("alerts: the Telegram settings: %w", err)
	}
	var changed []string
	if chatID != nil {
		tg.ChatID = *chatID
		changed = append(changed, "chat_id")
	}
	if token != nil {
		tg.BotToken = *token
		changed = append(changed, "token")
	}
	if len(changed) == 0 {
		return nil, nil
	}
	tg.UpdatedAt = w.now()
	if err := w.st.Settings().PutTelegram(ctx, tg); err != nil {
		return nil, fmt.Errorf("alerts: save the Telegram settings: %w", err)
	}
	return changed, nil
}

// Send sends text to the superadmin's chat with the saved settings, without a sound when quiet: the other admin alerts
// of the hub (internal/tunnels) go this way. It is ErrNotConfigured without a bot token or a chat id; its error never
// holds the token.
func (w *Watcher) Send(ctx context.Context, text string, quiet bool) error {
	tg, err := w.st.Settings().Telegram(ctx)
	if errors.Is(err, core.ErrNotFound) || err == nil && (tg.BotToken == "" || tg.ChatID == "") {
		return ErrNotConfigured
	}
	if err != nil {
		return fmt.Errorf("alerts: the Telegram settings: %w", err)
	}
	return w.tg.SendQuietly(ctx, tg.BotToken, tg.ChatID, text, quiet)
}

// SendTest sends a test message with the saved settings. Its error never holds the token.
func (w *Watcher) SendTest(ctx context.Context) error {
	tg, err := w.st.Settings().Telegram(ctx)
	if errors.Is(err, core.ErrNotFound) || err == nil && (tg.BotToken == "" || tg.ChatID == "") {
		return ErrNotConfigured
	}
	if err != nil {
		return fmt.Errorf("alerts: the Telegram settings: %w", err)
	}
	return w.tg.Send(ctx, tg.BotToken, tg.ChatID, "Family Hub: test message, the admin alerts reach this chat")
}
