package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"litecode/internal/db"
	"litecode/internal/pty"
)

func TestIDEsListAndOpenValidation(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer store.Close()

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	srv := httptest.NewServer(New(store, ptyMgr, nil))
	defer srv.Close()

	// 1. List IDEs succeeds.
	resp, err := http.Get(srv.URL + "/api/ides")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/ides: status=%v err=%v", resp.StatusCode, err)
	}
	var listResp struct {
		IDEs []IDEInfo `json:"ides"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listResp); err != nil {
		t.Fatalf("decode ides: %v", err)
	}
	resp.Body.Close()

	// 2. Unknown IDE command rejected with 400.
	body, _ := json.Marshal(map[string]string{"ide_id": "rm-rf", "path": "/tmp"})
	resp, err = http.Post(srv.URL+"/api/open", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST /api/open bad ide: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown ide_id, got %d", resp.StatusCode)
	}

	// 3. Unregistered path rejected with 403 when a valid IDE exists.
	if len(listResp.IDEs) > 0 {
		body, _ = json.Marshal(map[string]string{"ide_id": listResp.IDEs[0].ID, "path": t.TempDir()})
		resp, err = http.Post(srv.URL+"/api/open", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("POST /api/open unregistered: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for unregistered path, got %d", resp.StatusCode)
		}
	}
}
