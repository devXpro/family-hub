package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	gkpeople "github.com/devXpro/mcp-gatekeeper/people"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
)

// Codes of the answers (the hub's {"error": …, "message": …}).
const (
	codeInvalid        = "invalid"
	codeForbidden      = "forbidden"
	codeNotFound       = "not_found"
	codeInternal       = "internal"
	codeRateLimited    = "rate_limited"
	codePushOff        = "push_off"
	codeDeviceTaken    = "device_taken"
	codeTooManyDevices = "too_many_devices"
	codeEnvUnsupported = "env_unsupported"
)

// ntfPattern is a notification id (core.NewID("ntf")).
var ntfPattern = regexp.MustCompile(`^ntf_[a-z2-7]{16}$`)

// maxBody caps the body of a device or switch write.
const maxBody = 16 << 10

// RegisterRoutes implements core.RouteRegistrar. The /api/me routes take any session of the person, through
// RequireViewer, which runs the CSRF checks on writes; the hub's write limit counts them as every /api/me write. The
// public routes take no session.
func (s *Service) RegisterRoutes(r *gin.Engine) {
	me := r.Group("/api/me", httpx.Middleware(gkpeople.NoStore), httpx.Middleware(s.Sessions.RequireViewer))
	me.GET("/devices", s.listDevices)
	me.PUT("/devices/:device", s.putDevice)
	me.PATCH("/devices/:device", s.patchDevice)
	me.DELETE("/devices/:device", s.deleteDevice)
	me.POST("/devices/:device/test", s.testDevice)
	me.GET("/notify", s.getSwitches)
	me.PUT("/notify/:module", s.putSwitch)
	me.GET("/confirms", s.listConfirms)
	me.GET("/confirms/:confirm", s.getMyConfirm)
	me.POST("/confirms/:confirm", s.decideOnWeb)

	pub := r.Group(PublicPrefix, httpx.Middleware(gkpeople.NoStore))
	pub.GET("/calls/:call", s.getCall)
	pub.POST("/calls/:call/answer", s.answerCall(CallAnswered))
	pub.POST("/calls/:call/decline", s.answerCall(CallDeclined))
	pub.GET("/confirms/:confirm", s.getConfirm)
	pub.POST("/confirms/:confirm/answer", s.answerConfirm)
	pub.POST("/devices/:device/tokens", s.deviceTokens)
	pub.DELETE("/devices/:device", s.deviceGone)
}

// apiError is an answer of the hub's error form.
type apiError struct {
	status  int
	code    string
	message string
	wait    time.Duration // Retry-After of a 429
	state   string        // a confirmation's state, in the answer's "state" (409 decided)
}

func (e *apiError) Error() string { return e.message }

func invalid(message string) *apiError {
	return &apiError{status: http.StatusBadRequest, code: codeInvalid, message: message}
}

var (
	errNotFound  = &apiError{status: http.StatusNotFound, code: codeNotFound, message: "not found"}
	errForbidden = &apiError{status: http.StatusForbidden, code: codeForbidden,
		message: "devices register from the app's own session"}
	errPushOff = &apiError{status: http.StatusConflict, code: codePushOff, message: "this hub sends no pushes"}
)

// fail answers err: an *apiError as it says, anything else 500 internal, logged without its request.
func (s *Service) fail(c *gin.Context, err error) {
	var ae *apiError
	if !errors.As(err, &ae) {
		if httpx.ClientGone(c, s.log, err) {
			return
		}
		s.log.Error("notify: request failed", zap.String("method", c.Request.Method), zap.String("route", c.FullPath()),
			zap.Error(err))
		httpx.Error(c, http.StatusInternalServerError, codeInternal, "internal error")
		return
	}
	if ae.wait > 0 {
		c.Header("Retry-After", strconv.Itoa(max(1, int(math.Ceil(ae.wait.Seconds())))))
	}
	if ae.state != "" {
		c.AbortWithStatusJSON(ae.status, gin.H{"error": ae.code, "message": ae.message, "state": ae.state})
		return
	}
	httpx.Error(c, ae.status, ae.code, ae.message)
}

// notFound is the one 404 of the public routes.
func notFound(c *gin.Context) {
	httpx.Error(c, http.StatusNotFound, codeNotFound, "not found")
}

// allowPublic takes the request from its client address's bucket (write: the POST bucket), or answers 429.
func (s *Service) allowPublic(c *gin.Context, write bool) bool {
	ok, wait := s.public.allow(core.ClientIP(c.Request, s.Site.ClientIP), write, s.now())
	if !ok {
		s.fail(c, &apiError{status: http.StatusTooManyRequests, code: codeRateLimited,
			message: "too many requests; try again later", wait: wait})
	}
	return ok
}

// decodeBody reads a JSON object of at most limit bytes into v; unknown fields are ignored.
func decodeBody(c *gin.Context, v any, limit int64) error {
	r := c.Request
	if r.Body == nil {
		return invalid("the body must be a JSON object")
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, r.Body, limit))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return &apiError{status: http.StatusRequestEntityTooLarge, code: codeInvalid,
				message: "the request body is too large"}
		}
		return invalid("the request body could not be read")
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return &apiError{status: http.StatusUnsupportedMediaType, code: codeInvalid, message: "send application/json"}
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' {
		return invalid("the body must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(v); err != nil {
		return invalid("the body is not the expected JSON")
	}
	if dec.More() {
		return invalid("the body holds more than one JSON value")
	}
	return nil
}

// viewer is the signed-in person RequireViewer stored.
func viewer(c *gin.Context) core.Viewer {
	v, _ := core.ViewerFrom(c.Request.Context())
	return v
}

// timeFormat is RFC 3339 in UTC with milliseconds, as the hub answers times.
const timeFormat = "2006-01-02T15:04:05.000Z07:00"

func rfc3339(t time.Time) string { return t.UTC().Format(timeFormat) }

// errTooManyDevices: the person has maxDevices devices.
var errTooManyDevices = &apiError{status: http.StatusConflict, code: codeTooManyDevices,
	message: "a person has at most 8 devices; delete one first"}
