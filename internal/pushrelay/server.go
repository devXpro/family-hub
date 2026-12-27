package pushrelay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/pushrelay/apns"
	"github.com/devXpro/family-hub/internal/pushrelay/fcm"
)

// DefaultTopics are the topics of the official app and its watch app, alerts and VoIP: the only ones the relay sends
// to unless Config.Topics says otherwise.
var DefaultTopics = []string{
	"com.devxpro.familyhub",
	"com.devxpro.familyhub.voip",
	"com.devxpro.familyhub.watchkitapp",
	"com.devxpro.familyhub.watchkitapp.voip",
}

const (
	voipSuffix  = ".voip"
	maxCollapse = 64
	// maxFCMTTL bounds how long FCM keeps a push for an offline install.
	maxFCMTTL = 24 * time.Hour
)

// DefaultEnvs are the environments the relay sends to unless Config.Envs says otherwise: production only. A
// topic-specific APNs key serves one environment, and Apple refuses a push to the other with
// BadEnvironmentKeyIdInToken.
var DefaultEnvs = []string{EnvProduction}

// Config is what the relay's server needs: an APNs client, an FCM client, or both.
type Config struct {
	APNs           *apns.Client     // the client of Apple's service, with the team's key; nil: no pushes to Apple
	Topics         []string         // the topics pushes may go to; nil: DefaultTopics (none without APNs)
	Envs           []string         // the environments the key serves, EnvProduction or EnvSandbox; nil: DefaultEnvs
	FCM            *fcm.Client      // the client of FCM, with a Firebase project's service account; nil: none
	FCMApps        []string         // the Android apps (applicationIds) FCM messages may go to; required with FCM
	TrustedProxies []netip.Prefix   // the peers whose CF-Connecting-IP or X-Forwarded-For names the client
	Version        string           // what GET /v1/info says
	Log            *zap.Logger      // nil: none
	Now            func() time.Time // nil: time.Now
}

// Server is the relay. It is safe for concurrent use and keeps nothing but its rate limits and the signatures it sent
// pushes for, in memory.
type Server struct {
	apns      *apns.Client
	topics    []string
	envs      []string
	fcm       *fcm.Client
	fcmApps   []string
	trusted   []netip.Prefix
	log       *zap.Logger
	now       func() time.Time
	perAddr   *buckets
	per48     *buckets            // IPv6 clients, by /48
	perKey    map[string]*buckets // by push type: per hub key
	perToken  map[string]*buckets // by push type
	perPair   map[string]*buckets // by push type: per hub key and device token
	badAddr   *verdicts
	badKey    *verdicts
	replays   *replays
	infoReply []byte
}

