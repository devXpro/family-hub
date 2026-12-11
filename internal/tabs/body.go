package tabs

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/gin-gonic/gin"
)

// decodeBody reads the JSON object body of a tab action (at most maxActionBody bytes) into v and answers the error
// itself, reporting false. Unknown fields are ignored; the body must be application/json, so that a plain HTML form
// cannot send it.
func decodeBody(c *gin.Context, v any) bool { return decodeBodyMax(c, v, maxActionBody) }

// decodeBodyMax is decodeBody for a body of at most limit bytes.
func decodeBodyMax(c *gin.Context, v any, limit int64) bool {
	r := c.Request
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		fail(c, http.StatusUnsupportedMediaType, codeInvalid, "send application/json")
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, r.Body, limit))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			fail(c, http.StatusRequestEntityTooLarge, codeInvalid, "the request body is too large")
			return false
		}
		fail(c, http.StatusBadRequest, codeInvalid, "the request body could not be read")
		return false
	}
	if len(raw) == 0 || raw[0] != '{' {
		fail(c, http.StatusBadRequest, codeInvalid, "the body must be a JSON object")
		return false
	}
	if err := json.Unmarshal(raw, v); err != nil {
		fail(c, http.StatusBadRequest, codeInvalid, "the body is not valid JSON")
		return false
	}
	return true
}
