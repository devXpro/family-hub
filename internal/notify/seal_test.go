package notify

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/pushrelay"
)

// vectors is docs/snippets/push-vector.json.
type vectors struct {
	Cases []struct {
		Name      string          `json:"name"`
		Key       string          `json:"key"`
		Nonce     string          `json:"nonce"`
		Bundle    string          `json:"bundle"`
		Device    string          `json:"device"`
		AAD       string          `json:"aad"`
		Plain     json.RawMessage `json:"plain"`
		Plaintext string          `json:"plaintext"`
		S         string          `json:"s"`
	} `json:"cases"`
	Refuse []struct {
		Name string `json:"name"`
		Key  string `json:"key"`
		AAD  string `json:"aad"`
		S    string `json:"s"`
	} `json:"refuse"`
}

func readVectors(t *testing.T) vectors {
	t.Helper()
	b, err := os.ReadFile("../../docs/snippets/push-vector.json")
	require.NoError(t, err)
	var v vectors
	require.NoError(t, json.Unmarshal(b, &v))
	require.Len(t, v.Cases, 3)
	require.Len(t, v.Refuse, 4)
	return v
}

func std(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	require.NoError(t, err)
	return b
}

// TestSealVectors: the hub's sealer writes every vector's s from its key, nonce and plaintext; the plaintext is the
// hub's own JSON of plain, padded; every s opens; every refusal fails.
func TestSealVectors(t *testing.T) {
	v := readVectors(t)
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			key, nonce, plaintext := std(t, c.Key), std(t, c.Nonce), std(t, c.Plaintext)
			assert.Equal(t, c.AAD, string(AAD(c.Bundle, c.Device)))

			var p Plain
			require.NoError(t, json.Unmarshal(c.Plain, &p))
			mine, err := json.Marshal(p)
			require.NoError(t, err)
			assert.Equal(t, plaintext, Pad(mine), "the hub's JSON of plain, padded, is the vector's plaintext")
			assert.Equal(t, mine, Unpad(plaintext))

			s, err := SealWith(key, nonce, AAD(c.Bundle, c.Device), plaintext)
			require.NoError(t, err)
			assert.Equal(t, c.S, s)

			opened, err := Open(key, []byte(c.AAD), c.S)
			require.NoError(t, err)
			assert.Equal(t, plaintext, opened)

			random, err := Seal(key, c.Bundle, c.Device, mine)
			require.NoError(t, err)
			assert.NotEqual(t, c.S, random, "a random nonce")
			opened, err = Open(key, []byte(c.AAD), random)
			require.NoError(t, err)
			assert.Equal(t, plaintext, opened)
		})
	}
	for _, r := range v.Refuse {
		t.Run(r.Name, func(t *testing.T) {
			_, err := Open(std(t, r.Key), []byte(r.AAD), r.S)
			assert.ErrorIs(t, err, ErrSealed)
		})
	}
	_, err := Open(bytes.Repeat([]byte{1}, 32), nil, "not base64!")
	assert.ErrorIs(t, err, ErrSealed)
	_, err = Open(bytes.Repeat([]byte{1}, 32), nil, "AAAA")
	assert.ErrorIs(t, err, ErrSealed, "shorter than a nonce and a tag")
	_, err = SealWith([]byte("short"), make([]byte, 12), nil, nil) //nolint:gosec // a deliberately bad key: SealWith must refuse it
	assert.Error(t, err)
	_, err = SealWith(bytes.Repeat([]byte{1}, 32), make([]byte, 8), nil, nil) //nolint:gosec // a deliberately short nonce: SealWith must refuse it
	assert.Error(t, err)
}

func TestPad(t *testing.T) {
	for n, want := range map[int]int{0: 256, 1: 256, 255: 256, 256: 512, 257: 512} {
		got := Pad(bytes.Repeat([]byte{'x'}, n))
		assert.Len(t, got, want, "%d bytes", n)
		assert.Zero(t, got[len(got)-1], "at least one zero byte")
	}
	assert.Equal(t, sealedSize(10), len(mustSeal(t, 10)))
	assert.Equal(t, sealedSize(256), len(mustSeal(t, 256)))
}

func mustSeal(t *testing.T, n int) string {
	t.Helper()
	s, err := Seal(bytes.Repeat([]byte{1}, 32), "b", "d", bytes.Repeat([]byte{'x'}, n))
	require.NoError(t, err)
	return s
}

