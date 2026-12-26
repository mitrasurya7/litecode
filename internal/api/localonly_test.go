package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// newLocalRequest is httptest.NewRequest with a loopback Host so it passes localOnly.
func newLocalRequest(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Host = "localhost:27480"
	return req
}

func TestLocalOnly(t *testing.T) {
	h := localOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	cases := []struct {
		name, host, origin string
		want               int
	}{
		{"loopback no origin", "127.0.0.1:27480", "", http.StatusOK},
		{"localhost same origin", "localhost:27480", "http://localhost:27480", http.StatusOK},
		{"ipv6 loopback", "[::1]:27480", "", http.StatusOK},
		{"vite dev origin", "localhost:5173", "http://localhost:5173", http.StatusOK},
		{"dns rebinding host", "evil.com:27480", "", http.StatusForbidden},
		{"lan host", "192.168.1.5:27480", "", http.StatusForbidden},
		{"cross-site origin", "localhost:27480", "https://evil.com", http.StatusForbidden},
		{"null origin", "localhost:27480", "null", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/mcp-servers", nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d", rec.Code, tc.want)
			}
		})
	}
}
