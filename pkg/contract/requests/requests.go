// Package requests is a module's side of the request channel (docs/CONTRACT.md, "Module requests"), for a module that
// declares requests: true. The module never calls the hub: the hub keeps a long poll open to GET /hub/v1/requests,
// which Client answers with the requests the module made, and posts each result back with
// POST /hub/v1/requests/{id}/result. Do asks for an operation and waits for its result.
//
// A Client keeps its requests in memory: a request outlives neither the process nor its own timeout, after which Do
// fails it with ErrUnavailable. The hub remembers a request id for contract.RequestRememberSeconds and never runs it
// twice, so a request handed out again (a poll answer that the hub did not get) gets the first result.
package requests

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/devXpro/family-hub/pkg/contract"
)

// ErrUnavailable is Do's error when no result came in time (contract.RequestTimeoutSeconds by default): the hub did
// not poll, or its result was lost. The op may or may not have run; a live session that did start ends at its TTL.
var ErrUnavailable = errors.New("requests: the hub gave no result in time")

// DefaultResendAfter is how long a request handed out to the hub may go without a result before the next poll hands
// it out again (contract.RequestResendSeconds).
const DefaultResendAfter = contract.RequestResendSeconds * time.Second

// maxResultBody caps the body of a result post.
const maxResultBody = 1 << 20

// Client is the request queue of one module process; it is safe for concurrent use. The zero value is not usable:
// make one with New.
type Client struct {
	// Timeout is how long Do waits for a result; 0 means contract.RequestTimeoutSeconds.
	Timeout time.Duration
	// ResendAfter is how long a request handed out may go without a result before a poll hands it out again; 0 means
	// DefaultResendAfter.
	ResendAfter time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	mu      sync.Mutex
	pending []*pending // oldest first
	byID    map[string]*pending
	added   chan struct{} // closed, and replaced, when a request is added
}

type pending struct {
	req    contract.Request
	sentAt time.Time // when a poll last handed it out; zero: not yet
	done   chan contract.RequestResult
}

// New returns an empty Client.
func New() *Client {
	return &Client{byID: map[string]*pending{}, added: make(chan struct{})}
}

// Register serves GET /hub/v1/requests and POST /hub/v1/requests/{id}/result on mux, both behind v's check of the
// requests scope: a request without the hub's identity for it gets an empty 401, as everywhere else in a module.
func (c *Client) Register(mux *http.ServeMux, v *contract.Verifier) {
	guard := v.Middleware(contract.ScopeRequests)
	mux.Handle("GET "+contract.PathRequests, guard(http.HandlerFunc(c.servePoll)))
	mux.Handle("POST "+contract.PathRequestResult, guard(http.HandlerFunc(c.serveResult)))
}

// Do asks the hub for op with args (encoded as JSON; nil sends none) and waits for the result: the op's status, error
// code and result, a refusal included (check RequestResult.OK, decode Result with Decode). The error is ErrUnavailable
// when no result came within the timeout, ctx's error when ctx ended first, or a problem with args.
func (c *Client) Do(ctx context.Context, op string, args any) (contract.RequestResult, error) {
	req := contract.Request{ID: NewID(), Op: op}
	if args != nil {
		raw, err := json.Marshal(args)
		if err != nil {
			return contract.RequestResult{}, fmt.Errorf("requests: encode the args: %w", err)
		}
		if len(raw) > contract.RequestMaxArgs {
			return contract.RequestResult{}, fmt.Errorf("requests: the args have %d bytes, at most %d", len(raw),
				contract.RequestMaxArgs)
		}
		req.Args = raw
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = contract.RequestTimeoutSeconds * time.Second
	}
	p := &pending{req: req, done: make(chan contract.RequestResult, 1)}
	c.mu.Lock()
	c.pending = append(c.pending, p)
	c.byID[req.ID] = p
	close(c.added)
	c.added = make(chan struct{})
	c.mu.Unlock()
	defer c.forget(req.ID)

	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case res := <-p.done:
		return res, nil
	case <-t.C:
		return contract.RequestResult{}, ErrUnavailable
	case <-ctx.Done():
		return contract.RequestResult{}, ctx.Err()
	}
}

// Decode decodes the result of r into out.
func Decode(r contract.RequestResult, out any) error {
	if len(r.Result) == 0 {
		return errors.New("requests: the result is empty")
	}
	return json.Unmarshal(r.Result, out)
}

// NewID returns a fresh request id of the contract.RequestIDPattern form.
func NewID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error since Go 1.24
	return "r-" + hex.EncodeToString(b)
}

// Pending is the number of requests waiting for a result.
func (c *Client) Pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// forget drops request id from the queue: it got its result, or Do gave up on it.
func (c *Client) forget(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.byID[id]; !ok {
		return
	}
	delete(c.byID, id)
	for i, p := range c.pending {
		if p.req.ID == id {
			c.pending = append(c.pending[:i], c.pending[i+1:]...)
			break
		}
	}
}

// due hands out at most contract.RequestsMaxBatch requests: those never handed out, and those handed out longer than
// ResendAfter ago without a result. The added channel is the one to wait on when there are none.
func (c *Client) due() ([]contract.Request, <-chan struct{}) {
	resend := c.ResendAfter
	if resend <= 0 {
		resend = DefaultResendAfter
	}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []contract.Request
	for _, p := range c.pending {
		if len(out) == contract.RequestsMaxBatch {
			break
		}
		if p.sentAt.IsZero() || now.Sub(p.sentAt) >= resend {
			p.sentAt = now
			out = append(out, p.req)
		}
	}
	return out, c.added
}

// servePoll answers contract.Requests. wait_s is the number of seconds to hold the request open while there is
// nothing to ask, at most contract.RequestsMaxWait (more is cut to it); a request whose context ends meanwhile (the hub
// went away) is dropped without an answer.
func (c *Client) servePoll(w http.ResponseWriter, r *http.Request) {
	wait := 0
	if s := r.URL.Query().Get("wait_s"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, errorBody{"invalid", "wait_s is a number of seconds, 0 or more"})
			return
		}
		wait = min(n, contract.RequestsMaxWait)
	}
	deadline := time.NewTimer(time.Duration(wait) * time.Second)
	defer deadline.Stop()
	// A request handed out once is due again after ResendAfter, so a long wait looks again now and then.
	recheck := time.NewTicker(time.Second)
	defer recheck.Stop()
	for {
		reqs, added := c.due()
		if len(reqs) > 0 || wait == 0 {
			if reqs == nil {
				reqs = []contract.Request{}
			}
			writeJSON(w, http.StatusOK, contract.Requests{Requests: reqs})
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			writeJSON(w, http.StatusOK, contract.Requests{Requests: []contract.Request{}})
			return
		case <-added:
		case <-recheck.C:
		}
	}
}

// serveResult takes the result of one request: 204, also for an id the Client does not know (Do gave up on it).
func (c *Client) serveResult(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var res contract.RequestResult
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxResultBody)).Decode(&res); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{"invalid", "the body is not a request result"})
		return
	}
	c.mu.Lock()
	p := c.byID[id]
	c.mu.Unlock()
	if p != nil {
		c.forget(id) // answered: never handed out again
		select {
		case p.done <- res:
		default: // a second post of the same result
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

type errorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
