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

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The bundle's memory under big answers and bursts: the scenarios of the security reviews (docs/TESTING.md, "The
// bundle's memory"). They measure the heap, which the race detector and other tests running at once distort, so they
// run only with FH_BUNDLE_MEMORY=1, without -race and alone:
//
//	FH_BUNDLE_MEMORY=1 go test -count=1 -run TestBundleMemory -v ./internal/gateway/
//
// Each prints the heap in use at its peak over a settled base and the calls that passed. A tool call's answer streams
// through as at a module door, so its heap does not grow with the answer's size or shape; the shapes' scenario
// fails when it does (more than memoryBound).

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

// answerBig makes photos' album_list answer with body (its "id":<n> the call's own id), all calls at once once calls
// of them arrived (0: at once).
func (b *bundleHarness) answerBig(body []byte, sse bool, calls int) {
	var arrived atomic.Int64
	gate := make(chan struct{})
	if calls == 0 {
		close(gate)
	}
	b.photosMu.Lock()
	defer b.photosMu.Unlock()
	b.onPhotosCall = func(w http.ResponseWriter, tool string, id json.RawMessage) bool {
		if tool != "album_list" {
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
			w.Header().Set("Content-Length", strconv.Itoa(lenWithID(body, id))) // as fastmcp answers JSON
		}
		writeWithID(w, body, id)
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

// memoryBound is the most the heap may grow by in the shapes' scenario: the copies of a streamed answer in flight are
// small buffers, whatever the answer's size.
const memoryBound = 48 << 20

// shapedAnswer is a tools/call answer of about size bytes made of the given shape (the second review's shapes, which
// cost the SDK's decoding ten to forty times their bytes).
func shapedAnswer(shape string, size int) []byte {
	var b strings.Builder
	b.Grow(size + 256)
	b.WriteString(`{"jsonrpc":"2.0","id":1,"result":{`)
	fill := func(item string) {
		for first := true; b.Len()+len(item)+8 < size; first = false {
			if !first {
				b.WriteByte(',')
			}
			b.WriteString(item)
		}
	}
	switch shape {
	case "text":
		b.WriteString(`"content":[{"type":"text","text":"`)
		b.WriteString(strings.Repeat("a", size-b.Len()-8))
		b.WriteString(`"}]`)
	case "images":
		b.WriteString(`"content":[`)
		fill(`{"type":"image"}`)
		b.WriteString(`]`)
	case "texts":
		b.WriteString(`"content":[`)
		fill(`{"type":"text","text":"a"}`)
		b.WriteString(`]`)
	case "objects":
		b.WriteString(`"content":[],"structuredContent":[`)
		fill(`{}`)
		b.WriteString(`]`)
	case "numbers":
		b.WriteString(`"content":[],"structuredContent":[`)
		fill(`1e20`)
		b.WriteString(`]`)
	case "records":
		b.WriteString(`"content":[{"type":"text","text":"see the structured result"}],"structuredContent":{"items":[`)
		fill(`{"id":"m_0123456789","date":"2026-12-01","title":"Lunch","kind":"meal","price":12.5,"paid":true,"n":3,` +
			`"by":"Bob"}`)
		b.WriteString(`]}`)
	case "ids":
		b.WriteString(`"content":[{"type":"text","text":"see the structured result"}],"structuredContent":{"items":[`)
		fill(`{"id":12345}`)
		b.WriteString(`]}`)
	case "mentions": // every word a renamed tool of photos: the rewrite replaces each
		b.WriteString(`"content":[{"type":"text","text":"`)
		b.WriteString(strings.Repeat("album_list ", (size-b.Len()-8)/len("album_list ")))
		b.WriteString(`"}]`)
	case "escaped mentions": // the same, each with an escape the rewrite holds back with it
		mention := "album" + u("005f") + "list "
		b.WriteString(`"content":[{"type":"text","text":"`)
		b.WriteString(strings.Repeat(mention, (size-b.Len()-8)/len(mention)))
		b.WriteString(`"}]`)
	case "structured mentions":
		b.WriteString(`"content":[],"structuredContent":{"items":[`)
		fill(`{"next":"album_show","data":"album_list","t":["album_list"]}`)
		b.WriteString(`]}`)
	}
	b.WriteString(`}}`)
	return []byte(b.String())
}

func TestBundleMemoryOfAnswerShapes(t *testing.T) {
	memoryScenarios(t)
	size := 39 << 20 / 10
	for _, shape := range []string{"text", "records", "ids", "texts", "images", "objects", "numbers", "mentions",
		"escaped mentions", "structured mentions"} {
		for _, sse := range []bool{false, true} {
			for _, calls := range []int{1, 2, 4} {
				name := fmt.Sprintf("%s x%d", shape, calls)
				if sse {
					name += " (event stream)"
				}
				t.Run(name, func(t *testing.T) {
					b := newBundleHarness(t, Options{})
					b.gw.log = zap.NewNop()
					body := shapedAnswer(shape, size)
					if sse {
						body = append(append([]byte("event: message\ndata: "), body...), "\n\n"...)
					}
					b.answerBig(body, sse, calls)
					base := settledHeap()
					stop := make(chan struct{})
					peak := heapPeak(stop)
					var wg sync.WaitGroup
					var passed atomic.Int64
					tokens := []string{"tok-all-alice", "tok-all-bob", "tok-all-carol", "tok-all-carol"}
					for i := range calls {
						wg.Go(func() {
							if b.callAlbums(t, tokens[i], i+1, size/2) {
								passed.Add(1)
							}
						})
					}
					wg.Wait()
					close(stop)
					grew := max(<-peak, base) - base
					t.Logf("%s: answer %d KiB; heap in use +%d MiB at its peak; %d passed", name, len(body)>>10,
						grew>>20, passed.Load())
					require.EqualValues(t, calls, passed.Load())
					require.Less(t, grew, uint64(memoryBound), "the heap grows with the answer")
				})
			}
		}
	}
}

func TestBundleMemoryOfAListBurst(t *testing.T) {
	memoryScenarios(t)
	b := newBundleHarness(t, Options{})
	b.gw.log = zap.NewNop()
	id := "abcdefghijklmnopqrstuvwxyzabcde" // a module whose renamed mentions grow its definitions twelve times
	man := contract.Manifest{Contract: contract.Version, ID: id, Name: "Inflate", Version: "1.0.0",
		HTTP:  contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "a_", Title: "A", Access: contract.AccessRead}}}
	b.addModule(t, man, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), []any{map[string]any{"name": "a_",
		"description": strings.Repeat("a_ ", (499<<10)/3), "inputSchema": map[string]any{"type": "object"}}})
	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	for _, ids := range [][]core.ModuleID{{"notes", "photos"}, {"notes", "photos", core.ModuleID(id)}} {
		b.sel.set("per_alice", ids...)
		first := b.rpc(t, "tok-all-alice", "2025-06-18", list)
		require.Equal(t, http.StatusOK, first.status)
		base := settledHeap()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		stop := make(chan struct{})
		peak := heapPeak(stop)
		start := time.Now()
		for range 10 {
			var wg sync.WaitGroup
			for range 16 { // the in-flight cap of one account in "all"
				wg.Go(func() { b.rpc(t, "tok-all-alice", "2025-06-18", list) })
			}
			wg.Wait()
		}
		took := time.Since(start)
		close(stop)
		runtime.ReadMemStats(&after)
		t.Logf("modules %v: the answer %d KiB; 10 bursts of 16 tools/list in %v, heap in use +%d MiB at its peak, "+
			"%d KiB allocated per request", ids, len(first.body)>>10, took, (max(<-peak, base)-base)>>20,
			(after.TotalAlloc-before.TotalAlloc)/160>>10)
	}
}
