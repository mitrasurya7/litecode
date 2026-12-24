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
