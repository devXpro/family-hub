package pushrelay

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestEndToEnd: a hub's Client, through a relay served over HTTP, to the fake Apple and back.
func TestEndToEnd(t *testing.T) {
	r := newRig(t)
	srv := httptest.NewServer(r.s.Handler())
	t.Cleanup(srv.Close)
	h := newHub(t)
	c := NewClient(srv.URL+"/", h.key, nil)
	c.now = r.clock.Now

	info, err := c.Info(context.Background())
	require.NoError(t, err)
	require.Equal(t, Info{Version: "1.2.3", Topics: DefaultTopics, Envs: []string{EnvProduction}}, info)

	in := voip(token(1))
	a, err := c.Send(context.Background(), in)
	require.NoError(t, err)
	require.Equal(t, Answer{Status: http.StatusOK, APNsID: in.ID}, a)
	reqs := r.apns.Requests()
	require.Len(t, reqs, 1)
	require.Equal(t, "/3/device/"+token(1), reqs[0].Path)
	require.Equal(t, string(in.Payload), string(reqs[0].Body))

	// Apple's 410 is an answer, not an error.
	r.apns.Answer(http.StatusGone, "Unregistered")
	a, err = c.Send(context.Background(), alert(token(2)))
	require.NoError(t, err)
	require.Equal(t, http.StatusGone, a.Status)
	require.Equal(t, "Unregistered", a.Reason)

	// The relay's own refusals are *RefusalError, with Retry-After on 429.
	bad := voip(token(3))
	bad.Topic = "com.example.other.voip"
	_, err = c.Send(context.Background(), bad)
	var refusal *RefusalError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, http.StatusForbidden, refusal.Status)
	require.Equal(t, RefusedTopic, refusal.Refusal.Error)
	require.Contains(t, err.Error(), "403 topic")

	r.apns.Answer(http.StatusOK, "")
	for range voipPairBurst - 1 {
		_, err := c.Send(context.Background(), voip(token(1)))
		require.NoError(t, err)
	}
	_, err = c.Send(context.Background(), voip(token(1)))
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, http.StatusTooManyRequests, refusal.Status)
	require.Equal(t, RefusedRateLimited, refusal.Refusal.Error)
	require.Equal(t, 120*time.Second, refusal.RetryAfter, "the hub's share of the device: one VoIP push every 2 minutes")

	// A sandbox push to a relay whose key serves production only: 403 env, and nothing reaches Apple.
	sandbox := alert(token(6))
	sandbox.Env = EnvSandbox
	before := len(r.apns.Requests())
	_, err = c.Send(context.Background(), sandbox)
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, http.StatusForbidden, refusal.Status)
	require.Equal(t, RefusedEnv, refusal.Refusal.Error)
	require.Len(t, r.apns.Requests(), before)

	r.apns.Answer(http.StatusForbidden, "InvalidProviderToken")
	_, err = c.Send(context.Background(), alert(token(4)))
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, http.StatusBadGateway, refusal.Status)
	require.Equal(t, RefusedKey, refusal.Refusal.Error)

	// A hub whose clock is off is refused.
	c.now = func() time.Time { return r.clock.Now().Add(2 * time.Minute) }
	_, err = c.Send(context.Background(), alert(token(5)))
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, http.StatusUnauthorized, refusal.Status)
	require.Equal(t, RefusedUnauthorized, refusal.Refusal.Error)
}

// TestClientOnOtherAnswers: a refusal that is not the relay's JSON keeps its status; a transport error comes back as
// it is.
func TestClientOnOtherAnswers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7")
		http.Error(w, "<html>bad gateway</html>", http.StatusServiceUnavailable)
	}))
	h := newHub(t)
	c := NewClient(srv.URL, h.key, srv.Client())
	_, err := c.Send(context.Background(), voip(token(1)))
	var refusal *RefusalError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, http.StatusServiceUnavailable, refusal.Status)
	require.Empty(t, refusal.Refusal.Error)
	require.Equal(t, 7*time.Second, refusal.RetryAfter)
	require.Equal(t, "push relay: 503 Service Unavailable", err.Error())
	_, err = c.Info(context.Background())
	require.ErrorAs(t, err, &refusal)

	srv.Close()
	_, err = c.Send(context.Background(), voip(token(1)))
	require.Error(t, err)
	require.False(t, errors.As(err, &refusal))
}
