package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestStoreWorkspaceAndSessionCRUD(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	ctx := context.Background()

	ws, err := store.CreateWorkspace(ctx, Workspace{
		ID:       "ws-1",
		Name:     "demo",
		RepoPath: "/tmp/demo",
	})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if ws.ID != "ws-1" || ws.Name != "demo" {
		t.Fatalf("unexpected workspace: %+v", ws)
	}

	list, err := store.ListWorkspaces(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListWorkspaces: got %d, err=%v", len(list), err)
	}

	sess, err := store.CreateSession(ctx, Session{
		ID:           "sess-1",
		WorkspaceID:  ws.ID,
		Title:        "Fix bug",
		BranchName:   "litecode/sess-1",
		WorktreePath: "/tmp/demo/.litecode/worktrees/sess-1",
		AgentCommand: "echo hi",
		Status:       "running",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.Status != "running" || sess.Title != "Fix bug" {
		t.Fatalf("unexpected session: %+v", sess)
	}

	if err := store.UpdateSessionStatus(ctx, sess.ID, "completed"); err != nil {
		t.Fatalf("UpdateSessionStatus: %v", err)
	}
	got, err := store.GetSession(ctx, sess.ID)
	if err != nil || got.Status != "completed" {
		t.Fatalf("GetSession after update: got %+v, err=%v", got, err)
	}

	// Invalid status must be rejected by SQLite CHECK constraint.
	if err := store.UpdateSessionStatus(ctx, sess.ID, "invalid"); err == nil {
		t.Fatal("expected error for invalid status")
	}

	// Deleting workspace cascades to sessions.
	if err := store.DeleteWorkspace(ctx, ws.ID); err != nil {
		t.Fatalf("DeleteWorkspace: %v", err)
	}
	if _, err := store.GetSession(ctx, sess.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after cascade delete, got %v", err)
	}
}

func TestSessionEventsPersistenceAndStaleCleanup(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	ws, err := store.CreateWorkspace(ctx, Workspace{ID: "w1", Name: "demo", RepoPath: "/tmp/demo"})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	sess, err := store.CreateSession(ctx, Session{
		ID:           "s1",
		WorkspaceID:  ws.ID,
		Title:        "chat",
		BranchName:   "litecode/s1",
		WorktreePath: "/tmp/demo/.litecode/worktrees/s1",
		AgentCommand: "agy acp --stdio --sandbox",
		Status:       "running",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	if err := store.AppendSessionEvent(ctx, sess.ID, `{"type":"user","text":"hello"}`); err != nil {
		t.Fatalf("AppendSessionEvent 1: %v", err)
	}
	if err := store.AppendSessionEvent(ctx, sess.ID, `{"type":"assistant_chunk","text":"hi"}`); err != nil {
		t.Fatalf("AppendSessionEvent 2: %v", err)
	}

	events, err := store.ListSessionEvents(ctx, sess.ID)
	if err != nil || len(events) != 2 {
		t.Fatalf("ListSessionEvents: got %d (%v), err=%v", len(events), events, err)
	}

	if err := store.MarkRunningSessionsIdle(ctx); err != nil {
		t.Fatalf("MarkRunningSessionsIdle: %v", err)
	}
	got, err := store.GetSession(ctx, sess.ID)
	if err != nil || got.Status != "idle" {
		t.Fatalf("expected idle status after cleanup, got %+v err=%v", got, err)
	}
}

func TestSubagentHierarchyAndCascadeDelete(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	ws, err := store.CreateWorkspace(ctx, Workspace{ID: "w1", Name: "demo", RepoPath: "/tmp/demo"})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	parent, err := store.CreateSession(ctx, Session{
		ID:           "p1",
		WorkspaceID:  ws.ID,
		Title:        "Parent task",
		BranchName:   "litecode/p1",
		WorktreePath: "/tmp/demo/.litecode/worktrees/p1",
		AgentCommand: "sh",
		Status:       "running",
	})
	if err != nil {
		t.Fatalf("CreateSession parent: %v", err)
	}

	child, err := store.CreateSession(ctx, Session{
		ID:              "c1",
		WorkspaceID:     ws.ID,
		ParentSessionID: parent.ID,
		Role:            "Researcher",
		Title:           "Research API",
		BranchName:      "litecode/sub-c1",
		WorktreePath:    "/tmp/demo/.litecode/worktrees/c1",
		AgentCommand:    "sh",
		Status:          "running",
	})
	if err != nil {
		t.Fatalf("CreateSession child: %v", err)
	}
	if child.ParentSessionID != parent.ID || child.Role != "Researcher" {
		t.Fatalf("unexpected child fields: %+v", child)
	}

	grandchild, err := store.CreateSession(ctx, Session{
		ID:              "g1",
		WorkspaceID:     ws.ID,
		ParentSessionID: child.ID,
		Role:            "Test Writer",
		Title:           "Write unit tests",
		BranchName:      "litecode/sub-g1",
		WorktreePath:    "/tmp/demo/.litecode/worktrees/g1",
		AgentCommand:    "sh",
		Status:          "running",
	})
	if err != nil {
		t.Fatalf("CreateSession grandchild: %v", err)
	}

	children, err := store.ListChildSessions(ctx, parent.ID)
	if err != nil || len(children) != 1 || children[0].ID != child.ID {
		t.Fatalf("ListChildSessions: got %+v err=%v", children, err)
	}

	desc, err := store.ListDescendantSessions(ctx, parent.ID)
	if err != nil || len(desc) != 2 {
		t.Fatalf("ListDescendantSessions: got %+v err=%v", desc, err)
	}
	// Deepest descendant must come first for safe teardown.
	if desc[0].ID != grandchild.ID || desc[1].ID != child.ID {
		t.Fatalf("expected bottom-up order [g1, c1], got [%s, %s]", desc[0].ID, desc[1].ID)
	}

	// Deleting parent cascades to all descendants.
	if err := store.DeleteSession(ctx, parent.ID); err != nil {
		t.Fatalf("DeleteSession parent: %v", err)
	}
	if _, err := store.GetSession(ctx, child.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected child deleted on parent cascade, got %v", err)
	}
	if _, err := store.GetSession(ctx, grandchild.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected grandchild deleted on parent cascade, got %v", err)
	}
}

func TestSessionModelAndAppSettingsPersistence(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	ws, err := store.CreateWorkspace(ctx, Workspace{ID: "w-m", Name: "demo", RepoPath: "/tmp/demo"})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	sess, err := store.CreateSession(ctx, Session{
		ID:           "s-m",
		WorkspaceID:  ws.ID,
		Title:        "Model test",
		BranchName:   "main",
		WorktreePath: "/tmp/demo",
		AgentCommand: "agy acp --stdio",
		ModelID:      "Gemini Neon (Medium)",
		Status:       "idle",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if sess.ModelID != "Gemini Neon (Medium)" {
		t.Fatalf("expected ModelID persisted on create, got %q", sess.ModelID)
	}

	if err := store.UpdateSessionModel(ctx, sess.ID, "Gemini Neon (Low)"); err != nil {
		t.Fatalf("UpdateSessionModel: %v", err)
	}
	got, err := store.GetSession(ctx, sess.ID)
	if err != nil || got.ModelID != "Gemini Neon (Low)" {
		t.Fatalf("expected updated ModelID, got %+v err=%v", got, err)
	}

	if err := store.UpdateSessionAgent(ctx, sess.ID, "codex app-server", "gpt-5.4", "running"); err != nil {
		t.Fatalf("UpdateSessionAgent: %v", err)
	}
	got, err = store.GetSession(ctx, sess.ID)
	if err != nil || got.AgentCommand != "codex app-server" || got.ModelID != "gpt-5.4" || got.Status != "running" {
		t.Fatalf("unexpected session after UpdateSessionAgent: %+v err=%v", got, err)
	}

	if err := store.SetAppSetting(ctx, "prefs", `{"defaultModelId":"Gemini Neon (Low)"}`); err != nil {
		t.Fatalf("SetAppSetting 1: %v", err)
	}
	if err := store.SetAppSetting(ctx, "prefs", `{"defaultModelId":"codex:gpt-5.4"}`); err != nil {
		t.Fatalf("SetAppSetting upsert: %v", err)
	}
	settings, err := store.ListAppSettings(ctx)
	if err != nil {
		t.Fatalf("ListAppSettings: %v", err)
	}
	if settings["prefs"] != `{"defaultModelId":"codex:gpt-5.4"}` {
		t.Fatalf("unexpected app_settings[prefs]: %q", settings["prefs"])
	}
}

func TestPairedDevicesCRUDAndExpiry(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	future := now.Add(24 * time.Hour)
	past := now.Add(-1 * time.Hour)

	d1, err := store.CreatePairedDevice(ctx, PairedDevice{
		ID:        "dev-1",
		Name:      "Pixel 9",
		TokenHash: "hash-1",
		ExpiresAt: &future,
	})
	if err != nil {
		t.Fatalf("CreatePairedDevice 1: %v", err)
	}
	if d1.IsExpired(now) {
		t.Fatal("expected dev-1 not expired")
	}

	d2, err := store.CreatePairedDevice(ctx, PairedDevice{
		ID:        "dev-2",
		Name:      "Old Tablet",
		TokenHash: "hash-2",
		ExpiresAt: &past,
	})
	if err != nil {
		t.Fatalf("CreatePairedDevice 2: %v", err)
	}
	if !d2.IsExpired(now) {
		t.Fatal("expected dev-2 to be expired")
	}

	got, err := store.GetPairedDeviceByTokenHash(ctx, "hash-1")
	if err != nil || got.ID != "dev-1" || got.Name != "Pixel 9" {
		t.Fatalf("GetPairedDeviceByTokenHash: got %+v, err=%v", got, err)
	}

	if err := store.TouchPairedDeviceLastSeen(ctx, "dev-1"); err != nil {
		t.Fatalf("TouchPairedDeviceLastSeen: %v", err)
	}
	got, err = store.GetPairedDeviceByTokenHash(ctx, "hash-1")
	if err != nil || got.LastSeenAt == nil {
		t.Fatalf("expected LastSeenAt populated after touch, got %+v err=%v", got, err)
	}

	list, err := store.ListPairedDevices(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListPairedDevices: got %d, err=%v", len(list), err)
	}

	if err := store.DeletePairedDevice(ctx, "dev-1"); err != nil {
		t.Fatalf("DeletePairedDevice: %v", err)
	}
	if _, err := store.GetPairedDeviceByTokenHash(ctx, "hash-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestCompactSessionTurnEventsAndPagination(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	if _, err := store.CreateWorkspace(ctx, Workspace{ID: "w-c", Name: "demo", RepoPath: "/tmp/demo"}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if _, err := store.CreateSession(ctx, Session{
		ID:           "s-c",
		WorkspaceID:  "w-c",
		Title:        "compact",
		BranchName:   "main",
		WorktreePath: "/tmp/demo",
		AgentCommand: "sh",
		Status:       "idle",
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Previous turn (before last user event) should remain untouched.
	if err := store.AppendSessionEvent(ctx, "s-c", `{"type":"assistant_chunk","text":"old1"}`); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendSessionEvent(ctx, "s-c", `{"type":"assistant_chunk","text":"old2"}`); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendSessionEvent(ctx, "s-c", `{"type":"user","text":"current prompt"}`); err != nil {
		t.Fatal(err)
	}

	// Current turn: 50 assistant_chunk -> tool_call -> 5 thought -> 4 thought_chunk -> 3 thinking_chunk -> done
	var expectedAssistant strings.Builder
	for i := 0; i < 50; i++ {
		part := fmt.Sprintf("tok%d ", i)
		expectedAssistant.WriteString(part)
		payload, _ := json.Marshal(map[string]any{"type": "assistant_chunk", "text": part})
		if err := store.AppendSessionEvent(ctx, "s-c", string(payload)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.AppendSessionEvent(ctx, "s-c", `{"type":"tool_call","name":"read_file"}`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		payload, _ := json.Marshal(map[string]any{"type": "thought", "text": fmt.Sprintf("t%d ", i)})
		if err := store.AppendSessionEvent(ctx, "s-c", string(payload)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 4; i++ {
		payload, _ := json.Marshal(map[string]any{"type": "thought_chunk", "text": fmt.Sprintf("tc%d", i)})
		if err := store.AppendSessionEvent(ctx, "s-c", string(payload)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		payload, _ := json.Marshal(map[string]any{"type": "thinking_chunk", "text": fmt.Sprintf("c%d", i)})
		if err := store.AppendSessionEvent(ctx, "s-c", string(payload)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.AppendSessionEvent(ctx, "s-c", `{"type":"done"}`); err != nil {
		t.Fatal(err)
	}

	if err := store.CompactSessionTurnEvents(ctx, "s-c"); err != nil {
		t.Fatalf("CompactSessionTurnEvents: %v", err)
	}

	events, err := store.ListSessionEvents(ctx, "s-c")
	if err != nil {
		t.Fatalf("ListSessionEvents: %v", err)
	}
	// Expected: old1, old2, user, 1 assistant_chunk, tool_call, 1 thought, 1 thought_chunk, 1 thinking_chunk, done = 9
	if len(events) != 9 {
		t.Fatalf("expected 9 events after compaction, got %d: %v", len(events), events)
	}

	var compactedAssistant map[string]any
	if err := json.Unmarshal([]byte(events[3]), &compactedAssistant); err != nil {
		t.Fatalf("unmarshal compacted assistant: %v", err)
	}
	if compactedAssistant["type"] != "assistant_chunk" || compactedAssistant["text"] != expectedAssistant.String() {
		t.Fatalf("unexpected compacted assistant: %+v", compactedAssistant)
	}
	if !strings.Contains(events[4], `"tool_call"`) {
		t.Fatalf("expected tool_call at index 4, got %s", events[4])
	}
	if !strings.Contains(events[5], `"t0 t1 t2 t3 t4 "`) {
		t.Fatalf("expected compacted thought at index 5, got %s", events[5])
	}
	if !strings.Contains(events[6], `"thought_chunk"`) || !strings.Contains(events[6], `"tc0tc1tc2tc3"`) {
		t.Fatalf("expected compacted thought_chunk at index 6, got %s", events[6])
	}
	if !strings.Contains(events[7], `"c0c1c2"`) {
		t.Fatalf("expected compacted thinking_chunk at index 7, got %s", events[7])
	}
	if events[8] != `{"type":"done"}` {
		t.Fatalf("expected done at index 8, got %s", events[8])
	}

	// Verify cursor pagination on the 9 remaining events.
	page1, err := store.ListSessionEventsPage(ctx, "s-c", 0, 0, 3)
	if err != nil || len(page1) != 3 {
		t.Fatalf("ListSessionEventsPage latest 3: got %d, err=%v", len(page1), err)
	}
	if page1[0].ID >= page1[1].ID || page1[1].ID >= page1[2].ID {
		t.Fatalf("expected ascending IDs in page1, got %+v", page1)
	}

	pageBefore, err := store.ListSessionEventsPage(ctx, "s-c", page1[0].ID, 0, 3)
	if err != nil || len(pageBefore) != 3 {
		t.Fatalf("ListSessionEventsPage beforeID: got %d, err=%v", len(pageBefore), err)
	}
	if pageBefore[2].ID >= page1[0].ID {
		t.Fatalf("expected pageBefore IDs < page1[0].ID")
	}

	pageAfter, err := store.ListSessionEventsPage(ctx, "s-c", 0, pageBefore[2].ID, 10)
	if err != nil || len(pageAfter) != 3 {
		t.Fatalf("ListSessionEventsPage afterID: got %d, err=%v", len(pageAfter), err)
	}
	if pageAfter[0].ID != page1[0].ID {
		t.Fatalf("expected pageAfter[0] to match page1[0], got %d vs %d", pageAfter[0].ID, page1[0].ID)
	}
}

func TestCompactSessionTurnEventsFallbackOnUserSubstring(t *testing.T) {
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	if _, err := store.CreateWorkspace(ctx, Workspace{ID: "w-fb", Name: "demo", RepoPath: "/tmp/demo"}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if _, err := store.CreateSession(ctx, Session{
		ID:           "s-fb",
		WorkspaceID:  "w-fb",
		Title:        "fallback",
		BranchName:   "main",
		WorktreePath: "/tmp/demo",
		AgentCommand: "sh",
		Status:       "idle",
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	if err := store.AppendSessionEvent(ctx, "s-fb", `{"type":"assistant_chunk","text":"prior"}`); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendSessionEvent(ctx, "s-fb", `{"type":"assistant_chunk","text":"turn"}`); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendSessionEvent(ctx, "s-fb", `{"type":"user","text":"go"}`); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendSessionEvent(ctx, "s-fb", `{"type":"assistant_chunk","text":"hello "}`); err != nil {
		t.Fatal(err)
	}
	// Contains literal `"user"` substring so LIKE '%"user"%' matches this row instead of the real user event.
	if err := store.AppendSessionEvent(ctx, "s-fb", `{"type":"assistant_chunk","text":"\"user\" guide"}`); err != nil {
		t.Fatal(err)
	}

	if err := store.CompactSessionTurnEvents(ctx, "s-fb"); err != nil {
		t.Fatalf("CompactSessionTurnEvents: %v", err)
	}

	events, err := store.ListSessionEvents(ctx, "s-fb")
	if err != nil {
		t.Fatalf("ListSessionEvents: %v", err)
	}
	// Expected: prior, turn, user, compacted("hello \"user\" guide") = 4
	if len(events) != 4 {
		t.Fatalf("expected 4 events after fallback compaction, got %d: %v", len(events), events)
	}
	var last map[string]any
	if err := json.Unmarshal([]byte(events[3]), &last); err != nil {
		t.Fatalf("unmarshal compacted event: %v", err)
	}
	if last["text"] != `hello "user" guide` {
		t.Fatalf("unexpected compacted text: %q", last["text"])
	}
}

func TestSpawnProposalStatesCascadeDelete(t *testing.T) {
	ctx := context.Background()
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	ws, err := store.CreateWorkspace(ctx, Workspace{ID: "ws-sp", Name: "repo", RepoPath: "/tmp/repo"})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	sess, err := store.CreateSession(ctx, Session{
		ID:           "s-sp-1",
		WorkspaceID:  ws.ID,
		Title:        "t1",
		BranchName:   "main",
		WorktreePath: "/tmp/repo",
		AgentCommand: "acp",
		Status:       "idle",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	if err := store.UpsertSpawnProposalState(ctx, sess.ID, "prop-1", SpawnProposalState{Status: "spawned", Count: 2}); err != nil {
		t.Fatalf("UpsertSpawnProposalState spawned: %v", err)
	}
	if err := store.UpsertSpawnProposalState(ctx, sess.ID, "prop-2", SpawnProposalState{Status: "dismissed", Count: 0}); err != nil {
		t.Fatalf("UpsertSpawnProposalState dismissed: %v", err)
	}

	// Update existing key
	if err := store.UpsertSpawnProposalState(ctx, sess.ID, "prop-1", SpawnProposalState{Status: "spawned", Count: 3}); err != nil {
		t.Fatalf("UpsertSpawnProposalState update: %v", err)
	}

	got, err := store.ListSpawnProposalStates(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ListSpawnProposalStates: %v", err)
	}
	if len(got) != 2 || got["prop-1"].Count != 3 || got["prop-1"].Status != "spawned" || got["prop-2"].Status != "dismissed" {
		t.Fatalf("unexpected states: %+v", got)
	}

	// Deleting the session must cascade-delete spawn_proposal_states rows
	if err := store.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	var remaining int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM spawn_proposal_states WHERE session_id = ?`, sess.ID).Scan(&remaining); err != nil {
		t.Fatalf("count remaining: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("expected 0 spawn_proposal_states after session delete, got %d", remaining)
	}
}

func TestUpdateSessionPermissionStatus(t *testing.T) {
	ctx := context.Background()
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	ws, err := store.CreateWorkspace(ctx, Workspace{ID: "ws-perm", Name: "Perm", RepoPath: "/tmp/perm"})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	sess, err := store.CreateSession(ctx, Session{
		ID:           "sess-perm",
		WorkspaceID:  ws.ID,
		Title:        "Perm Test",
		BranchName:   "main",
		WorktreePath: "/tmp/perm",
		AgentCommand: "acp",
		Status:       "idle",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Insert numeric and string raw_id permission_request events.
	if err := store.AppendSessionEvent(ctx, sess.ID, `{"type":"permission_request","raw_id":7,"title":"Run cmd"}`); err != nil {
		t.Fatalf("AppendSessionEvent 1: %v", err)
	}
	if err := store.AppendSessionEvent(ctx, sess.ID, `{"type":"permission_request","raw_id":"req-9","title":"Edit file"}`); err != nil {
		t.Fatalf("AppendSessionEvent 2: %v", err)
	}

	if err := store.UpdateSessionPermissionStatus(ctx, sess.ID, []byte(`7`), "resolved", "Allowed"); err != nil {
		t.Fatalf("UpdateSessionPermissionStatus numeric: %v", err)
	}
	if err := store.UpdateSessionPermissionStatus(ctx, sess.ID, []byte(`"req-9"`), "resolved", "Denied"); err != nil {
		t.Fatalf("UpdateSessionPermissionStatus string: %v", err)
	}
	// Updating an already resolved request must be a no-op.
	if err := store.UpdateSessionPermissionStatus(ctx, sess.ID, []byte(`7`), "resolved", "Denied"); err != nil {
		t.Fatalf("UpdateSessionPermissionStatus repeat: %v", err)
	}

	events, err := store.ListSessionEvents(ctx, sess.ID)
	if err != nil {
		t.Fatalf("ListSessionEvents: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}
	if !strings.Contains(events[0], `"status":"resolved"`) || !strings.Contains(events[0], `"text":"Allowed"`) {
		t.Fatalf("unexpected first event: %s", events[0])
	}
	if !strings.Contains(events[1], `"status":"resolved"`) || !strings.Contains(events[1], `"text":"Denied"`) {
		t.Fatalf("unexpected second event: %s", events[1])
	}
}
