package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
)

// Codes of §5.2 this package answers with.
const (
	codeForbidden = "forbidden"
	codeNotFound  = "not_found"
	codeConflict  = "conflict"
	codeInvalid   = "invalid"
	codeUpstream  = "upstream"
	codeInternal  = "internal"
	// codeModuleOff refuses a login to a person-scoped module switched off or hidden for the account.
	codeModuleOff = "module_off"
	// codeRateLimited is the gatekeeper's code for 429.
	codeRateLimited = "rate_limited"
)

// apiError is an answer of the §5.2 form. The message is English and never holds a secret or module data.
type apiError struct {
	status  int
	code    string
	message string
	module  core.ModuleID // set on upstream failures of one module
}

func (e *apiError) Error() string { return e.message }

func newError(status int, code, message string) *apiError {
	return &apiError{status: status, code: code, message: message}
}

func invalid(message string) *apiError { return newError(http.StatusBadRequest, codeInvalid, message) }

var (
	errNoModule = newError(http.StatusNotFound, codeNotFound, "no such module")
	errInternal = newError(http.StatusInternalServerError, codeInternal, "internal error")
)

func upstream(m core.ModuleID, message string) *apiError {
	return &apiError{status: http.StatusBadGateway, code: codeUpstream, message: message, module: m}
}

type errorJSON struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Module  string `json:"module,omitempty"`
}

// fail answers err in the §5.2 form. Errors it cannot classify are logged and answered 500 internal without their
// text.
func (h *Handler) fail(c *gin.Context, err error) {
	ae := h.classify(err)
	if ae == nil {
		if httpx.ClientGone(c, h.log, err) {
			return
		}
		h.log.Error("admin: request failed", zap.String("method", c.Request.Method), zap.String("route", c.FullPath()),
			zap.Error(err))
		ae = errInternal
	}
	c.AbortWithStatusJSON(ae.status, errorJSON{Error: ae.code, Message: ae.message, Module: string(ae.module)})
}

// failDeployer is fail for the deployer flows: an error that is neither the hub's refusal nor the deployer's is the
// deployer being unreachable, 502 upstream.
func (h *Handler) failDeployer(c *gin.Context, err error) {
	if h.classify(err) == nil {
		if httpx.ClientGone(c, h.log, err) {
			return
		}
		h.log.Warn("admin: the deployer failed", zap.String("route", c.FullPath()), zap.Error(err))
		h.fail(c, newError(http.StatusBadGateway, codeUpstream, "the deployer did not answer"))
		return
	}
	h.fail(c, err)
}

func (h *Handler) classify(err error) *apiError {
	if ae, ok := errors.AsType[*apiError](err); ok {
		return ae
	}
	if de, ok := errors.AsType[*deployclient.Error](err); ok {
		return deployerError(de)
	}
	if ue, ok := errors.AsType[*gateway.UpstreamError](err); ok {
		return upstream(ue.Module, "the module "+string(ue.Module)+" did not answer")
	}
	switch {
	case errors.Is(err, modules.ErrInvalid):
		return invalid(lastPart(err))
	case errors.Is(err, core.ErrNotFound):
		return newError(http.StatusNotFound, codeNotFound, "not found")
	case errors.Is(err, core.ErrConflict):
		return newError(http.StatusConflict, codeConflict, "conflict")
	case errors.Is(err, core.ErrForbidden):
		return newError(http.StatusForbidden, codeForbidden, "forbidden")
	}
	return nil
}

// lastPart is the text of a refusal without the package prefix in front of it.
func lastPart(err error) string {
	msg := err.Error()
	for _, prefix := range []string{"people: ", "modules: ", "auth: "} {
		msg = strings.TrimPrefix(msg, prefix)
	}
	return msg
}

// deployerError maps a refusal of the deployer. Its message names what is wrong and never a secret value.
func deployerError(de *deployclient.Error) *apiError {
	msg := de.Message
	if msg == "" {
		msg = "the deployer refused the request"
	}
	switch de.Status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return invalid(msg)
	case http.StatusNotFound:
		return newError(http.StatusNotFound, codeNotFound, msg)
	case http.StatusConflict:
		return newError(http.StatusConflict, codeConflict, msg)
	case http.StatusForbidden:
		return newError(http.StatusForbidden, codeForbidden, msg)
	}
	return newError(http.StatusBadGateway, codeUpstream, "the deployer failed")
}

// maxBody caps request bodies: secrets are the largest.
const maxBody = 256 << 10

// decode reads a JSON object body into v. An empty body leaves v unchanged; unknown fields are ignored.
func decode(c *gin.Context, v any) error {
	r := c.Request
	if r.Body == nil || r.Body == http.NoBody {
		return nil
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, r.Body, maxBody))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return newError(http.StatusRequestEntityTooLarge, codeInvalid, "the request body is too large")
		}
		return invalid("the request body could not be read")
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return newError(http.StatusUnsupportedMediaType, codeInvalid, "send application/json")
	}
	if body[0] != '{' {
		return invalid("the body must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(v); err != nil {
		if te, ok := errors.AsType[*json.UnmarshalTypeError](err); ok && te.Field != "" {
			return invalid(te.Field + " has the wrong type")
		}
		return invalid("the body is not valid JSON")
	}
	if dec.More() {
		return invalid("the body holds more than one JSON value")
	}
	return nil
}

// timeFormat is RFC 3339 in UTC with milliseconds, as the gatekeeper answers.
const timeFormat = "2006-01-02T15:04:05.000Z07:00"

func rfc3339(t time.Time) string { return t.UTC().Format(timeFormat) }
