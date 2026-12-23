package livetest

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

func testJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	var b bytes.Buffer
	require.NoError(t, jpeg.Encode(&b, img, nil))
	return b.Bytes()
}

// TestClient: against a stand-in of the hub's viewer route, the client sends the session header, turns every message
// into its event and sends every kind of input as the contract writes it.
func TestClient(t *testing.T) {
	frame := testJPEG(t)
	got := make(chan string, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/account/modules/browser/live/l-0123456789abcdef" ||
			r.Header.Get("Authorization") != "Session tok" || r.Header.Get("User-Agent") != UserAgent {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ctx := context.Background()
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"t":"session","title":"Shop: captcha"}`)) // the hub's, first
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"t":"meta","w":1280,"h":800,"title":"Shop"}`))
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"t":"state","state":"live"}`))
		_ = c.Write(ctx, websocket.MessageBinary, append([]byte{contract.LiveFrame}, frame...))
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"t":"other"}`))
		for range 9 {
			_, msg, err := c.Read(ctx)
			if err != nil {
				return
			}
			got <- string(msg)
		}
		_ = c.Close(contract.LiveCloseEnded, "ended")
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := Dial(ctx, Config{Hub: srv.URL, Module: "browser", Session: "l-0123456789abcdef", Token: "nope"})
	require.ErrorContains(t, err, "401")
	_, err = Dial(ctx, Config{Hub: srv.URL, Module: "browser", Session: "../x", Token: "tok"})
	require.Error(t, err)
	_, err = Dial(ctx, Config{Hub: "ftp://x", Module: "browser", Session: "l-0123456789abcdef", Token: "tok"})
	require.Error(t, err)

	c, err := Dial(ctx, Config{Hub: srv.URL + "/", Module: "browser", Session: "l-0123456789abcdef", Token: "tok"})
	require.NoError(t, err)
	ev, err := c.Next(ctx)
	require.NoError(t, err)
	assert.Equal(t, KindSession, ev.Kind)
	assert.Equal(t, contract.LiveSessionInfo{T: "session", Title: "Shop: captcha"}, ev.Session)
	ev, err = c.Next(ctx)
	require.NoError(t, err)
	assert.Equal(t, KindMeta, ev.Kind)
	assert.Equal(t, contract.LiveMeta{T: "meta", W: 1280, H: 800, Title: "Shop"}, ev.Meta)
	ev, err = c.Next(ctx)
	require.NoError(t, err)
	assert.Equal(t, KindState, ev.Kind)
	assert.Equal(t, contract.LiveStateLive, ev.State.State)
	ev, err = c.Wait(ctx, KindFrame)
	require.NoError(t, err)
	assert.Equal(t, contract.LiveFrame, ev.Type)
	assert.Equal(t, frame, ev.Frame)
	ev, err = c.Next(ctx)
	require.NoError(t, err)
	assert.Equal(t, KindText, ev.Kind)

	require.NoError(t, c.Hello(ctx, 390, 844, 3))
	require.NoError(t, c.Click(ctx, 0.5, 0.25))
	require.NoError(t, c.Wheel(ctx, 0.5, 0.5, 0, 120))
	require.NoError(t, c.Press(ctx, "Enter", "Enter", "shift"))
	require.NoError(t, c.Text(ctx, "hello"))
	require.NoError(t, c.Done(ctx))
	for _, want := range []string{
		`{"t":"hello","w":390,"h":844,"scale":3}`,
		`{"t":"pointer","phase":"down","x":0.5,"y":0.25,"button":"left"}`,
		`{"t":"pointer","phase":"up","x":0.5,"y":0.25,"button":"left"}`,
		`{"t":"wheel","x":0.5,"y":0.5,"dx":0,"dy":120}`,
		`{"t":"key","phase":"down","key":"Enter","code":"Enter","mods":["shift"]}`,
		`{"t":"key","phase":"up","key":"Enter","code":"Enter","mods":["shift"]}`,
		`{"t":"text","text":"hello"}`,
		`{"t":"done"}`,
	} {
		assert.JSONEq(t, want, <-got)
	}
	require.NoError(t, c.Pointer(ctx, "move", 0, 0, ""))
	assert.JSONEq(t, `{"t":"pointer","phase":"move","x":0,"y":0}`, <-got, "x and y 0 are sent")
	ev, err = c.Next(ctx)
	require.NoError(t, err)
	assert.Equal(t, KindClose, ev.Kind)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseEnded), ev.Code)
	assert.Equal(t, "ended", ev.Reason)
	_, err = c.Next(ctx)
	assert.ErrorIs(t, err, ErrClosed)
}

func TestSaveFrame(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "frames")
	frame := testJPEG(t)
	p, err := SaveFrame(dir, 7, frame, false)
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(p, "frame-00007.jpg"))
	b, err := os.ReadFile(p) //nolint:gosec // G304: the test's own file
	require.NoError(t, err)
	assert.Equal(t, frame, b)
	p, err = SaveFrame(dir, 8, frame, true)
	require.NoError(t, err)
	b, err = os.ReadFile(p) //nolint:gosec // G304: the test's own file
	require.NoError(t, err)
	assert.Equal(t, []byte("\x89PNG"), b[:4])
	_, err = SaveFrame(dir, 9, []byte("not a jpeg"), true)
	assert.Error(t, err)
}

func TestPersonFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "person.json")
	p := Person{Hub: "https://hub.example.net", UserHandle: []byte("user")}
	_, err := LoadPerson(path)
	require.Error(t, err)
	require.NoError(t, os.WriteFile(path, []byte(`{"hub":"x"}`), 0o600))
	_, err = LoadPerson(path)
	require.Error(t, err, "no passkey in it")
	p2, _, err := SignUp(context.Background(), nil, "not a url", "", "", "")
	require.Error(t, err)
	assert.Empty(t, p2.Hub)
	require.NoError(t, SavePerson(path, p))
	st, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())
}
