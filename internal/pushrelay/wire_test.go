package pushrelay

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAuthorizationRoundTrip(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	sign := func(m []byte) []byte { return ed25519.Sign(priv, m) }
	body := []byte(`{"token":"ab"}`)
	now := time.Unix(1765357200, 0)
	h := Authorization(pub, sign, http.MethodPost, SendPath, body, now)

	got, err := Verify(h, http.MethodPost, SendPath, body, now.Add(30*time.Second))
	require.NoError(t, err)
	require.Equal(t, pub, got)

	_, err = Verify(h, http.MethodPost, SendPath, []byte(`{"token":"cd"}`), now)
	require.ErrorIs(t, err, ErrSignature)
	_, err = Verify(h, http.MethodPost, InfoPath, body, now)
	require.ErrorIs(t, err, ErrSignature)
	_, err = Verify(h, http.MethodPost, SendPath, body, now.Add(2*time.Minute))
	require.ErrorIs(t, err, ErrClock)
	_, err = Verify("Bearer x", http.MethodPost, SendPath, body, now)
	require.ErrorIs(t, err, ErrNotSigned)
}