// NewServer makes the relay.
func NewServer(cfg Config) (*Server, error) {
	if cfg.APNs == nil && cfg.FCM == nil {
		return nil, errors.New("pushrelay: neither an APNs nor an FCM client")
	}
	var topics, envs []string
	if cfg.APNs != nil {
		topics = cfg.Topics
		if topics == nil {
			topics = DefaultTopics
		}
		if len(topics) == 0 {
			return nil, errors.New("pushrelay: no topics")
		}
		envs = cfg.Envs
		if envs == nil {
			envs = DefaultEnvs
		}
		if len(envs) == 0 {
			return nil, errors.New("pushrelay: no environments")
		}
		for _, e := range envs {
			if e != EnvProduction && e != EnvSandbox {
				return nil, fmt.Errorf("pushrelay: the environment %q is neither %s nor %s", e, EnvProduction, EnvSandbox)
			}
		}
	}
	var apps []string
	if cfg.FCM != nil {
		if len(cfg.FCMApps) == 0 {
			return nil, errors.New("pushrelay: FCM needs the Android apps it may send to")
		}
		for _, a := range cfg.FCMApps {
			if !applicationID.MatchString(a) {
				return nil, fmt.Errorf("pushrelay: %q is not an Android applicationId", a)
			}
		}
		apps = slices.Clone(cfg.FCMApps)
	}
	log := cfg.Log
	if log == nil {
		log = zap.NewNop()
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	info, err := json.Marshal(Info{Version: cfg.Version, Topics: topics, Envs: envs, FCM: apps})
	if err != nil {
		return nil, err
	}
	return &Server{apns: cfg.APNs, topics: slices.Clone(topics), envs: slices.Clone(envs), fcm: cfg.FCM, fcmApps: apps,
		trusted: slices.Clone(cfg.TrustedProxies), log: log, now: now, infoReply: info,
		perAddr: newBuckets(addrPerHour, addrBurst, addrStart, now),
		per48:   newBuckets(net48PerHour, net48Burst, net48Start, now),
		perKey: map[string]*buckets{
			PushVoIP:  newBuckets(keyPerHour, keyBurst, keyBurst, now),
			PushAlert: newBuckets(keyPerHour, keyBurst, keyBurst, now),
		},
		perToken: map[string]*buckets{
			PushVoIP:  newBuckets(voipTokenPerHour, voipTokenBurst, voipTokenBurst, now),
			PushAlert: newBuckets(alertTokenPerHour, alertTokenBurst, alertTokenBurst, now),
		},
		perPair: map[string]*buckets{
			PushVoIP:  newBuckets(voipPairPerHour, voipPairBurst, voipPairBurst, now),
			PushAlert: newBuckets(alertPairPerHour, alertPairBurst, alertPairBurst, now),
		},
		badAddr: newVerdicts(now), badKey: newVerdicts(now), replays: newReplays(now)}, nil
}

// Handler serves POST /v1/send, GET /v1/info and GET /healthz.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+SendPath, s.handleSend)
	mux.HandleFunc("GET "+InfoPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(s.infoReply)
	})
	mux.HandleFunc("GET "+HealthPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok\n")
	})
	return mux
}

