package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/check"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
)

// Resources is what the resources routes serve; *runtime.Sampler is one.
type Resources interface {
	Resources(ctx context.Context, history, watch bool) (deployapi.Resources, error)
	Disk(ctx context.Context) (deployapi.Disk, error)
}

// WithResources serves the resources routes: GET /v1/resources[?history=1][&watch=1], GET /v1/resources/disk and
// POST /v1/disk/clean, which starts the clean job through clean (jobs.Runner.Clean). Without it they do not exist
// (404).
func WithResources(r Resources, clean func() (deployapi.Job, error)) Option {
	return func(s *Server) { s.resources, s.clean = r, clean }
}

// resourceRoutes adds the resources routes.
func (s *Server) resourceRoutes(e *gin.Engine) {
	if s.resources == nil {
		return
	}
	e.GET("/v1/resources", func(c *gin.Context) {
		history, ok := s.queryFlag(c, "history")
		if !ok {
			return
		}
		watch, ok := s.queryFlag(c, "watch") // someone looks at the numbers live: sample fast for a while
		if !ok {
			return
		}
		out, err := s.resources.Resources(c.Request.Context(), history, watch)
		s.reply(c, http.StatusOK, out, err)
	})
	e.GET("/v1/resources/disk", func(c *gin.Context) {
		out, err := s.resources.Disk(c.Request.Context())
		s.reply(c, http.StatusOK, out, err)
	})
	e.POST("/v1/disk/clean", func(c *gin.Context) {
		body, _ := c.Get(bodyKey)
		if data, _ := body.([]byte); len(data) > 0 {
			var none struct{}
			if !s.decode(c, &none) {
				return
			}
		}
		j, err := s.clean()
		if errors.Is(err, jobs.ErrBusy) {
			c.JSON(http.StatusConflict, deployapi.Error{Error: "busy", Message: err.Error()})
			return
		}
		s.reply(c, http.StatusAccepted, j, err)
	})
}

// queryFlag reads a flag of the query that is "1" or absent; anything else fails the request (400).
func (s *Server) queryFlag(c *gin.Context, name string) (on, ok bool) {
	switch c.Query(name) {
	case "":
		return false, true
	case "1":
		return true, true
	default:
		s.fail(c, fmt.Errorf("%w: %s must be 1 or absent", check.ErrInvalid, name))
		return false, false
	}
}
