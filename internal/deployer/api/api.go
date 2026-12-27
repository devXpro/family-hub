// Package api is the deployer's HTTP API on a unix socket.
//
// Every request carries X-Hub-Deploy, an EdDSA JWT the hub signs with deploy.key: the deployer verifies it with
// the hub's deploy.pub, checks that it was made for this method, target and body, and refuses a jti it has seen.
// Requests without a valid token get 401 whatever their path, so the API cannot be explored without the key.
// The socket only reads the allowlist; nothing here changes it.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/check"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
)

// MaxBodyBytes caps a request body.
const MaxBodyBytes = 1 << 20

const bodyKey = "fh.body"

// Service is what the API serves; *jobs.Runner is one.
type Service interface {
	Modules() []deployapi.ModuleInfo
	Module(id string) (deployapi.ModuleInfo, error)
	Release(ctx context.Context, id string, refresh bool) (deployapi.Release, error)
	Plan(ctx context.Context, req deployapi.PlanRequest) (deployapi.PlanResponse, error)
	Deploy(id string, req deployapi.DeployRequest) (deployapi.Job, error)
	Rollback(id string) (deployapi.Job, error)
	Start(id string) (deployapi.Job, error)
	Stop(id string) (deployapi.Job, error)
	Remove(id string, wipeData bool) (deployapi.Job, error)
	SetSecrets(ctx context.Context, id string, values map[string]string) error
	Job(id string) (deployapi.Job, error)
	Allowlist() ([]string, error)
}

// Config of the API.
type Config struct {
	Socket    string // where to listen; deployapi.DefaultSocket in the stack
	SocketGID int    // the group the socket is given, shared with the hub; -1 leaves it alone
	DeployPub string // the hub's deploy.pub (PKIX PEM)
}

// Server is the deployer's API.
type Server struct {
	cfg     Config
	svc     Service
	workers Workers // nil: no worker routes (workers.go)
	log     *zap.Logger
	auth    *verifier
	handler http.Handler
	srv     *http.Server
	tunnels TunnelService // tunnels.go; nil: the tunnels' endpoints answer 404
	// resources.go; nil: the resources' endpoints answer 404
	resources Resources
	clean     func() (deployapi.Job, error)
}

// New returns a Server; Start listens.
func New(cfg Config, svc Service, log *zap.Logger, opts ...Option) *Server {
	s := &Server{cfg: cfg, svc: svc, log: log, auth: newVerifier(cfg.DeployPub, time.Now)}
	for _, o := range opts {
		o(s)
	}
	s.handler = s.engine()
	return s
}

// moduleParams are what Module needs; Workers is optional.
type moduleParams struct {
	fx.In
	Config    Config
	Runner    *jobs.Runner
	Log       *zap.Logger
	Lifecycle fx.Lifecycle
	Workers   Workers   `optional:"true"`
	Resources Resources `optional:"true"`
}

// Module provides *Server and runs it with the app; with a Workers in the graph it serves the worker routes too.
var Module = fx.Module("api",
	fx.Provide(func(p moduleParams) *Server {
		var opts []Option
		if p.Workers != nil {
			opts = append(opts, WithWorkers(p.Workers))
		}
		if p.Resources != nil {
			opts = append(opts, WithResources(p.Resources, p.Runner.Clean))
		}
		s := New(p.Config, p.Runner, p.Log.Named("api"), opts...)
		p.Lifecycle.Append(fx.Hook{OnStart: s.Start, OnStop: s.Stop})
		return s
	}),
	fx.Invoke(func(*Server) {}),
	withTunnels,
)

