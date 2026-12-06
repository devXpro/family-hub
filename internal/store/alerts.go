package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
)

type moduleAlertDoc struct {
	ID           string     `bson:"_id"` // account id + "|" + module id
	Module       string     `bson:"module_id"`
	Account      string     `bson:"account_id"` // empty: the module as a whole
	DownSince    time.Time  `bson:"down_since"`
	NotifiedDown bool       `bson:"notified_down"`
	RecoveredAt  *time.Time `bson:"recovered_at,omitempty"`
}

func (d moduleAlertDoc) toCore() core.ModuleAlert {
	return core.ModuleAlert{Module: core.ModuleID(d.Module), Account: core.AccountID(d.Account),
		DownSince: utc(d.DownSince), NotifiedDown: d.NotifiedDown, RecoveredAt: optTime(d.RecoveredAt)}
}

type moduleAlertStore struct{ s *Store }

// Put inserts the alert or replaces the one of the same (module, account).
func (m moduleAlertStore) Put(ctx context.Context, a core.ModuleAlert) error {
	key := accountModuleKey(a.Account, a.Module)
	return m.s.c(colModuleAlerts).upsert(ctx, key, moduleAlertDoc{ID: key, Module: string(a.Module),
		Account: string(a.Account), DownSince: a.DownSince, NotifiedDown: a.NotifiedDown,
		RecoveredAt: optTime(a.RecoveredAt)})
}

func (m moduleAlertStore) List(ctx context.Context) ([]core.ModuleAlert, error) {
	docs, err := findAll[moduleAlertDoc](ctx, m.s.c(colModuleAlerts), bson.D{},
		bson.D{{Key: "module_id", Value: 1}, {Key: "account_id", Value: 1}})
	if err != nil {
		return nil, err
	}
	out := make([]core.ModuleAlert, len(docs))
	for i, d := range docs {
		out[i] = d.toCore()
	}
	return out, nil
}

// Delete removes the alert of (module, account); a missing one is not an error.
func (m moduleAlertStore) Delete(ctx context.Context, mod core.ModuleID, a core.AccountID) error {
	return m.s.c(colModuleAlerts).deleteMany(ctx, idIs(accountModuleKey(a, mod)))
}

// settingsTelegram is the _id of the Telegram document in hub_settings.
const settingsTelegram = "telegram"

// telegramDoc is the Telegram document. The bot token is kept sealed with the settings key; bot_token, where
// a hub before v1.2.0 kept it in plain text, stays in the document empty, so such a hub reads the document as one
// without a token.
type telegramDoc struct {
	ID             string    `bson:"_id"`
	BotToken       string    `bson:"bot_token"`
	BotTokenSealed string    `bson:"bot_token_sealed,omitempty"`
	ChatID         string    `bson:"chat_id"`
	UpdatedAt      time.Time `bson:"updated_at"`
}

type settingsStore struct{ s *Store }

// Telegram returns the Telegram settings. A plain bot_token is one an older hub wrote, after anything this one
// sealed, so it wins. A sealed token that does not open (the settings key was lost and made again) reads as not set,
// with one warning, so the superadmin can enter it again.
func (st settingsStore) Telegram(ctx context.Context) (core.TelegramSettings, error) {
	d, err := findOne[telegramDoc](ctx, st.s.c(colHubSettings), idIs(settingsTelegram))
	if err != nil {
		return core.TelegramSettings{}, err
	}
	token := d.BotToken
	if token == "" && d.BotTokenSealed != "" {
		token = st.s.openSecret(d.BotTokenSealed)
	}
	return core.TelegramSettings{BotToken: token, ChatID: d.ChatID, UpdatedAt: utc(d.UpdatedAt)}, nil
}

// PutTelegram inserts or replaces the Telegram settings; a bot token is stored sealed only.
func (st settingsStore) PutTelegram(ctx context.Context, t core.TelegramSettings) error {
	d := telegramDoc{ID: settingsTelegram, ChatID: t.ChatID, UpdatedAt: t.UpdatedAt}
	if t.BotToken != "" {
		if st.s.key == nil {
			return errors.New("store: no settings key to seal the bot token")
		}
		sealed, err := st.s.key.seal(t.BotToken)
		if err != nil {
			return err
		}
		d.BotTokenSealed = sealed
	}
	return st.s.c(colHubSettings).upsert(ctx, settingsTelegram, d)
}

// openSecret returns the plain value of a sealed secret of hub_settings, or "" when it does not open.
func (s *Store) openSecret(sealed string) string {
	if s.key != nil {
		if v, err := s.key.open(sealed); err == nil {
			return v
		}
	}
	if !s.unreadable.Swap(true) {
		s.log.Warn("store: the Telegram bot token does not open with " + SettingsKeyFile + "; it reads as not set " +
			"until the superadmin enters it again")
	}
	return ""
}

// sealPlainToken seals a bot token that a hub before v1.2.0 stored in plain text, at every start; once none is left
// it changes nothing. A failure is logged and the start goes on: the plain token still reads, and the next save
// seals it.
func (s *Store) sealPlainToken(ctx context.Context) {
	if s.key == nil {
		return
	}
	c := s.c(colHubSettings)
	d, err := findOne[telegramDoc](ctx, c, idIs(settingsTelegram))
	if errors.Is(err, core.ErrNotFound) {
		return
	}
	if err == nil && d.BotToken == "" {
		return
	}
	var sealed string
	if err == nil {
		sealed, err = s.key.seal(d.BotToken)
	}
	var res *mongo.UpdateResult
	if err == nil {
		// Only the very token read is replaced.
		res, err = c.c.UpdateOne(ctx, bson.D{{Key: "_id", Value: settingsTelegram}, {Key: "bot_token", Value: d.BotToken}},
			bson.D{{Key: "$set", Value: bson.D{{Key: "bot_token", Value: ""}, {Key: "bot_token_sealed", Value: sealed}}}})
	}
	if err != nil {
		msg := err.Error()
		if d.BotToken != "" {
			msg = strings.ReplaceAll(msg, d.BotToken, "<token>") // never log the token, whatever the error quotes
		}
		s.log.Warn("store: cannot seal the plain Telegram bot token; it stays readable and is sealed at the next save",
			zap.String("error", msg))
		return
	}
	if res.MatchedCount == 1 {
		s.log.Info("store: the Telegram bot token is now sealed with " + SettingsKeyFile)
	}
}

// settingsAlerts is the _id of the alert settings document in hub_settings.
const settingsAlerts = "alerts"

type alertSettingsDoc struct {
	ID        string    `bson:"_id"`
	Watched   []string  `bson:"watched"`
	UpdatedAt time.Time `bson:"updated_at"`
}

func (st settingsStore) Alerts(ctx context.Context) (core.AlertSettings, error) {
	d, err := findOne[alertSettingsDoc](ctx, st.s.c(colHubSettings), idIs(settingsAlerts))
	if err != nil {
		return core.AlertSettings{}, err
	}
	out := core.AlertSettings{Watched: make([]core.ModuleID, len(d.Watched)), UpdatedAt: utc(d.UpdatedAt)}
	for i, id := range d.Watched {
		out.Watched[i] = core.ModuleID(id)
	}
	return out, nil
}

func (st settingsStore) PutAlerts(ctx context.Context, a core.AlertSettings) error {
	watched := make([]string, len(a.Watched))
	for i, id := range a.Watched {
		watched[i] = string(id)
	}
	return st.s.c(colHubSettings).upsert(ctx, settingsAlerts, alertSettingsDoc{ID: settingsAlerts, Watched: watched,
		UpdatedAt: a.UpdatedAt})
}
