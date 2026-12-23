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
// the connection or navigated away. Then err, whatever it is, is the echo of that abort and not a failure of the hub:
// ClientGone logs it at debug only, ends the request with StatusClientClosed and no body, and returns true. Error
// helpers call it before they log an error and answer 500.
func ClientGone(c *gin.Context, log *zap.Logger, err error) bool {
	if !errors.Is(c.Request.Context().Err(), context.Canceled) {
		return false
	}
	log.Debug("the client went away", zap.String("method", c.Request.Method), zap.String("route", c.FullPath()),
		zap.Error(err))
	c.AbortWithStatus(StatusClientClosed)
	return true
}
