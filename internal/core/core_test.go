package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"

	gk "github.com/devXpro/mcp-gatekeeper/core"
	gkoauth "github.com/devXpro/mcp-gatekeeper/oauth"
	"github.com/devXpro/mcp-gatekeeper/store"
)

func TestNewID(t *testing.T) {
	re := regexp.MustCompile(`^acc_[a-z2-7]{16}$`)
	seen := map[string]bool{}
	for range 100 {
		id := NewID(PrefixAccount)
		if !re.MatchString(id) {
			t.Fatalf("NewID = %q, want acc_ + 16 base32 characters", id)
		}
		if seen[id] {
			t.Fatalf("NewID repeated %q", id)
		}
		seen[id] = true
	}
}

func TestClientIP(t *testing.T) {
	tests := []struct {
		name    string
		mode    ClientIPMode
		headers map[string]string
		want    string
	}{
		{"cloudflare header", ClientIPCloudflare, map[string]string{"CF-Connecting-IP": "203.0.113.7"}, "203.0.113.7"},
		{"cloudflare without header falls back to peer", ClientIPCloudflare, nil, "192.0.2.1"},
		{"forwarded takes the last hop", ClientIPForwarded, map[string]string{"X-Forwarded-For": "1.1.1.1, 198.51.100.9"}, "198.51.100.9"},
		{"remote ignores headers", ClientIPRemote, map[string]string{"CF-Connecting-IP": "203.0.113.7"}, "192.0.2.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = "192.0.2.1:1234"
			for k, v := range tt.headers {
				r.Header.Set(k, v)
			}
			if got := ClientIP(r, tt.mode); got != tt.want {
				t.Fatalf("ClientIP = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestViewerContext(t *testing.T) {
	if _, ok := ViewerFrom(context.Background()); ok {
		t.Fatal("empty context has a viewer")
	}
	v := Viewer{Person: Person{ID: "per_x", Name: "Alice"}}
	got, ok := ViewerFrom(WithViewer(context.Background(), v))
	if !ok || got.Person.ID != "per_x" {
		t.Fatalf("ViewerFrom = %+v, %v", got, ok)
	}
}

func TestAppOf(t *testing.T) {
	apps := NativeApps{{ID: "desk", Name: "Desk", Ports: []int{8700}}, {ID: "notes", Name: "Notes"}}
	for a, want := range map[Assistant]string{
		"app:desk":  "desk",
		"app:notes": "notes",
		"app:other": "", // not declared
		"app:":      "",
		"app:Desk":  "",
		"desk":      "",
		"chatgpt":   "",
		"claude":    "",
		"site":      "",
		"":          "",
	} {
		got, ok := apps.AppOf(a)
		if got != want || ok != (want != "") {
			t.Errorf("AppOf(%q) = %q, %v; want %q", a, got, ok, want)
		}
		if got, ok := NativeApps(nil).AppOf(a); ok {
			t.Errorf("no app declared, but AppOf(%q) = %q", a, got)
		}
	}
}

func TestAppIDOf(t *testing.T) {
	for a, want := range map[Assistant]string{
		"app:desk": "desk", "app:other": "other", // declared or not
		"app:": "", "app:Desk": "", "app:d": "", "desk": "", "chatgpt": "", "": "",
	} {
		got, ok := AppIDOf(a)
		if got != want || ok != (want != "") {
			t.Errorf("AppIDOf(%q) = %q, %v; want %q", a, got, ok, want)
		}
	}
}

func TestIsAppClient(t *testing.T) {
	for a, want := range map[Assistant]bool{
		"app:memoapp": true, "app:desk": true, "app:": true,
		AssistantChatGPT: false, AssistantClaude: false, "site": false, "xapp:memoapp": false,
	} {
		if got := IsAppClient(a); got != want {
			t.Errorf("IsAppClient(%q) = %v, want %v", a, got, want)
		}
	}
}

// TestParseNativeApps: FH_NATIVE_APPS declares the native apps, by default none (an app's redirect may use
// only its ports when it has them).
func TestParseNativeApps(t *testing.T) {
	desk := NativeApp{ID: "desk", Name: "Desk", Ports: []int{8700}, Schemes: []string{"com.example.desk"}}
	tests := []struct {
		name, in string
		want     NativeApps
	}{
		{"blank: none", "", nil},
		{"separators and spaces only: none", " ; ;", nil},
		{"an id and a name", "desk:Desk", NativeApps{{ID: "desk", Name: "Desk"}}},
		{"a port and a scheme", "desk:Desk:8700:com.example.desk", NativeApps{desk}},
		{"a trailing separator", "desk:Desk:8700:com.example.desk;", NativeApps{desk}},
		{"empty fields", "desk:Desk::", NativeApps{{ID: "desk", Name: "Desk"}}},
		{"a scheme without a port", "desk:Desk::com.example.desk",
			NativeApps{{ID: "desk", Name: "Desk", Schemes: []string{"com.example.desk"}}}},
		{"two apps, lists and spaces",
			" desk : Desk on the Mac : 8700, 8701 : com.example.desk , com.example.desk-beta ; notes-2:Нотатки:9000 ",
			NativeApps{
				{ID: "desk", Name: "Desk on the Mac", Ports: []int{8700, 8701},
					Schemes: []string{"com.example.desk", "com.example.desk-beta"}},
				{ID: "notes-2", Name: "Нотатки", Ports: []int{9000}},
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseNativeApps(tt.in)
			if err != nil {
				t.Fatalf("ParseNativeApps(%q): %v", tt.in, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("ParseNativeApps(%q) = %+v, want %+v", tt.in, got, tt.want)
			}
		})
	}
}

// TestParsedAppsPassTheOAuthServer: the OAuth server accepts every value ParseNativeApps accepts, up to its limits, so
// a hub never fails its start on apps its configuration let through.
func TestParsedAppsPassTheOAuthServer(t *testing.T) {
	apps, err := ParseNativeApps("desk:Desk on the Mac:8700,8701:com.example.desk,com.example.desk-beta;" +
		"notes-2:Нотатки:9000;x1:" + strings.Repeat("я", 64) + "::a." + strings.Repeat("b", 126) + ";" +
		strings.Repeat("z", 31) + ":Z")
	if err != nil || len(apps) != 4 {
		t.Fatalf("ParseNativeApps = %+v, %v", apps, err)
	}
	_, err = gkoauth.New(gkoauth.Options{
		Site:  Site{PublicURL: "https://hub.example.com", RPID: "hub.example.com", ClientIP: ClientIPRemote},
		Brand: gk.Brand{Product: "Family Hub"}, TxnBindingOff: true, Paths: MCPPaths,
		Store: struct{ store.Store }{}, Sessions: struct{ gk.Sessions }{}, Catalog: struct{ gk.ResourceCatalog }{},
		NativeApps: apps,
	})
	if err != nil {
		t.Fatalf("the OAuth server refuses %+v: %v", apps, err)
	}
}

func TestParseNativeAppsRefuses(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"an id alone", "desk", "not <id>:<name>"},
		{"a field too many", "desk:Desk:8700:com.example.desk:x", "not <id>:<name>"},
		{"an id with a capital", "Desk:Desk", `app id "Desk"`},
		{"an id of one letter", "d:Desk", `app id "d"`},
		{"an id with a dot", "desk.app:Desk", `app id "desk.app"`},
		{"an id too long", "d" + strings.Repeat("e", 31) + ":Desk", "does not match"},
		{"an app twice", "desk:Desk;desk:Other", `app "desk" twice`},
		{"no name", "desk:", `name ""`},
		{"a blank name", "desk: ", `name ""`},
		{"a name too long", "desk:" + strings.Repeat("я", 65), "1 to 64 characters"},
		{"a control in the name", "desk:De\x07sk", "none of them invisible"},
		{"a format character in the name", "desk:De\u200bsk", "none of them invisible"},
		{"a line separator in the name", "desk:De\u2028sk", "none of them invisible"},
		{"broken UTF-8 in the name", "desk:De\xffsk", "none of them invisible"},
		{"port 0", "desk:Desk:0", `port "0"`},
		{"a port too high", "desk:Desk:65536", `port "65536"`},
		{"a port that is no number", "desk:Desk:http", `port "http"`},
		{"a port twice", "desk:Desk:8700,8700", `port "8700"`},
		{"a scheme without a dot", "desk:Desk::desk", `scheme "desk"`},
		{"a scheme with a capital", "desk:Desk::Com.Example.Desk", `scheme "Com.Example.Desk"`},
		{"a scheme too long", "desk:Desk::com." + strings.Repeat("e", 125), "at most 128 characters"},
		{"a scheme twice in an app", "desk:Desk::com.example.desk,com.example.desk", "has too"},
		{"a scheme of two apps", "desk:Desk::com.example.desk;notes:Notes::com.example.desk", `app "desk" has too`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseNativeApps(tt.in)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ParseNativeApps(%q) = %+v, %v; want an error with %q", tt.in, got, err, tt.want)
			}
		})
	}
}