func openPayload(t *testing.T, key []byte, bundle, device string, payload []byte) (Plain, map[string]any) { //nolint:unparam // a watch's bundle opens the same way
	t.Helper()
	var outer map[string]any
	require.NoError(t, json.Unmarshal(payload, &outer))
	assert.Equal(t, device, outer["r"])
	padded, err := Open(key, AAD(bundle, device), outer["s"].(string))
	require.NoError(t, err)
	var p Plain
	require.NoError(t, json.Unmarshal(Unpad(padded), &p))
	return p, outer
}

func TestBuildPayload(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	tgt := sealTarget{key: key, bundle: iosApp, device: "dAlice-iPhone-000001"}
	p := Plain{V: 1, Hub: hubURL, Kind: "alert", ID: "ntf_aaaaaaaaaaaaaaaa", Module: "notes",
		ModuleName: "Hello notes", Title: "Route", Body: "Open it.", URL: "https://maps.example.org/r"}

	b, err := buildPayload(p, pushrelay.PushAlert, tgt)
	require.NoError(t, err)
	got, outer := openPayload(t, key, iosApp, tgt.device, b)
	assert.Equal(t, p, got)
	assert.Equal(t, map[string]any{"alert": map[string]any{"title-loc-key": "PUSH_TITLE", "loc-key": "PUSH_BODY"},
		"sound": "default", "mutable-content": float64(1), "interruption-level": "active"}, outer["aps"])
	assert.Len(t, outer, 3, "aps, r and s only")

	p.Urgent = true
	b, err = buildPayload(p, pushrelay.PushAlert, tgt)
	require.NoError(t, err)
	_, outer = openPayload(t, key, iosApp, tgt.device, b)
	assert.Equal(t, "time-sensitive", outer["aps"].(map[string]any)["interruption-level"])

	call := Plain{V: 1, Hub: hubURL, Kind: "call", ID: "ntf_aaaaaaaaaaaaaaaa", Title: "Pills", T0: 1, Exp: 2,
		Cap: "cap", API: hubURL + PublicPrefix}
	b, err = buildPayload(call, pushrelay.PushVoIP, tgt)
	require.NoError(t, err)
	got, outer = openPayload(t, key, iosApp, tgt.device, b)
	assert.Equal(t, call, got)
	assert.Len(t, outer, 2, "r and s only")

	_, err = buildPayload(call, "background", tgt)
	assert.Error(t, err)
}

// TestBuildPayloadFitsTheLimit: an alert at the contract's longest, in four-byte characters, is shortened to fit
// 4096 bytes: its body loses its end and ends with "…"; the rest stays whole.
func TestBuildPayloadFitsTheLimit(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	tgt := sealTarget{key: key, bundle: iosApp, device: strings.Repeat("d", 64)}
	long := func(n int) string { return strings.Repeat("🙂", n) }
	p := Plain{V: 1, Hub: hubURL, Kind: "alert", ID: "ntf_aaaaaaaaaaaaaaaa", Module: "notes",
		ModuleName: strings.Repeat("N", 64), Title: long(100), Subtitle: long(100), Body: long(500),
		URL: "https://example.com/" + strings.Repeat("u", 1000), Urgent: true}
	b, err := buildPayload(p, pushrelay.PushAlert, tgt)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(b), 4096)
	got, _ := openPayload(t, key, iosApp, tgt.device, b)
	assert.Equal(t, p.Title, got.Title)
	assert.Equal(t, p.Subtitle, got.Subtitle)
	assert.Equal(t, p.URL, got.URL)
	assert.True(t, strings.HasSuffix(got.Body, "…"))
	assert.True(t, strings.HasPrefix(p.Body, strings.TrimSuffix(got.Body, "…")))
	assert.Less(t, utf8.RuneCountInString(got.Body), 500)
	assert.Greater(t, utf8.RuneCountInString(got.Body), 50, "as little as needed")

	// A call at its longest fits 5120 bytes as it is.
	call := Plain{V: 1, Hub: hubURL, Kind: "call", ID: "ntf_aaaaaaaaaaaaaaaa", Module: "notes",
		ModuleName: strings.Repeat("N", 64), Title: long(100), Subtitle: long(100), Body: long(500),
		Speech: long(500), T0: 1765357200000, Exp: 1765357245000, Cap: strings.Repeat("c", 43),
		API: hubURL + PublicPrefix}
	b, err = buildPayload(call, pushrelay.PushVoIP, tgt)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(b), 5120)
	got, _ = openPayload(t, key, iosApp, tgt.device, b)
	assert.True(t, strings.HasSuffix(got.Body, "…") || got.Body == call.Body)
	assert.Equal(t, call.Title, got.Title)
}
