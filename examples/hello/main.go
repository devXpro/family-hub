// Command hello is a sample Family Hub module: an MCP server that keeps short notes per family (account), in
// memory. It shows the parts every module needs: the identity verifier on every endpoint but health, the account
// taken only from the verified identity, the /hub/v1 endpoints, and tools whose annotations match the manifest.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	listenAddr  = ":8080" // http.port in hub-module.yaml
	maxNoteLen  = 2000
	maxNotes    = 1000
	maxGreeting = 100
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("hello stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	v, err := contract.NewVerifierFromEnv()
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: listenAddr, Handler: newHandler(v, newStore()), ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("hello listening", "addr", listenAddr)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// newHandler wires every endpoint of the contract. Each one but health checks the identity for its own scope.
func newHandler(v *contract.Verifier, s *store) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	// Stateless: every request is handled on its own, with the context of that request, so the account of a
	// tool call always comes from the identity of the call itself.
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return newMCPServer(s) },
		&mcp.StreamableHTTPOptions{Stateless: true})
	mux.Handle("/mcp", v.Middleware(contract.ScopeMCP)(mcpHandler))
	mux.Handle("GET "+contract.PathStatus, v.Middleware(contract.ScopeStatus)(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, contract.Status{Configured: true, Healthy: true})
		})))
	setup := v.Middleware(contract.ScopeSetup)(http.HandlerFunc(s.serveSetup))
	mux.Handle("GET "+contract.PathSetup, setup)
	mux.Handle("PUT "+contract.PathSetup, setup)
	mux.Handle("DELETE "+contract.PathAccount, v.Middleware(contract.ScopeDelete)(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			c, _ := contract.ClaimsFromContext(r.Context())
			s.deleteAccount(c.Account)
			w.WriteHeader(http.StatusNoContent)
		})))
	return mux
}

type noteAddIn struct {
	Text string `json:"text" jsonschema:"the note, up to 2000 characters"`
}

type noteListIn struct{}

func newMCPServer(s *store) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "hello", Version: "1.0.0"}, nil)
	mcp.AddTool(srv, &mcp.Tool{
		Name: "note_add", Title: "Add a note", Description: "Saves a short note for your family.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in noteAddIn) (*mcp.CallToolResult, any, error) {
		acc, err := account(ctx)
		if err != nil {
			return nil, nil, err
		}
		n, err := s.add(acc, in.Text)
		if err != nil {
			return nil, nil, err
		}
		return text(fmt.Sprintf("Saved. Your family has %d notes.", n)), nil, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "note_list", Title: "List notes", Description: "Lists your family's notes.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ noteListIn) (*mcp.CallToolResult, any, error) {
		acc, err := account(ctx)
		if err != nil {
			return nil, nil, err
		}
		greeting, notes := s.list(acc)
		var b strings.Builder
		if greeting != "" {
			b.WriteString(greeting + "\n")
		}
		if len(notes) == 0 {
			b.WriteString("No notes yet.")
		}
		for i, n := range notes {
			fmt.Fprintf(&b, "%d. %s\n", i+1, n)
		}
		return text(b.String()), nil, nil
	})
	return srv
}

// account returns the account of the verified identity. It is the only source of the account.
func account(ctx context.Context) (string, error) {
	c, ok := contract.ClaimsFromContext(ctx)
	if !ok || c.Account == "" {
		return "", errors.New("no identity")
	}
	return c.Account, nil
}

func text(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}

// store keeps everything per account, in memory.
type store struct {
	mu       sync.Mutex
	accounts map[string]*family
}

type family struct {
	greeting string
	notes    []string
}

func newStore() *store { return &store{accounts: map[string]*family{}} }

func (s *store) get(acc string) *family {
	f := s.accounts[acc]
	if f == nil {
		f = &family{}
		s.accounts[acc] = f
	}
	return f
}

func (s *store) add(acc, note string) (int, error) {
	note = strings.TrimSpace(note)
	switch {
	case note == "":
		return 0, errors.New("the note is empty")
	case utf8.RuneCountInString(note) > maxNoteLen:
		return 0, fmt.Errorf("the note is longer than %d characters", maxNoteLen)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.get(acc)
	if len(f.notes) >= maxNotes {
		return 0, fmt.Errorf("your family already has %d notes", maxNotes)
	}
	f.notes = append(f.notes, note)
	return len(f.notes), nil
}

func (s *store) list(acc string) (string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.accounts[acc]
	if f == nil {
		return "", nil
	}
	return f.greeting, append([]string(nil), f.notes...)
}

func (s *store) deleteAccount(acc string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.accounts, acc)
}

// serveSetup answers GET and PUT /hub/v1/setup. Values are never echoed back or logged; an empty value clears
// a field and a PUT without values changes nothing.
func (s *store) serveSetup(w http.ResponseWriter, r *http.Request) {
	c, _ := contract.ClaimsFromContext(r.Context())
	if r.Method == http.MethodPut {
		var req contract.SetupRequest
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid", "message": "the body is not a setup request"})
			return
		}
		for k, val := range req.Values {
			if k != "greeting" || utf8.RuneCountInString(val) > maxGreeting {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid", "message": "unknown field or value too long"})
				return
			}
		}
		if val, ok := req.Values["greeting"]; ok {
			s.mu.Lock()
			s.get(c.Account).greeting = strings.TrimSpace(val)
			s.mu.Unlock()
		}
	}
	greeting, _ := s.list(c.Account)
	writeJSON(w, http.StatusOK, contract.SetupState{Fields: map[string]bool{"greeting": greeting != ""}, Configured: true})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