var (
	// applicationID is Android's rule for an applicationId (docs/PUSH.md, "Android").
	applicationID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
	hexToken      = regexp.MustCompile(`^(?:[0-9a-f]{2}){16,100}$`)
	uuid          = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	// Before anything else, signed or not: one address may make keys at will, so it is bounded by itself.
	addr, net48 := addrKeys(clientIP(r, s.trusted))
	if ok, wait, full := s.badAddr.admit(addr); !ok {
		s.tooMany(w, wait, busyOr(full, "Most pushes from this address named bad device tokens"))
		return
	}
	if net48 != "" {
		if ok, wait, full := s.per48.take(net48); !ok {
			s.tooMany(w, wait, busyOr(full, "Too many pushes from this network"))
			return
		}
	}
	if ok, wait, full := s.perAddr.take(addr); !ok {
		s.tooMany(w, wait, busyOr(full, "Too many pushes from this address"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxRequest))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.refuse(w, http.StatusRequestEntityTooLarge, RefusedTooLarge, "The request is over 8 KiB")
		} else {
			s.refuse(w, http.StatusBadRequest, RefusedBadRequest, "The request could not be read")
		}
		return
	}
	pub, sig, err := verify(r.Header.Get("Authorization"), r.Method, r.URL.Path, body, s.now())
	if err != nil {
		s.refuse(w, http.StatusUnauthorized, RefusedUnauthorized, err.Error())
		return
	}
	hub := tag(pub)
	if s.replays.seen(sig) {
		s.refuse(w, http.StatusUnauthorized, RefusedUnauthorized, wordsReplayed, zap.String("hub", hub))
		return
	}
	if ok, wait, full := s.badKey.admit(string(pub)); !ok {
		s.tooMany(w, wait, busyOr(full, "Most pushes of this hub named bad device tokens"), zap.String("hub", hub))
		return
	}
	req, status, code, words := s.parse(body)
	if status != 0 {
		s.refuse(w, status, code, words, zap.String("hub", hub))
		return
	}
	device := tag(req.device)
	// The hub's own share of the device's budget first, so that a hub past it does not spend the device's.
	pair := string(pub) + device
	if ok, wait, full := s.perPair[req.PushType].take(pair); !ok {
		s.tooMany(w, wait, busyOr(full, "This hub sends that device too many pushes"), zap.String("hub", hub),
			zap.String("token", device))
		return
	}
	if ok, wait, full := s.perToken[req.PushType].take(device); !ok {
		s.tooMany(w, wait, busyOr(full, "That device gets too many pushes"), zap.String("hub", hub),
			zap.String("token", device))
		return
	}
	// The hub's budget for this push type last: a push the pair or the token refused costs the hub nothing, so a module's
	// flood of alerts to a device that refuses them cannot spend what other pushes need. When the hub's budget refuses
	// it, the device's tokens come back: a refusal of the whole hub is not the device's.
	if ok, wait, full := s.perKey[req.PushType].take(string(pub)); !ok {
		s.perPair[req.PushType].give(pair)
		s.perToken[req.PushType].give(device)
		s.tooMany(w, wait, busyOr(full, "This hub sends too many pushes"), zap.String("hub", hub))
		return
	}
	switch ok, full := s.replays.claim(sig); {
	case full:
		s.tooMany(w, sweepEvery, wordsBusy, zap.String("hub", hub))
		return
	case !ok: // the same request, in parallel
		s.refuse(w, http.StatusUnauthorized, RefusedUnauthorized, wordsReplayed, zap.String("hub", hub))
		return
	}

	if req.service == ServiceFCM {
		s.sendFCM(w, r, req, hub, device)
		return
	}
	res := s.apns.Send(r.Context(), req.apns)
	fields := []zap.Field{zap.String("hub", hub), zap.String("token", device), zap.String("topic", req.Topic),
		zap.String("type", req.PushType), zap.String("env", req.Env), zap.Int("status", res.Status),
		zap.String("reason", res.Reason), zap.Duration("took", res.Took.Round(time.Millisecond))}
	switch {
	case res.Err != nil:
		s.log.Warn("push: Apple could not be reached", append(fields, zap.Error(res.Err))...)
		writeJSON(w, http.StatusBadGateway, Refusal{Error: RefusedUnreachable, Words: "Apple's push service could not be reached"})
	case res.EnvRefused():
		s.log.Warn("push: Apple refuses the relay's key for this environment", fields...)
		writeJSON(w, http.StatusForbidden, Refusal{Error: RefusedEnv,
			Words: "The relay's key does not serve the " + req.Env + " environment: " + res.Reason})
	case res.KeyRefused():
		s.log.Error("push: Apple refuses the relay's key", fields...)
		writeJSON(w, http.StatusBadGateway, Refusal{Error: RefusedKey, Words: "Apple refuses the relay's key: " + res.Reason})
	default:
		s.log.Info("push", fields...)
		bad := res.Status == http.StatusBadRequest && res.Reason == badDeviceToken
		if s.badAddr.record(addr, bad) {
			s.log.Warn("push: an address blocked for an hour: most of its pushes named bad device tokens",
				zap.String("hub", hub))
		}
		if s.badKey.record(string(pub), bad) {
			s.log.Warn("push: a hub blocked for an hour: most of its pushes named bad device tokens",
				zap.String("hub", hub))
		}
		writeJSON(w, http.StatusOK, Answer{Status: res.Status, Reason: res.Reason, APNsID: res.APNsID})
	}
}

