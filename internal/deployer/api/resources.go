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
	Resources(ctx context.Context, history bool) (deployapi.Resources, error)
	Disk(ctx context.Context) (deployapi.Disk, error)
}

// WithResources serves the resources routes: GET /v1/resources[?history=1], GET /v1/resources/disk and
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
		var history bool
		switch c.Query("history") {
		case "":
		case "1":
			history = true
		default:
			s.fail(c, fmt.Errorf("%w: history must be 1 or absent", check.ErrInvalid))
			return
		}
		out, err := s.resources.Resources(c.Request.Context(), history)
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
