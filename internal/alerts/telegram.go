package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultTelegramBase is the Bot API's address.
const DefaultTelegramBase = "https://api.telegram.org"

// sendTimeout bounds one sendMessage call.
const sendTimeout = 15 * time.Second

// Telegram sends messages through the Bot API: POST {base}/bot<token>/sendMessage {chat_id, text}. The token is in
// the URL, so every error it returns has the token cut out (Go's *url.Error quotes the URL).
type Telegram struct {
	base   string
	client *http.Client
}

// NewTelegram returns a Telegram client for the Bot API at base ("" is DefaultTelegramBase); tests pass a fake one.
func NewTelegram(base string) *Telegram {
	if base == "" {
		base = DefaultTelegramBase
	}
	return &Telegram{base: strings.TrimRight(base, "/"), client: &http.Client{Timeout: sendTimeout}}
}

type sendMessage struct {
	ChatID string `json:"chat_id"`
	Text   string `json:"text"`
	// DisableNotification delivers the message without a sound (a "restored" of a tunnel).
	DisableNotification bool `json:"disable_notification,omitempty"`
}

type botAnswer struct {
	OK          bool   `json:"ok"`
	Description string `json:"description"`
}

// Send sends text to chatID with the bot of token. A refusal names the Bot API's status and description; no error
// holds the token.
func (t *Telegram) Send(ctx context.Context, token, chatID, text string) error {
	return t.SendQuietly(ctx, token, chatID, text, false)
}

// SendQuietly is Send, without a sound when quiet.
func (t *Telegram) SendQuietly(ctx context.Context, token, chatID, text string, quiet bool) error {
	if err := t.send(ctx, token, chatID, text, quiet); err != nil {
		return errors.New(scrub(err.Error(), token))
	}
	return nil
}

func (t *Telegram) send(ctx context.Context, token, chatID, text string, quiet bool) error {
	body, err := json.Marshal(sendMessage{ChatID: chatID, Text: text, DisableNotification: quiet})
	if err != nil {
		return fmt.Errorf("telegram: encode the message: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/bot"+token+"/sendMessage",
		bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("telegram: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram: %w", err)
	}
	defer resp.Body.Close()
	var answer botAnswer
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&answer) // a broken answer is a refusal below
	if resp.StatusCode/100 != 2 || !answer.OK {
		msg := fmt.Sprintf("telegram: the Bot API answered %d", resp.StatusCode)
		if d := clip(answer.Description, 200); d != "" {
			msg += ": " + d
		}
		return errors.New(msg)
	}
	return nil
}

// scrub cuts token, as is and as a URL path escapes it, out of msg.
func scrub(msg, token string) string {
	if token == "" {
		return msg
	}
	for _, s := range []string{token, url.PathEscape(token), url.QueryEscape(token)} {
		msg = strings.ReplaceAll(msg, s, "<token>")
	}
	return msg
}

// clip cuts s to at most n bytes without splitting a character.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
