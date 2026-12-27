package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestRewriteBrowserMCPForLive(t *testing.T) {
	in := []pty.MCPServer{
		{
			Name: "playwright",
			Args: []string{"-y", "@playwright/mcp@latest", "--headless"},
		},
		{
			Name: "chrome-devtools",
			Args: []string{"-y", "chrome-devtools-mcp@latest"},
		},
		{
			Name: "other",
			Args: []string{"-y", "some-other-mcp"},
		},
	}

	got := rewriteBrowserMCPForLive(in, "http://127.0.0.1:9222")

	wantPW := []string{"-y", "@playwright/mcp@latest", "--cdp-endpoint", "http://127.0.0.1:9222"}
	if !reflect.DeepEqual(got[0].Args, wantPW) {
		t.Fatalf("playwright args = %v, want %v", got[0].Args, wantPW)
	}
	wantCD := []string{"-y", "chrome-devtools-mcp@latest", "--browserUrl", "http://127.0.0.1:9222"}
	if !reflect.DeepEqual(got[1].Args, wantCD) {
		t.Fatalf("chrome-devtools args = %v, want %v", got[1].Args, wantCD)
	}
	if !reflect.DeepEqual(got[2].Args, in[2].Args) {
		t.Fatalf("other args mutated = %v, want %v", got[2].Args, in[2].Args)
	}

	// Must not mutate input slice args.
	if !reflect.DeepEqual(in[0].Args, []string{"-y", "@playwright/mcp@latest", "--headless"}) {
		t.Fatalf("input playwright args were mutated: %v", in[0].Args)
	}

	// Empty cdpURL leaves servers unchanged.
	unchanged := rewriteBrowserMCPForLive(in, "")
	if !reflect.DeepEqual(unchanged, in) {
		t.Fatalf("empty cdpURL should not modify servers")
	}
}

func TestNormalizeLiveURL(t *testing.T) {
	cases := map[string]string{
		"":                    "about:blank",
		"5174":                "http://localhost:5174",
		":3000":               "http://localhost:3000",
		"localhost:8080/app":  "http://localhost:8080/app",
		"https://example.com": "https://example.com",
		"javascript:alert(1)": "",
	}
	for in, want := range cases {
		if got := normalizeLiveURL(in); got != want {
			t.Errorf("normalizeLiveURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLiveBrowserStatusAndStopIdle(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	srv := New(store, pty.NewManager(), nil)
	t.Cleanup(srv.Close)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/api/browser/live/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status code = %d, want 200", rec.Code)
	}
	var st liveBrowserStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if st.Running {
		t.Fatalf("expected idle browser to have running=false")
	}

	recStop := httptest.NewRecorder()
	srv.ServeHTTP(recStop, newLocalRequest(http.MethodPost, "/api/browser/live/stop", nil))
	if recStop.Code != http.StatusOK {
		t.Fatalf("stop code = %d, want 200", recStop.Code)
	}
}
