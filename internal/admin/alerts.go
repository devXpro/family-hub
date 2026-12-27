package admin

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/core"
)

// ActionTelegram audits a change of the alerts' Telegram settings: the names of the keys changed, never a value.
const ActionTelegram = "alerts.telegram"

// ActionWatched audits a change of the watched modules, with the new list of module ids.
const ActionWatched = "alerts.watched"

// alertJSON is an active alert of a kind (alerts.Kind*): of a watched module, the module, the account id (none when the
// module as a whole does not answer) and since when; of a container near its memory limit, its module (none for the
// hub's own), role, name and share of the limit; of the disk, its free share. Nothing more passes (docs/SECURITY.md,
// "The no-data-path rule"): never a person's or a family's name.
type alertJSON struct {
	Kind        string         `json:"kind"`
	Module      core.ModuleID  `json:"module,omitempty"`
	Account     core.AccountID `json:"account,omitempty"`
	Role        string         `json:"role,omitempty"`
	Container   string         `json:"container,omitempty"`
	Percent     int            `json:"percent,omitempty"`
	FreePercent *int           `json:"free_percent,omitempty"`
	Since       string         `json:"since"`
}

// listAlerts is GET /api/admin/alerts[?kinds=all]: the active alerts of the watched modules; with kinds=all the resource
// alerts follow. The plain call keeps to the module alerts, which is all the released apps can read: they decode every
// item as a module's.
func (h *Handler) listAlerts(c *gin.Context) {
	var all bool
	switch c.Query("kinds") {
	case "":
	case "all":
		all = true
	default:
		h.fail(c, invalid("kinds must be all or absent"))
		return
	}
	list, err := h.Alerts.Active(c.Request.Context())
	if err != nil {
		h.fail(c, err)
		return
	}
	var res []alerts.ResourceAlert
	if all {
		res = h.Alerts.ActiveResources()
	}
	out := make([]alertJSON, 0, len(list)+len(res))
	for _, a := range list {
		out = append(out, alertJSON{Kind: alerts.KindModule, Module: a.Module, Account: a.Account,
			Since: rfc3339(a.DownSince)})
	}
	for _, a := range res {
		j := alertJSON{Kind: a.Kind, Module: a.Module, Role: a.Role, Container: a.Container, Percent: a.Percent,
			Since: rfc3339(a.Since)}
		if a.Kind == alerts.KindDisk {
			j.FreePercent = &a.FreePercent
		}
		out = append(out, j)
	}
	c.JSON(http.StatusOK, out)
}

// telegramJSON is the alerts' settings: where the messages go and which modules are watched.
type telegramJSON struct {
	ChatID   string          `json:"chat_id"`
	TokenSet bool            `json:"token_set"`
	Watched  []core.ModuleID `json:"watched"`
}

// telegramBody is a PUT of the alerts' settings: an absent key stays; for chat_id and token "" clears and a value
// replaces; watched replaces the list ([] watches nothing).
type telegramBody struct {
	ChatID  *string          `json:"chat_id"`
	Token   *string          `json:"token"`
	Watched *[]core.ModuleID `json:"watched"`
}

// getTelegram is GET /api/admin/alerts/telegram → {chat_id, token_set, watched}: never the token.
func (h *Handler) getTelegram(c *gin.Context) {
	ctx := c.Request.Context()
	v, err := h.Alerts.TelegramSettings(ctx)
	if err != nil {
		h.fail(c, err)
		return
	}
	watched, err := h.Alerts.Watched(ctx)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, telegramJSON{ChatID: v.ChatID, TokenSet: v.TokenSet, Watched: watched})
}

// putTelegram is PUT /api/admin/alerts/telegram (step-up) → {chat_id, token_set, watched}. The audit keeps the key
// names of the Telegram settings and the new watch list. Every value is checked before anything is saved.
func (h *Handler) putTelegram(c *gin.Context) {
	var body telegramBody
	if err := decode(c, &body); err != nil {
		h.fail(c, err)
		return
	}
	ctx := c.Request.Context()
	if body.Watched != nil {
		if _, err := alerts.CleanWatched(*body.Watched); err != nil {
			h.failAlerts(c, err)
			return
		}
	}
	changed, err := h.Alerts.SetTelegram(ctx, body.ChatID, body.Token)
	if err != nil {
		h.failAlerts(c, err)
		return
	}
	if len(changed) > 0 {
		h.audit(c, core.AuditEntry{Actor: viewer(c).Person.ID, Action: ActionTelegram, Target: "telegram",
			Detail: map[string]string{"fields": strings.Join(changed, ",")}})
	}
	if body.Watched != nil {
		moved, err := h.Alerts.SetWatched(ctx, *body.Watched)
		if err != nil {
			h.failAlerts(c, err)
			return
		}
		if moved {
			list, _ := alerts.CleanWatched(*body.Watched)
			ids := make([]string, len(list))
			for i, id := range list {
				ids[i] = string(id)
			}
			h.audit(c, core.AuditEntry{Actor: viewer(c).Person.ID, Action: ActionWatched, Target: "alerts",
				Detail: map[string]string{"modules": strings.Join(ids, ",")}})
		}
	}
	h.getTelegram(c)
}

// failAlerts answers an error of the alerts' settings: a refused value is 400 invalid.
func (h *Handler) failAlerts(c *gin.Context, err error) {
	if errors.Is(err, alerts.ErrInvalid) {
		h.fail(c, invalid(strings.TrimPrefix(err.Error(), "invalid: ")))
		return
	}
	h.fail(c, err)
}

// testTelegram is POST /api/admin/alerts/telegram/test → 204 once Telegram took the test message; 400 without
// settings; 502 with the Bot API's refusal, which never holds the token.
func (h *Handler) testTelegram(c *gin.Context) {
	err := h.Alerts.SendTest(c.Request.Context())
	switch {
	case errors.Is(err, alerts.ErrNotConfigured):
		h.fail(c, invalid("set the bot token and the chat id first"))
	case err != nil:
		h.fail(c, newError(http.StatusBadGateway, codeUpstream, "Telegram did not take the message: "+
			clip(err.Error(), 300)))
	default:
		noContent(c)
	}
}
