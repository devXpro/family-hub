package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/sealed"
)

// FormRefusal is a module's refusal of a form (docs/CONTRACT.md, "Forms"): to open it now (GET) or to take what the
// person sent (POST), a 4xx but 401 with {"error","message","field"?}. The refusal is contract.ParseFormRefusal's:
// the message cleaned and cut, an error that is no code dropped, a field the form does not have dropped.
type FormRefusal struct {
	Module core.ModuleID
	Status int
	contract.FormRefusal
}

func (e *FormRefusal) Error() string {
	return fmt.Sprintf("module %s: refused the form with status %d", e.Module, e.Status)
}

// Form asks module m what form id (the manifest's form) needs now for the viewer: GET /hub/v1/forms/{form} with scope
// form, the query naming the action that opened it (section, row and action, in this order, section and row empty
// for an action of the document), and lang in Accept-Language. The answer is checked with contract.ParseFormState,
// and a key it keeps with sealed.CheckKey. A refusal is a *FormRefusal; a module that is down, slow, or answers
// anything else is an *UpstreamError, as for Tab.
func (c *Caller) Form(ctx context.Context, m core.ModuleID, v core.Viewer, lang, id string, form contract.Form,
	opener contract.TabActionRequest) (contract.FormState, error) {
	who, err := viewerSubject(v)
	if err != nil {
		return contract.FormState{}, err
	}
	if !contract.ValidTabActionRequest(opener) {
		return contract.FormState{}, errors.New("gateway: not the ids of a tab action")
	}
	// The ids match ^[A-Za-z0-9._:-]{1,128}$ or are empty, so they need no escaping in a query.
	hc := hubCall{lvl: zapcore.InfoLevel, scope: contract.ScopeForm, method: http.MethodGet, path: contract.FormPath(id),
		query: "section=" + opener.Section + "&row=" + opener.Row + "&action=" + opener.Action, lang: lang,
		limit: contract.FormMaxStateBytes}
	a, err := c.tabCall(ctx, m, who, hc)
	if err != nil {
		return contract.FormState{}, err
	}
	switch {
	case a.status == http.StatusOK:
		st, err := contract.ParseFormState(a.body, form)
		if err == nil && st.Key != nil {
			if kerr := sealed.CheckKey(*st.Key); kerr != nil {
				err = errors.New("a sealing key no client may seal to")
			}
		}
		if err != nil {
			return contract.FormState{}, c.failTab(m, who, hc.scope, &UpstreamError{Module: m, Status: a.status, Err: err})
		}
		return st, nil
	case refusalStatus(a.status):
		return contract.FormState{}, c.formRefusal(m, who, a, form)
	}
	return contract.FormState{}, c.failTab(m, who, hc.scope, &UpstreamError{Module: m, Status: a.status})
}

// FormSubmit sends module m what the viewer filled in form id: POST /hub/v1/forms/{form} with scope form, body
// contract.FormRequest, and lang in Accept-Language. The caller has checked the values against the form; FormSubmit
// checks only the ids. A 200 answer is a contract.TabActionResult, checked as a tab action's; a refusal is a
// *FormRefusal; anything else an *UpstreamError. Nothing of the values is logged.
func (c *Caller) FormSubmit(ctx context.Context, m core.ModuleID, v core.Viewer, lang, id string, form contract.Form,
	req contract.FormRequest) (contract.TabActionResult, error) {
	who, err := viewerSubject(v)
	if err != nil {
		return contract.TabActionResult{}, err
	}
	if !contract.ValidTabActionRequest(contract.TabActionRequest{Section: req.Section, Row: req.Row, Action: req.Action}) {
		return contract.TabActionResult{}, errors.New("gateway: not the ids of a tab action")
	}
	if req.Values == nil {
		req.Values = map[string]string{} // {} on the wire, never null
	}
	body, err := json.Marshal(req)
	if err != nil {
		return contract.TabActionResult{}, errors.New("gateway: encode the form")
	}
	hc := hubCall{lvl: zapcore.InfoLevel, scope: contract.ScopeForm, method: http.MethodPost, path: contract.FormPath(id),
		body: body, lang: lang, limit: contract.TabMaxDocumentBytes}
	a, err := c.tabCall(ctx, m, who, hc)
	clear(body)
	if err != nil {
		return contract.TabActionResult{}, err
	}
	switch {
	case a.status == http.StatusOK:
		return c.actionResult(m, who, hc.scope, a)
	case refusalStatus(a.status):
		return contract.TabActionResult{}, c.formRefusal(m, who, a, form)
	}
	return contract.TabActionResult{}, c.failTab(m, who, hc.scope, &UpstreamError{Module: m, Status: a.status})
}

// formRefusal reads a module's 4xx (not 401) answer to a form call: a *FormRefusal, or an *UpstreamError when it has
// no message.
func (c *Caller) formRefusal(m core.ModuleID, who subject, a tabAnswer, form contract.Form) error {
	if r, ok := contract.ParseFormRefusal(a.body, form); ok {
		return &FormRefusal{Module: m, Status: a.status, FormRefusal: r}
	}
	return c.failTab(m, who, contract.ScopeForm, &UpstreamError{Module: m, Status: a.status,
		Err: errors.New("a 4xx answer without a {\"error\",\"message\"} body")})
}
