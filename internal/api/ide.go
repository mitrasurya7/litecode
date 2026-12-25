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
	Kind    string `json:"kind,omitempty"`
	argsFn  func(dir string) []string
}

var knownIDEs = []IDEInfo{
	{ID: "cursor", Name: "Cursor", Command: "cursor", Kind: "ide"},
	{ID: "windsurf", Name: "Windsurf", Command: "windsurf", Kind: "ide"},
	{ID: "code", Name: "VS Code", Command: "code", Kind: "ide"},
	{ID: "code-insiders", Name: "VS Code Insiders", Command: "code-insiders", Kind: "ide"},
	{ID: "codium", Name: "VSCodium", Command: "codium", Kind: "ide"},
	{ID: "zed", Name: "Zed", Command: "zed", Kind: "ide"},
	{ID: "antigravity", Name: "Antigravity IDE", Command: "antigravity", Kind: "ide"},
	{ID: "goland", Name: "GoLand", Command: "goland", Kind: "ide"},
	{ID: "webstorm", Name: "WebStorm", Command: "webstorm", Kind: "ide"},
	{ID: "idea", Name: "IntelliJ IDEA", Command: "idea", Kind: "ide"},
	{ID: "pycharm", Name: "PyCharm", Command: "pycharm", Kind: "ide"},
	{ID: "subl", Name: "Sublime Text", Command: "subl", Kind: "ide"},
}

func knownTerminals() []IDEInfo {
	switch runtime.GOOS {
	case "darwin":
		return []IDEInfo{
			{ID: "macos-terminal", Name: "Terminal", Command: "open", Kind: "terminal", argsFn: func(dir string) []string { return []string{"-a", "Terminal", dir} }},
			{ID: "iterm", Name: "iTerm", Command: "open", Kind: "terminal", argsFn: func(dir string) []string { return []string{"-a", "iTerm", dir} }},
			{ID: "ghostty", Name: "Ghostty", Command: "ghostty", Kind: "terminal", argsFn: func(dir string) []string { return []string{"--working-directory=" + dir} }},
			{ID: "kitty", Name: "Kitty", Command: "kitty", Kind: "terminal", argsFn: func(dir string) []string { return []string{"--directory", dir} }},
			{ID: "alacritty", Name: "Alacritty", Command: "alacritty", Kind: "terminal", argsFn: func(dir string) []string { return []string{"--working-directory", dir} }},
			{ID: "wezterm", Name: "WezTerm", Command: "wezterm", Kind: "terminal", argsFn: func(dir string) []string { return []string{"start", "--cwd", dir} }},
		}
	case "windows":
		return []IDEInfo{
			{ID: "wt", Name: "Windows Terminal", Command: "wt", Kind: "terminal", argsFn: func(dir string) []string { return []string{"-d", dir} }},
			{ID: "powershell", Name: "PowerShell", Command: "powershell", Kind: "terminal", argsFn: func(dir string) []string { return []string{"-NoExit", "-Command", "Set-Location -LiteralPath '" + strings.ReplaceAll(dir, "'", "''") + "'"} }},
			{ID: "cmd", Name: "Command Prompt", Command: "cmd", Kind: "terminal", argsFn: func(dir string) []string { return []string{"/K", "cd /d " + dir} }},
		}
	default:
		return []IDEInfo{
			{ID: "gnome-terminal", Name: "GNOME Terminal", Command: "gnome-terminal", Kind: "terminal", argsFn: func(dir string) []string { return []string{"--working-directory=" + dir} }},
			{ID: "konsole", Name: "Konsole", Command: "konsole", Kind: "terminal", argsFn: func(dir string) []string { return []string{"--workdir", dir} }},
			{ID: "ghostty", Name: "Ghostty", Command: "ghostty", Kind: "terminal", argsFn: func(dir string) []string { return []string{"--working-directory=" + dir} }},
			{ID: "kitty", Name: "Kitty", Command: "kitty", Kind: "terminal", argsFn: func(dir string) []string { return []string{"--directory", dir} }},
			{ID: "alacritty", Name: "Alacritty", Command: "alacritty", Kind: "terminal", argsFn: func(dir string) []string { return []string{"--working-directory", dir} }},
			{ID: "wezterm", Name: "WezTerm", Command: "wezterm", Kind: "terminal", argsFn: func(dir string) []string { return []string{"start", "--cwd", dir} }},
			{ID: "xfce4-terminal", Name: "XFCE Terminal", Command: "xfce4-terminal", Kind: "terminal", argsFn: func(dir string) []string { return []string{"--working-directory=" + dir} }},
			{ID: "tilix", Name: "Tilix", Command: "tilix", Kind: "terminal", argsFn: func(dir string) []string { return []string{"--working-directory=" + dir} }},
			{ID: "foot", Name: "Foot", Command: "foot", Kind: "terminal", argsFn: func(dir string) []string { return []string{"--working-directory=" + dir} }},
			{ID: "x-terminal-emulator", Name: "System Terminal", Command: "x-terminal-emulator", Kind: "terminal", argsFn: func(string) []string { return nil }},
			{ID: "xterm", Name: "XTerm", Command: "xterm", Kind: "terminal", argsFn: func(string) []string { return nil }},
		}
	}
}

func detectIDEs() []IDEInfo {
	found := make([]IDEInfo, 0, 6)
	for _, ide := range knownIDEs {
		if path, err := exec.LookPath(ide.Command); err == nil && path != "" {
			found = append(found, ide)
		}
	}
	for _, term := range knownTerminals() {
		if path, err := exec.LookPath(term.Command); err == nil && path != "" {
			if runtime.GOOS == "darwin" && term.ID == "iterm" {
				if _, err := os.Stat("/Applications/iTerm.app"); err != nil {
					continue
				}
			}
			found = append(found, term)
		}
	}
	var fm IDEInfo
	switch runtime.GOOS {
	case "darwin":
		fm = IDEInfo{ID: "finder", Name: "Finder", Command: "open", Kind: "ide"}
	case "windows":
		fm = IDEInfo{ID: "explorer", Name: "File Explorer", Command: "explorer", Kind: "ide"}
	default:
		fm = IDEInfo{ID: "file-manager", Name: "File Manager", Command: "xdg-open", Kind: "ide"}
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

	args := []string{safePath}
	if chosen.argsFn != nil {
		args = chosen.argsFn(safePath)
	}
	cmd := exec.Command(chosen.Command, args...)
	cmd.Dir = safePath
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
