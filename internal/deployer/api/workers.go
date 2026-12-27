package api

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/deployapi"
)

// Workers is what the worker routes serve; *runtime.Runtime is one. Errors follow the API's mapping: a bad request
// is check.ErrInvalid (400), a worker that cannot start now core.ErrConflict (409, the message says why).
type Workers interface {
	CreateWorker(ctx context.Context, req deployapi.WorkerRequest) (deployapi.WorkerStarted, error)
	DeleteWorker(ctx context.Context, id string) error
	Workers(ctx context.Context) ([]deployapi.WorkerInfo, error)
}

// Option changes a Server before its routes are made.
type Option func(*Server)

// WithWorkers serves the worker routes with w: POST /v1/workers, GET /v1/workers, DELETE /v1/workers/{id}. Without
// it they do not exist (404).
func WithWorkers(w Workers) Option { return func(s *Server) { s.workers = w } }

// workerRoutes adds the worker routes. Their bodies carry a worker's token: like every body here, never logged.
func (s *Server) workerRoutes(e *gin.Engine) {
	if s.workers == nil {
		return
	}
	e.POST("/v1/workers", func(c *gin.Context) {
		var req deployapi.WorkerRequest
		if !s.decode(c, &req) {
			return
		}
		out, err := s.workers.CreateWorker(c.Request.Context(), req)
		s.reply(c, http.StatusCreated, out, err)
	})
	e.GET("/v1/workers", func(c *gin.Context) {
		out, err := s.workers.Workers(c.Request.Context())
		s.reply(c, http.StatusOK, out, err)
	})
	// The worker's id is :worker, not :id: the request log names :id the module.
	e.DELETE("/v1/workers/:worker", func(c *gin.Context) {
		if err := s.workers.DeleteWorker(c.Request.Context(), c.Param("worker")); err != nil {
			s.fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}
