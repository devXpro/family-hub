package notify

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/core"
)

// PublicPrefix is the public call API and the devices' own updates (docs/PUSH.md): no session, the hub's public
// limits, and the same 404 for whatever is unknown or wrong.
const PublicPrefix = "/api/notify/public/v1"

// errNoCall is every unknown call, device or capability: the one 404 of the public routes.
var errNoCall = errors.New("notify: not found")

// maxPublicBody caps the body of a public route.
const maxPublicBody = 4 << 10

// callAnswer is the body of POST …/calls/{call}/answer and …/decline.
type callAnswer struct {
	Cap    string `json:"cap"`
	Device string `json:"device"`
}

// callState is the answer of GET …/calls/{call}.
type callState struct {
	State  string `json:"state"`
	Device string `json:"device,omitempty"`
}

// getCall is GET …/calls/{call}?cap=: the state of the call for any of its capabilities. A request with a valid
// capability is not charged to its address (SR1-12): only a ringing device has one, and it must always get through.
// A call whose person the owner left out of its module reads missed, as one past its end, so the device stops ringing,
// and the call is made due to end.
func (s *Service) getCall(c *gin.Context) {
	it, ok := s.callWithCap(c, c.Query("cap"), "", false)
	if !ok {
		return
	}
	out, err := s.leftOutOf(c.Request.Context(), it)
	if err != nil {
		s.fail(c, err)
		return
	}
	if out {
		s.leftOut(c, it)
		c.JSON(http.StatusOK, callState{State: CallMissed})
		return
	}
	st := callState{State: it.Call.State}
	switch {
	case st.State == CallRinging && !s.now().Before(it.Call.Exp.Add(callGrace)):
		st.State = CallMissed // the sweep has not come by yet
	case st.State == CallAnswered || st.State == CallDeclined:
		st.Device = it.Call.By
	}
	c.JSON(http.StatusOK, st)
}

// answerCall is POST …/calls/{call}/answer or …/decline: the first answer or decline of a ringing call decides it,
// with the capability of the device named (any of the call's when none is named); a later one changes nothing. A
// request with a valid capability is not charged to its address. A call whose person the owner left out of its module
// is answered as an unknown call, changes nothing, and is made due to end.
func (s *Service) answerCall(state string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body callAnswer
		if err := decodeBody(c, &body, maxPublicBody); err != nil {
			if s.allowPublic(c, true) {
				s.fail(c, err)
			}
			return
		}
		it, ok := s.callWithCap(c, body.Cap, body.Device, true)
		if !ok || !s.publicMay(c, it, true) {
			return
		}
		if err := s.Answer(c.Request.Context(), c.Param("call"), body.Cap, body.Device, state); err != nil {
			s.failPublic(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

// callWithCap is the call of the route when capability (of device, when not empty) is one of its own. Otherwise the
// request is charged to its client address (write: the POST bucket) and answered: 429 past the limit, else the one
// 404; ok is false then.
func (s *Service) callWithCap(c *gin.Context, capability, device string, write bool) (Item, bool) {
	it, err := s.callOf(c.Request.Context(), c.Param("call"))
	if err == nil && targetOfCap(it, capability, device) >= 0 {
		return it, true
	}
	if !s.allowPublic(c, write) {
		return Item{}, false
	}
	if err == nil {
		err = errNoCall
	}
	s.failPublic(c, err)
	return Item{}, false
}

// Answer records that device answered (CallAnswered) or declined (CallDeclined) call id with its capability. A
// call that no longer rings is left as it is; an unknown call, device or capability is errNoCall.
func (s *Service) Answer(ctx context.Context, id, capability, device, state string) error {
	if state != CallAnswered && state != CallDeclined {
		return fmt.Errorf("notify: %q is no answer", state)
	}
	for range 5 {
		it, err := s.callOf(ctx, id)
		if err != nil {
			return err
		}
		i := targetOfCap(it, capability, device)
		if i < 0 {
			return errNoCall
		}
		now := s.now()
		if it.Call.State != CallRinging || !now.Before(it.Call.Exp.Add(callGrace)) {
			return nil
		}
		it.Call.State, it.Call.By = state, it.Targets[i].Name
		s.finish(&it, Result{State: state, Device: it.Targets[i].Name}, now)
		err = s.Store.UpdateItem(ctx, it)
		if !errors.Is(err, core.ErrConflict) {
			return err
		}
	}
	return fmt.Errorf("notify: call %s keeps changing", id)
}

// callOf is the call id whose capabilities are still kept, or errNoCall.
func (s *Service) callOf(ctx context.Context, id string) (Item, error) {
	if !ntfPattern.MatchString(id) {
		return Item{}, errNoCall
	}
	it, err := s.Store.GetItem(ctx, id)
	if errors.Is(err, core.ErrNotFound) {
		return Item{}, errNoCall
	}
	if err != nil {
		return Item{}, err
	}
	if it.Call == nil || it.CapsUntil != nil && !s.now().Before(*it.CapsUntil) {
		return Item{}, errNoCall
	}
	return it, nil
}

// targetOfCap is the index of the target whose capability is capability (and whose device is device, when not empty), or
// -1. Every target is compared, in constant time each.
func targetOfCap(it Item, capability, device string) int {
	if capability == "" {
		return -1
	}
	sum := sha256.Sum256([]byte(capability))
	found := -1
	for i, t := range it.Targets {
		if len(t.CapHash) == len(sum) && subtle.ConstantTimeCompare(t.CapHash, sum[:]) == 1 &&
			(device == "" || t.Device == device) {
			found = i
		}
	}
	return found
}

// failPublic answers an error of a public route: errNoCall is 404 not_found, the rest 500.
func (s *Service) failPublic(c *gin.Context, err error) {
	if errors.Is(err, errNoCall) {
		notFound(c)
		return
	}
	s.fail(c, err)
}