// Handler is the API without the socket, for tests.
func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) engine() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	e := gin.New()
	e.RedirectTrailingSlash = false
	e.RedirectFixedPath = false
	e.UseRawPath = true // route on the path as signed: an escaped "/" stays inside its segment
	e.Use(s.recover, s.requestLog, s.authenticate)

	e.GET("/v1/modules", func(c *gin.Context) { c.JSON(http.StatusOK, s.svc.Modules()) })
	e.GET("/v1/modules/:id", func(c *gin.Context) {
		m, err := s.svc.Module(c.Param("id"))
		s.reply(c, http.StatusOK, m, err)
	})
	// The latest release of the module's repo against the version that runs; ?refresh=1 reads the repo
	// again instead of taking the read of the last minute.
	e.GET("/v1/modules/:id/release", func(c *gin.Context) {
		var refresh bool
		switch c.Query("refresh") {
		case "":
		case "1":
			refresh = true
		default:
			s.fail(c, fmt.Errorf("%w: refresh must be 1 or absent", check.ErrInvalid))
			return
		}
		rel, err := s.svc.Release(c.Request.Context(), c.Param("id"), refresh)
		s.reply(c, http.StatusOK, rel, err)
	})
	e.POST("/v1/plan", func(c *gin.Context) {
		var req deployapi.PlanRequest
		if !s.decode(c, &req) {
			return
		}
		resp, err := s.svc.Plan(c.Request.Context(), req)
		s.reply(c, http.StatusOK, resp, err)
	})
	e.POST("/v1/modules/:id/deploy", func(c *gin.Context) {
		var req deployapi.DeployRequest
		if !s.decode(c, &req) {
			return
		}
		j, err := s.svc.Deploy(c.Param("id"), req)
		s.reply(c, http.StatusAccepted, j, err)
	})
	e.POST("/v1/modules/:id/rollback", s.job(s.svc.Rollback))
	e.POST("/v1/modules/:id/start", s.job(s.svc.Start))
	e.POST("/v1/modules/:id/stop", s.job(s.svc.Stop))
	e.DELETE("/v1/modules/:id", func(c *gin.Context) {
		var wipe bool
		switch c.Query("data") {
		case "keep":
		case "wipe":
			wipe = true
		default:
			s.fail(c, fmt.Errorf("%w: data must be keep or wipe", check.ErrInvalid))
			return
		}
		j, err := s.svc.Remove(c.Param("id"), wipe)
		s.reply(c, http.StatusAccepted, j, err)
	})
	e.PUT("/v1/modules/:id/secrets", func(c *gin.Context) {
		var req deployapi.SecretsRequest
		if !s.decode(c, &req) {
			return
		}
		if err := s.svc.SetSecrets(c.Request.Context(), c.Param("id"), req.Values); err != nil {
			s.fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
	e.GET("/v1/jobs/:job", func(c *gin.Context) {
		j, err := s.svc.Job(c.Param("job"))
		s.reply(c, http.StatusOK, j, err)
	})
	e.GET("/v1/allowlist", func(c *gin.Context) {
		patterns, err := s.svc.Allowlist()
		s.reply(c, http.StatusOK, deployapi.Allowlist{Patterns: patterns}, err)
	})
	s.tunnelRoutes(e)
	s.workerRoutes(e)
	s.resourceRoutes(e)
	e.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, deployapi.Error{Error: "not_found", Message: "no such endpoint"})
	})
	return e
}

func (s *Server) job(fn func(id string) (deployapi.Job, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		j, err := fn(c.Param("id"))
		s.reply(c, http.StatusAccepted, j, err)
	}
}

// authenticate reads the body (at most MaxBodyBytes) and verifies X-Hub-Deploy before any route runs.
func (s *Server) authenticate(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, MaxBodyBytes+1))
	if err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, deployapi.Error{Error: "invalid", Message: "cannot read the body"})
		return
	}
	if len(body) > MaxBodyBytes {
		c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, deployapi.Error{Error: "invalid", Message: "the body is too large"})
		return
	}
	if err := s.auth.verify(c.Request, body); err != nil {
		s.log.Warn("refused a request", zap.String("method", c.Request.Method), zap.String("path", c.Request.URL.Path),
			zap.String("reason", err.Error()))
		c.AbortWithStatusJSON(http.StatusUnauthorized, deployapi.Error{Error: "unauthorized", Message: "a valid " + deployapi.AuthHeader + " is required"})
		return
	}
	c.Set(bodyKey, body)
	c.Next()
}

// decode reads the verified body as JSON strictly: unknown fields and trailing data are errors.
func (s *Server) decode(c *gin.Context, v any) bool {
	body, _ := c.Get(bodyKey)
	data, _ := body.([]byte)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.More() {
		err = errors.New("trailing data")
	}
	if err != nil {
		s.fail(c, fmt.Errorf("%w: the body: %v", check.ErrInvalid, err)) //nolint:errorlint // the decoder's text only
		return false
	}
	return true
}

func (s *Server) reply(c *gin.Context, status int, v any, err error) {
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(status, v)
}