// sendFCM sends an FCM push the limits admitted and answers with FCM's answer, or with the relay's refusal when FCM
// was not reached or Google refuses the relay's service account. FCM's answers are neither counted nor blocked as bad
// tokens: that rule is Apple's (it disconnects a provider that names many), and an FCM push leaves Apple's counts as
// they are.
func (s *Server) sendFCM(w http.ResponseWriter, r *http.Request, req push, hub, device string) {
	res := s.fcm.Send(r.Context(), req.fcm)
	fields := []zap.Field{zap.String("hub", hub), zap.String("token", device), zap.String("service", ServiceFCM),
		zap.String("topic", req.Topic), zap.String("type", req.PushType), zap.Int("status", res.Status),
		zap.String("reason", res.Reason), zap.Duration("took", res.Took.Round(time.Millisecond))}
	switch {
	case res.KeyRefused():
		s.log.Error("push: Google refuses the relay's service account", fields...)
		writeJSON(w, http.StatusBadGateway, Refusal{Error: RefusedKey,
			Words: "Google refuses the relay's service account: " + res.Reason})
	case res.Err != nil:
		s.log.Warn("push: FCM could not be reached", append(fields, zap.Error(res.Err))...)
		writeJSON(w, http.StatusBadGateway, Refusal{Error: RefusedFCMUnreachable,
			Words: "Firebase Cloud Messaging could not be reached"})
	default:
		s.log.Info("push", fields...)
		writeJSON(w, http.StatusOK, Answer{Status: res.Status, Reason: res.Reason})
	}
}

const (
	// badDeviceToken is Apple's reason for a token that is not one of its own (or not of that environment).
	badDeviceToken = "BadDeviceToken"
	wordsReplayed  = "The request was replayed: the relay sent a push for this signature already"
	wordsBusy      = "The relay is busy: try again later"
)

// busyOr is the words of a 429: words, or that the relay is busy when a table of its limits is full.
func busyOr(full bool, words string) string {
	if full {
		return wordsBusy
	}
	return words
}

// push is a request the relay took: what its limits and log name, and the request to Apple or to FCM.
type push struct {
	service, PushType, Topic, Env string
	device                        []byte // what the device's limits and log tag are of: the token's bytes
	apns                          apns.Request
	fcm                           fcm.Request
}

// parse reads and checks a push; a status that is not 0 refuses it with that code and words.
func (s *Server) parse(body []byte) (req push, status int, code, words string) {
	var in SendRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return req, http.StatusBadRequest, RefusedBadRequest, "The request is not the JSON of a push"
	}
	switch in.Service {
	case "", ServiceAPNs:
	case ServiceFCM:
		return s.parseFCM(in)
	default:
		return req, http.StatusBadRequest, RefusedBadRequest, "The service must be apns or fcm"
	}
	if s.apns == nil {
		return req, http.StatusForbidden, RefusedEnv, "The relay sends no pushes to Apple"
	}
	in.Token = strings.ToLower(in.Token)
	switch {
	case !hexToken.MatchString(in.Token):
		return req, http.StatusBadRequest, RefusedBadRequest, "The token must be hex of 16 to 100 bytes"
	case in.Env != EnvProduction && in.Env != EnvSandbox:
		return req, http.StatusBadRequest, RefusedBadRequest, "The env must be production or sandbox"
	case !slices.Contains(s.envs, in.Env):
		return req, http.StatusForbidden, RefusedEnv, "The relay's key does not serve the " + in.Env + " environment"
	case in.PushType != PushAlert && in.PushType != PushVoIP:
		return req, http.StatusBadRequest, RefusedBadRequest, "The push type must be alert or voip"
	case !slices.Contains(s.topics, in.Topic):
		return req, http.StatusForbidden, RefusedTopic, "The relay does not send to that topic"
	case (in.PushType == PushVoIP) != strings.HasSuffix(in.Topic, voipSuffix):
		return req, http.StatusBadRequest, RefusedBadRequest, "A voip push goes to a .voip topic, an alert to another"
	case in.Priority != 10 && in.Priority != 5:
		return req, http.StatusBadRequest, RefusedBadRequest, "The priority must be 10 or 5"
	case in.Expiration < 0:
		return req, http.StatusBadRequest, RefusedBadRequest, "The expiration must not be negative"
	case len(in.CollapseID) > maxCollapse:
		return req, http.StatusBadRequest, RefusedBadRequest, "The collapse id must be at most 64 bytes"
	case in.ID != "" && !uuid.MatchString(in.ID):
		return req, http.StatusBadRequest, RefusedBadRequest, "The id must be a UUID"
	case len(in.Payload) > MaxPayload[in.PushType]:
		return req, http.StatusRequestEntityTooLarge, RefusedTooLarge,
			"The payload is over Apple's " + strconv.Itoa(MaxPayload[in.PushType]) + " bytes for that push type"
	}
	payload, ok := canonicalPayload(in.PushType, in.Payload)
	if !ok {
		return req, http.StatusBadRequest, RefusedBadRequest, "The payload is not a sealed push of the hub's shape"
	}
	device, _ := hex.DecodeString(in.Token)
	return push{service: ServiceAPNs, PushType: in.PushType, Topic: in.Topic, Env: in.Env, device: device,
		apns: apns.Request{Token: in.Token, Env: in.Env, PushType: in.PushType, Topic: in.Topic, Priority: in.Priority,
			Expiration: in.Expiration, CollapseID: in.CollapseID, ID: in.ID, Body: payload}}, 0, "", ""
}

