package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// TunnelService serves the hub's WireGuard tunnels (docs/SECURITY.md §5, "Tunnels"); *runtime.Runtime is one.
type TunnelService interface {
	// PutTunnels keeps a desired state: tunnel.ErrInvalid for one refused whole, core.ErrConflict for one older than
	// the state kept or another state under its generation.
	PutTunnels(ctx context.Context, s tunnel.State) (tunnel.Ack, error)
	Tunnels(ctx context.Context) tunnel.Status
	// CheckTunnel runs the exit check: core.ErrNotFound for an unknown tunnel.
	CheckTunnel(ctx context.Context, id string) (tunnel.Check, error)
}

// SetTunnels serves the tunnels' endpoints with ts; without it they answer 404, as an unknown endpoint.
func (s *Server) SetTunnels(ts TunnelService) { s.tunnels = ts }

// tunnelsParams takes the TunnelService when the graph has one.
type tunnelsParams struct {
	fx.In
	Server  *Server
	Tunnels TunnelService `optional:"true"`
}

// withTunnels is api.Module's hook for the tunnels.
var withTunnels = fx.Invoke(func(p tunnelsParams) {
	if p.Tunnels != nil {
		p.Server.SetTunnels(p.Tunnels)
	}
})

// tunnelRoutes are the tunnels' endpoints:
//
//	PUT  /v1/tunnels             the desired state, a full replace: 200 {"generation": N} once it is kept
//	GET  /v1/tunnels             the status
//	POST /v1/tunnels/{id}/check  one exit check through the tunnel
func (s *Server) tunnelRoutes(e *gin.Engine) {
	e.PUT("/v1/tunnels", func(c *gin.Context) {
		if s.tunnels == nil {
			s.noTunnels(c)
			return
		}
		var req tunnel.State
		if !s.decode(c, &req) {
			return
		}
		ack, err := s.tunnels.PutTunnels(c.Request.Context(), req)
		s.replyTunnel(c, ack, err)
	})
	e.GET("/v1/tunnels", func(c *gin.Context) {
		if s.tunnels == nil {
			s.noTunnels(c)
			return
		}
		c.JSON(http.StatusOK, s.tunnels.Tunnels(c.Request.Context()))
	})
	e.POST("/v1/tunnels/:id/check", func(c *gin.Context) {
		if s.tunnels == nil {
			s.noTunnels(c)
			return
		}
		res, err := s.tunnels.CheckTunnel(c.Request.Context(), c.Param("id"))
		s.replyTunnel(c, res, err)
	})
}

func (s *Server) noTunnels(c *gin.Context) {
	c.JSON(http.StatusNotFound, deployapi.Error{Error: "not_found", Message: "no such endpoint"})
}

// replyTunnel answers like reply; a state refused whole is 400 with the tunnel package's message, which never holds
// a key.
func (s *Server) replyTunnel(c *gin.Context, v any, err error) {
	if errors.Is(err, tunnel.ErrInvalid) {
		c.JSON(http.StatusBadRequest, deployapi.Error{Error: "invalid", Message: err.Error()})
		return
	}
	s.reply(c, http.StatusOK, v, err)
}
