package notify

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/pushrelay"
)

const (
	relayPause     = 10 * time.Minute // the relay refused the hub's pushes of an environment: none is sent for this long
	relayInfoEvery = 10 * time.Minute // how often the hub reads the relay's GET /v1/info
	relayInfoWait  = 10 * time.Second
)

// relayState is what the hub knows of its relay: the environments it serves, from the last good answer of
// GET /v1/info, and the environments whose pushes are paused because Apple refuses the relay's key for them. With an
// Android app, also the Android apps the relay of its pushes sends FCM messages to.
type relayState struct {
	mu     sync.Mutex
	envs   []string             // nil until the relay answered: then only production is taken
	paused map[string]time.Time // per environment
	// fcm is the fcm list of the last good GET /v1/info of the relay of Android pushes (FH_PUSH_RELAY_ANDROID's, else
	// FH_PUSH_RELAY's); fcmKnown says that relay has answered.
	fcm      []string
	fcmKnown bool
}

// refreshRelayInfo reads the relay's GET /v1/info and keeps the environments it serves; a failed read keeps the last
// good answer.
func (s *Service) refreshRelayInfo(ctx context.Context) {
	if !s.Config.On() || s.Relay == nil {
		return
	}
	ictx, cancel := context.WithTimeout(ctx, relayInfoWait)
	defer cancel()
	info, err := s.Relay.Info(ictx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("notify: cannot read the push relay's info; keeping what it said last", zap.Error(err))
		}
		return
	}
	envs := slices.DeleteFunc(slices.Clone(info.Envs), func(e string) bool {
		return e != pushrelay.EnvProduction && e != pushrelay.EnvSandbox
	})
	s.relay.mu.Lock()
	changed := !slices.Equal(s.relay.envs, envs)
	s.relay.envs = envs
	if s.AndroidRelay == nil { // FH_PUSH_RELAY sends the Android pushes too
		s.relay.fcm, s.relay.fcmKnown = info.FCM, true
	}
	s.relay.mu.Unlock()
	if changed {
		s.log.Info("notify: the push relay serves", zap.String("version", info.Version),
			zap.Strings("envs", s.servedEnvs()))
	}
}

// refreshAndroidRelayInfo reads GET /v1/info of FH_PUSH_RELAY_ANDROID's relay, on a hub that serves an Android app,
// and keeps the Android apps it sends FCM messages to; a failed read keeps the last good answer. Without that relay
// refreshRelayInfo keeps FH_PUSH_RELAY's list, from the read it makes anyway.
func (s *Service) refreshAndroidRelayInfo(ctx context.Context) {
	if !s.Config.On() || s.AndroidRelay == nil || s.Config.Bundles[PlatformAndroid] == "" {
		return
	}
	ictx, cancel := context.WithTimeout(ctx, relayInfoWait)
	defer cancel()
	info, err := s.AndroidRelay.Info(ictx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("notify: cannot read the Android push relay's info; keeping what it said last", zap.Error(err))
		}
		return
	}
	s.relay.mu.Lock()
	changed := !s.relay.fcmKnown || !slices.Equal(s.relay.fcm, info.FCM)
	s.relay.fcm, s.relay.fcmKnown = info.FCM, true
	s.relay.mu.Unlock()
	if changed {
		s.log.Info("notify: the Android push relay serves", zap.String("version", info.Version),
			zap.Strings("fcm", info.FCM))
	}
}

// FCM reports whether the hub takes an Android device's fcm_token and pushes to it, the discovery document's fcm:
// pushes are on, FH_APP_BUNDLES names an Android app, and the relay of its pushes lists that app in the fcm of its
// last good GET /v1/info. Until that relay has answered, the hub takes it that it does.
func (s *Service) FCM() bool {
	app := s.Config.Bundles[PlatformAndroid]
	if !s.Config.On() || app == "" {
		return false
	}
	s.relay.mu.Lock()
	defer s.relay.mu.Unlock()
	return !s.relay.fcmKnown || slices.Contains(s.relay.fcm, app)
}

// servedEnvs are the environments the relay serves: its last answer's, or production alone while it has not said
// (a relay older than Info.Envs, or one not reached yet).
func (s *Service) servedEnvs() []string {
	s.relay.mu.Lock()
	defer s.relay.mu.Unlock()
	if len(s.relay.envs) == 0 {
		return []string{pushrelay.EnvProduction}
	}
	return slices.Clone(s.relay.envs)
}

// serves reports whether the relay serves environment env.
func (s *Service) serves(env string) bool { return slices.Contains(s.servedEnvs(), env) }

// errEnvUnsupported is the 409 of a device registration for an environment the relay does not serve.
func errEnvUnsupported(env string, served []string) *apiError {
	return &apiError{status: 409, code: codeEnvUnsupported, message: "the push relay does not serve the " + env +
		" environment (it serves " + strings.Join(served, ", ") + "); a development build cannot get pushes from " +
		"this hub, use a TestFlight or App Store build"}
}

// paused reports until when the relay refuses the hub's pushes of environment env, if it does at now.
func (s *Service) paused(env string, now time.Time) (time.Time, bool) {
	s.relay.mu.Lock()
	defer s.relay.mu.Unlock()
	until := s.relay.paused[env]
	return until, now.Before(until)
}

// pause stops sending pushes of environment env until now + relayPause: the relay says Apple refuses its key
// (pushrelay.RefusedKey), which is about the key itself, never about one device.
func (s *Service) pause(env string, now time.Time) {
	s.relay.mu.Lock()
	defer s.relay.mu.Unlock()
	if s.relay.paused == nil {
		s.relay.paused = map[string]time.Time{}
	}
	if until := now.Add(relayPause); until.After(s.relay.paused[env]) {
		s.relay.paused[env] = until
		s.log.Error("notify: the push relay refuses the hub's pushes (Apple, or Google for fcm, refuses its key); "+
			"sending stops for a while",
			zap.String("env", env), zap.Time("until", until))
	}
}