// parseFCM checks a push to FCM (SendRequest's rules for ServiceFCM).
func (s *Server) parseFCM(in SendRequest) (req push, status int, code, words string) {
	switch {
	case s.fcm == nil:
		return req, http.StatusForbidden, RefusedTopic, "The relay sends no pushes to FCM"
	case !ValidFCMToken(in.Token):
		return req, http.StatusBadRequest, RefusedBadRequest,
			"The token must be an FCM registration token: 16 to 1024 letters, digits, '_', '-' or ':'"
	case in.Env != "" || in.CollapseID != "" || in.ID != "":
		return req, http.StatusBadRequest, RefusedBadRequest, "An FCM push has no env, collapse id or id"
	case in.PushType != PushAlert && in.PushType != PushVoIP:
		return req, http.StatusBadRequest, RefusedBadRequest, "The push type must be alert or voip"
	case !slices.Contains(s.fcmApps, in.Topic):
		return req, http.StatusForbidden, RefusedTopic, "The relay does not send to that Android app"
	case in.Priority != 10 && in.Priority != 5:
		return req, http.StatusBadRequest, RefusedBadRequest, "The priority must be 10 or 5"
	case in.Expiration < 0:
		return req, http.StatusBadRequest, RefusedBadRequest, "The expiration must not be negative"
	}
	data, size, ok := fcmData(in.Payload)
	switch {
	case !ok:
		return req, http.StatusBadRequest, RefusedBadRequest, "The payload is not a sealed push of the hub's shape"
	case size > MaxFCMData:
		return req, http.StatusRequestEntityTooLarge, RefusedTooLarge,
			"The payload is over FCM's " + strconv.Itoa(MaxFCMData) + " bytes of a data message"
	}
	var ttl time.Duration
	if in.Expiration > 0 {
		// At most a day: a hub keeps no item longer, and FCM keeps up to 100 messages per offline install, so a far
		// expiration would only let one hub crowd a device's queue.
		ttl = min(max(time.Unix(in.Expiration, 0).Sub(s.now()), 0), maxFCMTTL)
	}
	return push{service: ServiceFCM, PushType: in.PushType, Topic: in.Topic, device: []byte(in.Token),
		fcm: fcm.Request{Token: in.Token, Package: in.Topic, Priority: in.Priority, TTL: ttl, Data: data}}, 0, "", ""
}

func (s *Server) refuse(w http.ResponseWriter, status int, code, words string, fields ...zap.Field) {
	s.log.Info("push refused", append([]zap.Field{zap.Int("status", status), zap.String("error", code)}, fields...)...)
	writeJSON(w, status, Refusal{Error: code, Words: words})
}

func (s *Server) tooMany(w http.ResponseWriter, wait time.Duration, words string, fields ...zap.Field) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	s.refuse(w, http.StatusTooManyRequests, RefusedRateLimited, words, fields...)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// tag names a hub's key or a device token in the relay's logs and limits: the first 8 bytes of its SHA-256, in hex.
func tag(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}
