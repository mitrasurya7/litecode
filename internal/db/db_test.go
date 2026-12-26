package db

import (
	"context"
	"errors"
	"testing"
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
