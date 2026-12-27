package httpx

import (
	"context"
	"errors"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// StatusClientClosed is the status the request log shows for a request whose client went away before the answer
// (nginx's 499). Nothing reads it: the client is gone.
const StatusClientClosed = 499

// ClientGone reports whether the client of c went away: the request's context is cancelled because the client closed
// the connection or navigated away. Then it ends the request with StatusClientClosed and no body, and returns true. An
// err that is context.Canceled is the echo of that abort, logged at debug only; any other err came back after the
// client left but is a failure of the hub all the same (a store's or a module's), logged at warn. Error helpers call it
// before they log an error and answer 500.
func ClientGone(c *gin.Context, log *zap.Logger, err error) bool {
	if !errors.Is(c.Request.Context().Err(), context.Canceled) {
		return false
	}
	fields := []zap.Field{zap.String("method", c.Request.Method), zap.String("route", c.FullPath()), zap.Error(err)}
	if errors.Is(err, context.Canceled) {
		log.Debug("the client went away", fields...)
	} else {
		log.Warn("a request failed after its client went away", fields...)
	}
	c.AbortWithStatus(StatusClientClosed)
	return true
}
