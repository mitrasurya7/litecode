package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBuildListenURL(t *testing.T) {
	tests := []struct {
		name     string
		flagAddr string
		bound    net.Addr
		want     string
	}{
		{
			name:     "default wildcard port",
			flagAddr: ":27480",
			want:     "http://localhost:27480",
		},
		{
			name:     "explicit ipv4",
			flagAddr: "127.0.0.1:9090",
			want:     "http://127.0.0.1:9090",
		},
		{
			name:     "all ipv4 interfaces",
			flagAddr: "0.0.0.0:27480",
			want:     "http://localhost:27480",
		},
		{
			name:     "all ipv6 interfaces",
			flagAddr: "[::]:27480",
			want:     "http://localhost:27480",
		},
		{
			name:     "ipv6 loopback",
			flagAddr: "[::1]:27480",
			want:     "http://[::1]:27480",
		},
		{
			name:     "ephemeral port with bound addr",
			flagAddr: ":0",
			bound:    &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 41234},
			want:     "http://localhost:41234",
		},
		{
			name:     "ephemeral port without bound addr",
			flagAddr: ":0",
			want:     "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildListenURL(tc.flagAddr, tc.bound)
			if got != tc.want {
				t.Fatalf("buildListenURL(%q, %v) = %q, want %q", tc.flagAddr, tc.bound, got, tc.want)
			}
		})
	}
}

func TestIsLiteCodeHealthy(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok","service":"litecode"}`))
	}))
	defer okSrv.Close()

	legacyOkSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer legacyOkSrv.Close()

	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","service":"something-else"}`))
	}))
	defer otherSrv.Close()

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer errSrv.Close()

	if !isLiteCodeHealthy(okSrv.URL) {
		t.Fatal("expected litecode health endpoint to be recognized")
	}
	if !isLiteCodeHealthy(legacyOkSrv.URL) {
		t.Fatal("expected legacy litecode health endpoint to be recognized")
	}
	if isLiteCodeHealthy(otherSrv.URL) {
		t.Fatal("expected non-litecode service to be rejected")
	}
	if isLiteCodeHealthy(errSrv.URL) {
		t.Fatal("expected HTTP 503 service to be rejected")
	}
	if isLiteCodeHealthy("http://127.0.0.1:1") {
		t.Fatal("expected unreachable endpoint to return false")
	}
}
