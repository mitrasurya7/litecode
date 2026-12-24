package api

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type IDEInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Command string `json:"command"`
}

var knownIDEs = []IDEInfo{
	{ID: "cursor", Name: "Cursor", Command: "cursor"},
	{ID: "windsurf", Name: "Windsurf", Command: "windsurf"},
	{ID: "code", Name: "VS Code", Command: "code"},
	{ID: "code-insiders", Name: "VS Code Insiders", Command: "code-insiders"},
	{ID: "codium", Name: "VSCodium", Command: "codium"},
	{ID: "zed", Name: "Zed", Command: "zed"},
	{ID: "antigravity", Name: "Antigravity IDE", Command: "antigravity"},
	{ID: "goland", Name: "GoLand", Command: "goland"},
	{ID: "webstorm", Name: "WebStorm", Command: "webstorm"},
	{ID: "idea", Name: "IntelliJ IDEA", Command: "idea"},
	{ID: "pycharm", Name: "PyCharm", Command: "pycharm"},
	{ID: "subl", Name: "Sublime Text", Command: "subl"},
}

func detectIDEs() []IDEInfo {
	found := make([]IDEInfo, 0, 4)
	for _, ide := range knownIDEs {
		if path, err := exec.LookPath(ide.Command); err == nil && path != "" {
			found = append(found, ide)
		}
	}
	var fm IDEInfo
	switch runtime.GOOS {
	case "darwin":
		fm = IDEInfo{ID: "finder", Name: "Finder", Command: "open"}
	case "windows":
		fm = IDEInfo{ID: "explorer", Name: "File Explorer", Command: "explorer"}
	default:
		fm = IDEInfo{ID: "file-manager", Name: "File Manager", Command: "xdg-open"}
	}
	if path, err := exec.LookPath(fm.Command); err == nil && path != "" {
		found = append(found, fm)
	}
	return found
}

func (s *Server) handleListIDEs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string][]IDEInfo{
		"ides": detectIDEs(),
	})
}

type openInIDERequest struct {
	IDEID string `json:"ide_id"`
	Path  string `json:"path"`
}

// isRegisteredTargetPath ensures we only pass paths belonging to a registered workspace or session worktree.
func (s *Server) isRegisteredTargetPath(r *http.Request, target string) (string, bool) {
	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", false
	}

	workspaces, err := s.store.ListWorkspaces(r.Context())
	if err != nil {
		return "", false
	}
	for _, ws := range workspaces {
		if root, err := filepath.EvalSymlinks(ws.RepoPath); err == nil {
			if resolvedTarget == root || strings.HasPrefix(resolvedTarget, root+string(filepath.Separator)) {
				return resolvedTarget, true
			}
		}
	}

	sessions, err := s.store.ListSessions(r.Context(), "")
	if err != nil {
		return "", false
	}
	for _, sess := range sessions {
		if root, err := filepath.EvalSymlinks(sess.WorktreePath); err == nil {
			if resolvedTarget == root || strings.HasPrefix(resolvedTarget, root+string(filepath.Separator)) {
				return resolvedTarget, true
			}
		}
	}
	return "", false
}

func (s *Server) handleOpenInIDE(w http.ResponseWriter, r *http.Request) {
	var req openInIDERequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	req.IDEID = strings.TrimSpace(req.IDEID)
	req.Path = strings.TrimSpace(req.Path)
	if req.IDEID == "" || req.Path == "" {
		writeError(w, http.StatusBadRequest, "ide_id and path are required")
		return
	}

	var chosen *IDEInfo
	for _, ide := range detectIDEs() {
		if ide.ID == req.IDEID {
			c := ide
			chosen = &c
			break
		}
	}
	if chosen == nil {
		writeError(w, http.StatusBadRequest, "IDE not found on this machine: "+req.IDEID)
		return
	}

	if _, err := os.Stat(req.Path); errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, "target path does not exist")
		return
	}
	safePath, ok := s.isRegisteredTargetPath(r, req.Path)
	if !ok {
		writeError(w, http.StatusForbidden, "path is not inside a registered workspace or session worktree")
		return
	}

	cmd := exec.Command(chosen.Command, safePath)
	if err := cmd.Start(); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to launch "+chosen.Name+": "+err.Error())
		return
	}
	// Reap child process in background so it doesn't become a zombie.
	go func() { _ = cmd.Wait() }()

	writeJSON(w, http.StatusOK, map[string]string{
		"status": "opened",
		"ide":    chosen.Name,
		"path":   safePath,
	})
}
