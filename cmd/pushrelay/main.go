// Command pushrelay is the push relay of docs/PUSH.md ("The relay"): it sends Apple's pushes to the official app with
// the developer team's APNs key, and FCM's to an Android app with its Firebase project's service account, on behalf of
// any hub that signs its requests. Either may be set up alone. It keeps nothing on disk.
//
//	pushrelay               serve (settings come from the environment, below)
//	pushrelay healthcheck   exit 0 when the relay on PUSHRELAY_LISTEN's port answers /healthz (Docker's HEALTHCHECK)
//
// Environment:
//
//	PUSHRELAY_LISTEN            the listen address (default :8080)
//	PUSHRELAY_APNS_KEY_FILE     the APNs key, a .p8 file of the relay's own user, mode 0400 or 0600; empty: no pushes
//	                            to Apple
//	PUSHRELAY_APNS_KEY_ID       its id, 10 characters (required with the key)
//	PUSHRELAY_APNS_TEAM_ID      the developer team's id, 10 characters (required with the key)
//	PUSHRELAY_TOPICS            comma-separated topics pushes may go to (default the official app's four)
//	PUSHRELAY_ENVS              comma-separated environments the key serves, production and/or sandbox (default
//	                            production)
//	PUSHRELAY_FCM_CREDENTIALS_FILE  a Firebase project's service account key (JSON), a file of the relay's own user,
//	                            mode 0400 or 0600; empty: no pushes to FCM
//	PUSHRELAY_FCM_APPS          comma-separated Android applicationIds FCM messages may go to (required with FCM)
//
// At least one of the APNs key and the FCM credentials is required. Without the APNs key, the APNs settings stay
// empty (PUSHRELAY_ENVS may be its default, production): a relay that lost its key file line refuses to start.
//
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
	"github.com/devXpro/family-hub/internal/pushrelay/fcm"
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
	FCMFile        string   `env:"FCM_CREDENTIALS_FILE"`
	FCMApps        []string `env:"FCM_APPS" envSeparator:","`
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
	fcmFile string
	fcmApps []string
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
	s := settings{listen: cfg.Listen, keyFile: cfg.KeyFile, keyID: cfg.KeyID, teamID: cfg.TeamID, fcmFile: cfg.FCMFile}
	for _, a := range cfg.FCMApps {
		if a = strings.TrimSpace(a); a != "" {
			s.fcmApps = append(s.fcmApps, a)
		}
	}
	apnsSet := apnsSettings(cfg)
	switch {
	case s.keyFile == "" && s.fcmFile == "":
		return settings{}, errors.New("config: PUSHRELAY_APNS_KEY_FILE or PUSHRELAY_FCM_CREDENTIALS_FILE is required")
	case s.fcmFile != "" && len(s.fcmApps) == 0:
		return settings{}, errors.New("config: PUSHRELAY_FCM_APPS is required with PUSHRELAY_FCM_CREDENTIALS_FILE")
	case s.fcmFile == "" && len(s.fcmApps) > 0:
		return settings{}, errors.New("config: PUSHRELAY_FCM_APPS needs PUSHRELAY_FCM_CREDENTIALS_FILE")
	case s.keyFile == "" && len(apnsSet) > 0:
		return settings{}, fmt.Errorf("config: %s set without PUSHRELAY_APNS_KEY_FILE: a relay for Apple needs its key "+
			"file, and one for an Android app alone leaves the APNs settings empty", strings.Join(apnsSet, ", "))
	case s.keyFile == "":
		return s.withProxies(cfg)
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
	return s.withProxies(cfg)
}

// apnsSettings names the APNs settings cfg sets: on a relay without the APNs key they would do nothing, so a relay
// that lost its key file line refuses to start rather than run with Apple switched off. PUSHRELAY_ENVS=production is
// the default (deploy/pushrelay's compose file always passes it), so it says nothing.
func apnsSettings(cfg config) []string {
	var set []string
	if strings.TrimSpace(cfg.KeyID) != "" {
		set = append(set, "PUSHRELAY_APNS_KEY_ID")
	}
	if strings.TrimSpace(cfg.TeamID) != "" {
		set = append(set, "PUSHRELAY_APNS_TEAM_ID")
	}
	if slices.ContainsFunc(cfg.Topics, func(t string) bool { return strings.TrimSpace(t) != "" }) {
		set = append(set, "PUSHRELAY_TOPICS")
	}
	if slices.ContainsFunc(cfg.Envs, func(e string) bool {
		e = strings.TrimSpace(e)
		return e != "" && e != pushrelay.EnvProduction
	}) {
		set = append(set, "PUSHRELAY_ENVS")
	}
	return set
}

// withProxies is s with cfg's trusted proxies parsed.
func (s settings) withProxies(cfg config) (settings, error) {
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
	cfg := pushrelay.Config{Topics: s.topics, Envs: s.envs, FCMApps: s.fcmApps, TrustedProxies: s.proxies,
		Version: version, Log: log}
	if s.keyFile != "" {
		key, err := apns.LoadKey(s.keyFile)
		if err != nil {
			_ = ln.Close()
			return err
		}
		cfg.APNs = apns.New(key, s.keyID, s.teamID)
	}
	project := ""
	if s.fcmFile != "" {
		creds, err := fcm.LoadCredentials(s.fcmFile)
		if err != nil {
			_ = ln.Close()
			return err
		}
		cfg.FCM, project = fcm.New(creds), creds.ProjectID
	}
	relay, err := pushrelay.NewServer(cfg)
	if err != nil {
		_ = ln.Close()
		return err
	}
	srv := &http.Server{
		Handler:           relay.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      60 * time.Second, // Apple may be tried three times within apns.Timeout each; FCM within fcm.SendWithin
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	proxies := make([]string, len(s.proxies))
	for i, p := range s.proxies {
		proxies[i] = p.String()
	}
	log.Info("push relay serving", zap.String("addr", ln.Addr().String()), zap.String("version", version),
		zap.String("key_id", s.keyID), zap.String("team_id", s.teamID), zap.Strings("topics", s.topics),
		zap.Strings("envs", s.envs), zap.String("fcm_project", project), zap.Strings("fcm_apps", s.fcmApps),
		zap.Strings("trusted_proxies", proxies))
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
