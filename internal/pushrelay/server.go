package pushrelay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
)

// Config is what the relay's server needs.
type Config struct {
	APNs           *apns.Client     // the client of Apple's service, with the team's key
	Topics         []string         // the topics pushes may go to; nil: DefaultTopics
	TrustedProxies []netip.Prefix   // the peers whose CF-Connecting-IP or X-Forwarded-For names the client
	Version        string           // what GET /v1/info says
	Log            *zap.Logger      // nil: none
	Now            func() time.Time // nil: time.Now
}

// Server is the relay. It is safe for concurrent use and keeps nothing but its rate limits, in memory.
type Server struct {
	apns      *apns.Client
	topics    []string
	trusted   []netip.Prefix
	log       *zap.Logger
	now       func() time.Time
	perAddr   *buckets
	perKey    *buckets
	perToken  map[string]*buckets // by push type
	infoReply []byte
}

// NewServer makes the relay.
func NewServer(cfg Config) (*Server, error) {
	if cfg.APNs == nil {
		return nil, errors.New("pushrelay: no APNs client")
	}
	topics := cfg.Topics
	if topics == nil {
		topics = DefaultTopics
	}
	if len(topics) == 0 {
		return nil, errors.New("pushrelay: no topics")
	}
	log := cfg.Log
	if log == nil {
		log = zap.NewNop()
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	info, err := json.Marshal(Info{Version: cfg.Version, Topics: topics})
	if err != nil {
		return nil, err
	}
	return &Server{apns: cfg.APNs, topics: slices.Clone(topics), trusted: slices.Clone(cfg.TrustedProxies),
		log: log, now: now, infoReply: info,
		perAddr: newBuckets(addrPerHour, addrBurst, now), perKey: newBuckets(keyPerHour, keyBurst, now),
		perToken: map[string]*buckets{
			PushVoIP:  newBuckets(voipTokenPerHour, voipTokenBurst, now),
			PushAlert: newBuckets(alertTokenPerHour, alertTokenBurst, now),
		}}, nil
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
	hexToken = regexp.MustCompile(`^(?:[0-9a-f]{2}){16,100}$`)
	uuid     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	// Before anything else, signed or not: one address may make keys at will, so it is bounded by itself.
	if ok, wait := s.perAddr.take(clientKey(r, s.trusted)); !ok {
		s.tooMany(w, wait, "Too many pushes from this address")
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
	pub, err := Verify(r.Header.Get("Authorization"), r.Method, r.URL.Path, body, s.now())
	if err != nil {
		s.refuse(w, http.StatusUnauthorized, RefusedUnauthorized, err.Error())
		return
	}
	hub := tag(pub)
	if ok, wait := s.perKey.take(string(pub)); !ok {
		s.tooMany(w, wait, "This hub sends too many pushes", zap.String("hub", hub))
		return
	}
	req, status, code, words := s.parse(body)
	if status != 0 {
		s.refuse(w, status, code, words, zap.String("hub", hub))
		return
	}
	tokenBytes, _ := hex.DecodeString(req.Token)
	device := tag(tokenBytes)
	if ok, wait := s.perToken[req.PushType].take(device); !ok {
		s.tooMany(w, wait, "That device gets too many pushes", zap.String("hub", hub), zap.String("token", device))
		return
	}

	res := s.apns.Send(r.Context(), req)
	fields := []zap.Field{zap.String("hub", hub), zap.String("token", device), zap.String("topic", req.Topic),
		zap.String("type", req.PushType), zap.String("env", req.Env), zap.Int("status", res.Status),
		zap.String("reason", res.Reason), zap.Duration("took", res.Took.Round(time.Millisecond))}
	switch {
	case res.Err != nil:
		s.log.Warn("push: Apple could not be reached", append(fields, zap.Error(res.Err))...)
		writeJSON(w, http.StatusBadGateway, Refusal{Error: RefusedUnreachable, Words: "Apple's push service could not be reached"})
	case res.KeyRefused():
		s.log.Error("push: Apple refuses the relay's key", fields...)
		writeJSON(w, http.StatusBadGateway, Refusal{Error: RefusedKey, Words: "Apple refuses the relay's key: " + res.Reason})
	default:
		s.log.Info("push", fields...)
		writeJSON(w, http.StatusOK, Answer{Status: res.Status, Reason: res.Reason, APNsID: res.APNsID})
	}
}

// parse reads and checks a push; a status that is not 0 refuses it with that code and words.
func (s *Server) parse(body []byte) (req apns.Request, status int, code, words string) {
	var in SendRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return req, http.StatusBadRequest, RefusedBadRequest, "The request is not the JSON of a push"
	}
	in.Token = strings.ToLower(in.Token)
	var payload map[string]json.RawMessage
	switch {
	case !hexToken.MatchString(in.Token):
		return req, http.StatusBadRequest, RefusedBadRequest, "The token must be hex of 16 to 100 bytes"
	case in.Env != EnvProduction && in.Env != EnvSandbox:
		return req, http.StatusBadRequest, RefusedBadRequest, "The env must be production or sandbox"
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
	case json.Unmarshal(in.Payload, &payload) != nil || payload == nil:
		return req, http.StatusBadRequest, RefusedBadRequest, "The payload must be a JSON object"
	}
	return apns.Request{Token: in.Token, Env: in.Env, PushType: in.PushType, Topic: in.Topic, Priority: in.Priority,
		Expiration: in.Expiration, CollapseID: in.CollapseID, ID: in.ID, Body: in.Payload}, 0, "", ""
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