// fail answers an error. Messages of client errors are the deployer's own and never hold secret values; anything
// else is logged and answered as "internal".
func (s *Server) fail(c *gin.Context, err error) {
	status, code := http.StatusInternalServerError, "internal"
	var unavailable interface{ Unavailable() bool }
	switch {
	case errors.As(err, &unavailable) && unavailable.Unavailable():
		status, code = http.StatusServiceUnavailable, "unavailable"
	case errors.Is(err, check.ErrInvalid):
		status, code = http.StatusBadRequest, "invalid"
	case errors.Is(err, core.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, core.ErrConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, core.ErrForbidden):
		status, code = http.StatusForbidden, "forbidden"
	}
	if status == http.StatusInternalServerError {
		s.log.Error("request failed", zap.String("path", c.FullPath()), zap.Error(err))
		c.JSON(status, deployapi.Error{Error: code, Message: "internal error"})
		return
	}
	c.JSON(status, deployapi.Error{Error: code, Message: err.Error()})
}

func (s *Server) recover(c *gin.Context) {
	defer func() {
		if v := recover(); v != nil {
			s.log.Error("panic in a request", zap.String("path", c.FullPath()), zap.Any("panic", v))
			c.AbortWithStatusJSON(http.StatusInternalServerError, deployapi.Error{Error: "internal", Message: "internal error"})
		}
	}()
	c.Next()
}

// requestLog logs one line per request: no bodies, headers or query values.
func (s *Server) requestLog(c *gin.Context) {
	start := time.Now()
	c.Next()
	route := c.FullPath()
	if route == "" {
		route = "unknown"
	}
	s.log.Info("request", zap.String("method", c.Request.Method), zap.String("route", route),
		zap.String("module", c.Param("id")), zap.Int("status", c.Writer.Status()), zap.Duration("took", time.Since(start)))
}

// Start listens on the socket: mode 0660, given to SocketGID when that is set. A stale socket of an earlier run is
// replaced; a socket that still answers means another deployer runs, and Start refuses to run beside it.
func (s *Server) Start(context.Context) error {
	if err := prepareSocket(s.cfg.Socket); err != nil {
		return err
	}
	ln, err := listen(s.cfg.Socket, s.cfg.SocketGID)
	if err != nil {
		return err
	}
	errLog, _ := zap.NewStdLogAt(s.log, zap.WarnLevel)
	s.srv = &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		WriteTimeout:      10 * time.Minute, // a plan clones a repo
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          errLog,
	}
	go func() {
		if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Error("the API stopped", zap.Error(err))
		}
	}()
	s.log.Info("listening", zap.String("socket", s.cfg.Socket))
	return nil
}

// Stop stops taking requests and removes the socket.
func (s *Server) Stop(ctx context.Context) error {
	if s.srv == nil {
		return nil
	}
	err := s.srv.Shutdown(ctx)
	_ = os.Remove(s.cfg.Socket)
	return err
}

// listen makes the socket at path, mode 0660, of group gid unless gid < 0. It is made in a new directory that only
// this process can enter, gets its mode and its group there (Lchown) and only then is renamed into place, so no chmod
// or chown ever acts on a path someone else could have turned into a link meanwhile. A
// umask would do for the mode, but in Go it is the whole process's, and other goroutines make directories at start.
func listen(path string, gid int) (net.Listener, error) {
	dir, err := os.MkdirTemp(filepath.Dir(path), ".deployer-")
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", path, err)
	}
	defer func() { _ = os.Remove(dir) }()
	tmp := filepath.Join(dir, "sock")
	ln, err := net.Listen("unix", tmp)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", path, err)
	}
	if ul, ok := ln.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false) // the socket moves; Stop removes it
	}
	if err := placeSocket(tmp, path, gid); err != nil {
		_ = ln.Close()
		_ = os.Remove(tmp)
		return nil, err
	}
	return ln, nil
}

// placeSocket gives the socket at tmp, in listen's private directory, its mode and group and moves it to path.
func placeSocket(tmp, path string, gid int) error {
	if err := os.Chmod(tmp, 0o660); err != nil { //nolint:gosec // G302: the hub connects through the shared group
		return fmt.Errorf("chmod %s: %w", path, err)
	}
	if gid >= 0 {
		if err := os.Lchown(tmp, -1, gid); err != nil {
			return fmt.Errorf("chown %s: %w", path, err)
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("move the socket to %s: %w", path, err)
	}
	return nil
}

func prepareSocket(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%s exists and is not a socket", path)
	}
	if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
		_ = conn.Close()
		return fmt.Errorf("another deployer listens on %s", path)
	}
	return os.Remove(path)
}
