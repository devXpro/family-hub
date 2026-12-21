package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// The bundle's memory under big answers: the scenarios of the security review (docs/TESTING.md, "The bundle's
// memory"). They measure the heap, which the race detector and other tests running at once distort, so they run only
// with FH_BUNDLE_MEMORY=1, without -race and alone:
//
//	FH_BUNDLE_MEMORY=1 go test -count=1 -run TestBundleMemory -v ./internal/gateway/
//
// Each prints the heap in use at its peak over a settled base, the calls that passed and the calls the hub refused.

func memoryScenarios(t *testing.T) {
	t.Helper()
	if os.Getenv("FH_BUNDLE_MEMORY") != "1" {
		t.Skip("a measurement: set FH_BUNDLE_MEMORY=1 and run it without -race")
	}
}

// bigAnswer is a tools/call answer whose text has size bytes, framed as JSON or as one event of an event stream.
func bigAnswer(t *testing.T, size int, sse bool) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{
		"content": []any{map[string]any{"type": "text", "text": strings.Repeat("a", size)}}}})
	require.NoError(t, err)
	if sse {
		return append(append([]byte("event: message\ndata: "), b...), "\n\n"...)
	}
	return b
}

// answerBig makes photos' album_list answer with body, all calls at once once calls of them arrived (0: at once).
func (b *bundleHarness) answerBig(body []byte, sse bool, calls int) {
	var arrived atomic.Int64
	gate := make(chan struct{})
	if calls == 0 {
		close(gate)
	}
	b.photosMu.Lock()
	defer b.photosMu.Unlock()
	b.onPhotos = func(w http.ResponseWriter, method, tool string, _ map[string]any) bool {
		if method != "tools/call" || tool != "album_list" {
			return false
		}
		if calls > 0 && arrived.Add(1) == int64(calls) {
			close(gate)
		}
		select {
		case <-gate:
		case <-time.After(failsafe):
		}
		if sse {
			w.Header().Set("Content-Type", "text/event-stream")
		} else {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.Itoa(len(body))) // as fastmcp answers JSON
		}
		_, _ = w.Write(body)
		return true
	}
}

// heapPeak samples the heap in use until stop is closed and returns its peak.
func heapPeak(stop <-chan struct{}) <-chan uint64 {
	out := make(chan uint64, 1)
	go func() {
		var peak uint64
		var ms runtime.MemStats
		for {
			runtime.ReadMemStats(&ms)
			peak = max(peak, ms.HeapInuse)
			select {
			case <-stop:
				out <- peak
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	return out
}

func settledHeap() uint64 {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapInuse
}

// callAlbums posts a tools/call of photos_album_list with token and reports whether the answer carried the big text.
func (b *bundleHarness) callAlbums(t *testing.T, token string, id, size int) bool {
	t.Helper()
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"photos_album_list"}}`, id)
	req, err := http.NewRequest(http.MethodPost, b.hub.URL+"/mcp/all", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
	resp, err := b.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	n, _ := io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == http.StatusOK && n > int64(size)
}

func TestBundleMemoryUnderBigAnswers(t *testing.T) {
	memoryScenarios(t)
	for _, tc := range []struct {
		name  string
		calls int
		size  int
		sse   bool
	}{
		{"8 answers of 7.5 MiB (JSON)", 8, 15 << 19, false},
		{"8 answers of 7.5 MiB (event stream)", 8, 15 << 19, true},
		{"8 answers of 3.9 MiB (JSON)", 8, 39 << 20 / 10, false},
		{"8 answers of 3.9 MiB (event stream)", 8, 39 << 20 / 10, true},
		{"16 answers of 2 MiB (JSON)", 16, 2 << 20, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBundleHarness(t, Options{})
			b.gw.log = zap.NewNop()
			b.answerBig(bigAnswer(t, tc.size, tc.sse), tc.sse, tc.calls)
			require.Equal(t, http.StatusOK, b.rpc(t, "tok-all-alice", "2025-06-18",
				`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`).status)
			require.Equal(t, http.StatusOK, b.rpc(t, "tok-all-carol", "2025-06-18",
				`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`).status)
			base := settledHeap()
			stop := make(chan struct{})
			peak := heapPeak(stop)
			var wg sync.WaitGroup
			var passed atomic.Int64
			for i := range tc.calls {
				token := "tok-all-alice" // two families, half each
				if i%2 == 1 {
					token = "tok-all-carol"
				}
				wg.Go(func() {
					if b.callAlbums(t, token, i+1, tc.size) {
						passed.Add(1)
					}
				})
			}
			wg.Wait()
			close(stop)
			grew := <-peak - base
			t.Logf("%s: heap in use +%d MiB at its peak (%.1fx the answers' bytes); %d passed, %d refused",
				tc.name, grew>>20, float64(grew)/float64(tc.calls*tc.size), passed.Load(),
				int64(tc.calls)-passed.Load())
		})
	}
}

func TestBundleMemoryOfUnreadAnswers(t *testing.T) {
	memoryScenarios(t)
	for _, size := range []int{15 << 19, 39 << 20 / 10} {
		t.Run(fmt.Sprintf("6 unread answers of %.1f MiB", float64(size)/(1<<20)), func(t *testing.T) {
			b := newBundleHarness(t, Options{})
			b.gw.log = zap.NewNop()
			b.answerBig(bigAnswer(t, size, false), false, 0)
			require.Equal(t, http.StatusOK, b.rpc(t, "tok-all-alice", "2025-06-18",
				`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`).status)
			base := settledHeap()
			var bodies []io.ReadCloser
			for i := range 6 {
				body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"photos_album_list"}}`,
					i+1)
				req, err := http.NewRequest(http.MethodPost, b.hub.URL+"/mcp/all", bytes.NewReader([]byte(body)))
				require.NoError(t, err)
				req.Header.Set("Authorization", "Bearer tok-all-alice")
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json, text/event-stream")
				req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
				resp, err := b.client.Do(req) //nolint:bodyclose // left unread on purpose, closed after the measurement
				require.NoError(t, err)
				bodies = append(bodies, resp.Body) // not read
			}
			var held uint64
			for range 20 {
				time.Sleep(100 * time.Millisecond)
				held = max(held, settledHeap()-min(settledHeap(), base))
			}
			t.Logf("6 unread answers of %.1f MiB: %d MiB stay on the heap after a GC while the client waits",
				float64(size)/(1<<20), held>>20)
			for _, rc := range bodies {
				_, _ = io.Copy(io.Discard, rc)
				_ = rc.Close()
			}
		})
	}
}
