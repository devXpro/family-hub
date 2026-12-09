// Command pushrelay is the push relay of docs/PUSH.md ("The relay"): it sends Apple's pushes to the official app with
// the developer team's APNs key on behalf of any hub that signs its requests. It keeps nothing on disk.
//
//	pushrelay               serve (settings come from the environment, below)
//	pushrelay healthcheck   exit 0 when the relay on PUSHRELAY_LISTEN's port answers /healthz (Docker's HEALTHCHECK)
//
// Environment:
//
//	PUSHRELAY_LISTEN            the listen address (default :8080)
//	PUSHRELAY_APNS_KEY_FILE     the APNs key, a .p8 file of the relay's own user, mode 0400 or 0600 (required)
//	PUSHRELAY_APNS_KEY_ID       its id, 10 characters (required)
//	PUSHRELAY_APNS_TEAM_ID      the developer team's id, 10 characters (required)
//	PUSHRELAY_TOPICS            comma-separated topics pushes may go to (default the official app's four)
//	PUSHRELAY_ENVS              comma-separated environments the key serves, production and/or sandbox (default
//	                            production)
//	PUSHRELAY_TRUSTED_PROXIES   comma-separated CIDRs whose CF-Connecting-IP or X-Forwarded-For names the client
//	                            (default none)
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/caarlos0/env/v11"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/internal/pushrelay/apns"
)

// version is what GET /v1/info says: -ldflags "-X main.version=…".
var version = "dev"

const shutdownTimeout = 10 * time.Second

// config is the relay's environment, prefix PUSHRELAY_.
type config struct {
	Listen         string   `env:"LISTEN" envDefault:":8080"`
	KeyFile        string   `env:"APNS_KEY_FILE"`
	KeyID          string   `env:"APNS_KEY_ID"`
	TeamID         string   `env:"APNS_TEAM_ID"`
	Topics         []string `env:"TOPICS" envSeparator:","`
	Envs           []string `env:"ENVS" envSeparator:","`
	TrustedProxies []string `env:"TRUSTED_PROXIES" envSeparator:","`
}

// settings are a config checked and parsed.
type settings struct {
	listen  string
	keyFile string
	keyID   string
	teamID  string
	topics  []string
	envs    []string
	proxies []netip.Prefix
}

func loadConfig(environ map[string]string) (settings, error) {
	opts := env.Options{Prefix: "PUSHRELAY_"}
	if environ != nil {
		opts.Environment = environ
	}
	cfg, err := env.ParseAsWithOptions[config](opts)
	if err != nil {
		return settings{}, fmt.Errorf("config: %w", err)
	}
	s := settings{listen: cfg.Listen, keyFile: cfg.KeyFile, keyID: cfg.KeyID, teamID: cfg.TeamID}
	switch {
	case s.keyFile == "":
		return settings{}, errors.New("config: PUSHRELAY_APNS_KEY_FILE is required")
	case !apns.ValidID(s.keyID):
		return settings{}, errors.New("config: PUSHRELAY_APNS_KEY_ID must be the key's 10 characters (capital letters and digits)")
	case !apns.ValidID(s.teamID):
		return settings{}, errors.New("config: PUSHRELAY_APNS_TEAM_ID must be the team's 10 characters (capital letters and digits)")
	}
	for _, t := range cfg.Topics {
		if t = strings.TrimSpace(t); t != "" {
			s.topics = append(s.topics, t)
		}
	}
	if len(s.topics) == 0 {
		s.topics = pushrelay.DefaultTopics
	}
	for _, e := range cfg.Envs {
		switch e = strings.TrimSpace(e); e {
		case "":
		case pushrelay.EnvProduction, pushrelay.EnvSandbox:
			if !slices.Contains(s.envs, e) {
				s.envs = append(s.envs, e)
			}
		default:
			return settings{}, fmt.Errorf("config: PUSHRELAY_ENVS: %q is neither production nor sandbox", e)
		}
	}
	if len(s.envs) == 0 {
		s.envs = pushrelay.DefaultEnvs
	}
	for _, p := range cfg.TrustedProxies {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(p)
		if err != nil {
			return settings{}, fmt.Errorf("config: PUSHRELAY_TRUSTED_PROXIES: %w", err)
		}
		s.proxies = append(s.proxies, prefix.Masked())
	}
	return s, nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck(os.Getenv("PUSHRELAY_LISTEN"), os.Stderr))
	}
	if len(os.Args) > 1 {
		_, _ = fmt.Fprintln(os.Stderr, "usage: pushrelay [healthcheck]")
		os.Exit(2)
	}
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "pushrelay:", err)
		os.Exit(1)
	}
}

func run() error {
	s, err := loadConfig(nil)
	if err != nil {
		return err
	}
	log, err := zap.NewProduction()
	if err != nil {
		return err
	}
	defer func() { _ = log.Sync() }()
	ln, err := net.Listen("tcp", s.listen)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, s, ln, log)
}

// serve runs the relay on ln until ctx ends, then lets the pushes in flight finish.
func serve(ctx context.Context, s settings, ln net.Listener, log *zap.Logger) error {
	key, err := apns.LoadKey(s.keyFile)
	if err != nil {
		_ = ln.Close()
		return err
	}
	relay, err := pushrelay.NewServer(pushrelay.Config{APNs: apns.New(key, s.keyID, s.teamID), Topics: s.topics,
		Envs: s.envs, TrustedProxies: s.proxies, Version: version, Log: log})
	if err != nil {
		_ = ln.Close()
		return err
	}
	srv := &http.Server{
		Handler:           relay.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      60 * time.Second, // Apple may be tried three times, each within apns.Timeout
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	proxies := make([]string, len(s.proxies))
	for i, p := range s.proxies {
		proxies[i] = p.String()
	}
	log.Info("push relay serving", zap.String("addr", ln.Addr().String()), zap.String("version", version),
		zap.String("key_id", s.keyID), zap.String("team_id", s.teamID), zap.Strings("topics", s.topics),
		zap.Strings("envs", s.envs), zap.Strings("trusted_proxies", proxies))
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("push relay stopping")
	sctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		_ = srv.Close()
		return err
	}
	return nil
}

// healthcheck asks the relay on listen's port for /healthz; 0 when it answers 200.
func healthcheck(listen string, out io.Writer) int {
	if listen == "" {
		listen = ":8080"
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		_, _ = fmt.Fprintln(out, "unhealthy:", err)
		return 1
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort("127.0.0.1", port) + pushrelay.HealthPath) //nolint:gosec // G704: loopback only, the port is the relay's own
	if err != nil {
		_, _ = fmt.Fprintln(out, "unhealthy:", err)
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = fmt.Fprintln(out, "unhealthy: status", resp.StatusCode)
		return 1
	}
	return 0
}
