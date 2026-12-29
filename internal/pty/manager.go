package pty

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	maxScrollbackBytes = 256 * 1024 // 256 KB per session keeps memory bounded.
	recentOutputTTL    = 30 * time.Second
)

type recentOutput struct {
	data      []byte
	expiresAt time.Time
}

var ErrNotFound = errors.New("pty session not found")

type ExitHandler func(exitCode int, err error)

type ProcessInfo struct {
	ID        string
	Command   string
	CreatedAt time.Time
}

type Process struct {
	id        string
	command   string
	createdAt time.Time
	cmd       *exec.Cmd
	reader    io.ReadCloser
	writer    io.WriteCloser
	resize    func(rows, cols uint16) error

	mu          sync.Mutex
	scrollback  []byte
	subscribers map[chan []byte]struct{}
	closed      bool
	done        chan struct{}
}

type Manager struct {
	mu     sync.RWMutex
	procs  map[string]*Process
	recent map[string]recentOutput
}

func NewManager() *Manager {
	return &Manager{
		procs:  make(map[string]*Process),
		recent: make(map[string]recentOutput),
	}
}

func userBinDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	candidates := []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".opencode", "bin"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".cargo", "bin"),
	}
	if nvmBins, err := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin")); err == nil && len(nvmBins) > 0 {
		sort.Sort(sort.Reverse(sort.StringSlice(nvmBins)))
		candidates = append(candidates, nvmBins...)
	}
	dirs := make([]string, 0, len(candidates))
	for _, d := range candidates {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// LookupCLI finds a CLI binary on PATH or in common user-local install directories.
func LookupCLI(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	for _, dir := range userBinDirs() {
		for _, candName := range executableCandidates(name) {
			candidate := filepath.Join(dir, candName)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() && isExecutableFile(info) {
				return candidate, nil
			}
		}
	}
	return "", exec.ErrNotFound
}

// EnrichPATH returns env with common user-local CLI directories appended to PATH if missing.
func EnrichPATH(env []string) []string {
	extra := userBinDirs()
	if len(extra) == 0 {
		return env
	}
	out := make([]string, len(env))
	copy(out, env)
	pathIdx := -1
	var curPath string
	for i, kv := range out {
		if len(kv) >= 5 && strings.EqualFold(kv[:5], "PATH=") {
			pathIdx = i
			curPath = kv[len("PATH="):]
			break
		}
	}
	existing := make(map[string]struct{})
	for _, entry := range filepath.SplitList(curPath) {
		if entry != "" {
			existing[entry] = struct{}{}
		}
	}
	var add []string
	for _, d := range extra {
		if _, ok := existing[d]; !ok {
			add = append(add, d)
		}
	}
	if len(add) == 0 {
		return out
	}
	newPath := curPath
	if newPath != "" {
		newPath += string(os.PathListSeparator)
	}
	newPath += strings.Join(add, string(os.PathListSeparator))
	if pathIdx >= 0 {
		out[pathIdx] = "PATH=" + newPath
	} else {
		out = append(out, "PATH="+newPath)
	}
	return out
}

func (m *Manager) Start(sessionID, workDir, command string, onExit ExitHandler) (*Process, error) {
	return m.StartWithEnv(sessionID, workDir, command, nil, onExit)
}

func (m *Manager) StartWithEnv(sessionID, workDir, command string, env []string, onExit ExitHandler) (*Process, error) {
	if command == "" {
		return nil, errors.New("agent command is required")
	}

	m.mu.Lock()
	if _, exists := m.procs[sessionID]; exists {
		m.mu.Unlock()
		return nil, fmt.Errorf("session %s already running", sessionID)
	}

	shell, shellArgs := shellCommand(command)
	cmd := exec.Command(shell, shellArgs...)
	cmd.Dir = workDir
	baseEnv := env
	if len(baseEnv) == 0 {
		baseEnv = os.Environ()
	}
	cmd.Env = append(EnrichPATH(baseEnv), "TERM=xterm-256color")

	reader, writer, resize, err := startProcess(cmd)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}

	proc := &Process{
		id:          sessionID,
		command:     command,
		createdAt:   time.Now(),
		cmd:         cmd,
		reader:      reader,
		writer:      writer,
		resize:      resize,
		subscribers: make(map[chan []byte]struct{}),
		done:        make(chan struct{}),
	}
	delete(m.recent, sessionID)
	m.procs[sessionID] = proc
	m.mu.Unlock()

	go m.readLoop(proc, onExit)
	return proc, nil
}

func (m *Manager) Get(sessionID string) (*Process, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.procs[sessionID]
	if !ok {
		return nil, ErrNotFound
	}
	return p, nil
}

func (m *Manager) ListByPrefix(prefix string) []ProcessInfo {
	m.mu.RLock()
	out := make([]ProcessInfo, 0)
	for id, p := range m.procs {
		if strings.HasPrefix(id, prefix) {
			out = append(out, ProcessInfo{
				ID:        id,
				Command:   p.command,
				CreatedAt: p.createdAt,
			})
		}
	}
	m.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (m *Manager) StopByPrefix(prefix string) {
	m.mu.Lock()
	var procs []*Process
	for id, p := range m.procs {
		if strings.HasPrefix(id, prefix) {
			procs = append(procs, p)
			delete(m.procs, id)
		}
	}
	for id := range m.recent {
		if strings.HasPrefix(id, prefix) {
			delete(m.recent, id)
		}
	}
	m.mu.Unlock()

	for _, p := range procs {
		_ = p.Close()
	}
}

// RecentOutput returns buffered output from a recently exited process so
// short-lived commands (such as fast-failing installers) still stream their
// output to clients that connect slightly after exit.
func (m *Manager) RecentOutput(sessionID string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.recent[sessionID]
	if !ok {
		return nil, false
	}
	if time.Now().After(entry.expiresAt) {
		delete(m.recent, sessionID)
		return nil, false
	}
	return append([]byte(nil), entry.data...), true
}

func (m *Manager) Stop(sessionID string) error {
	m.mu.Lock()
	proc, ok := m.procs[sessionID]
	if ok {
		delete(m.procs, sessionID)
	}
	delete(m.recent, sessionID)
	m.mu.Unlock()
	if !ok {
		return nil
	}
	return proc.Close()
}

func (m *Manager) CloseAll() {
	m.mu.Lock()
	procs := make([]*Process, 0, len(m.procs))
	for id, p := range m.procs {
		procs = append(procs, p)
		delete(m.procs, id)
	}
	clear(m.recent)
	m.mu.Unlock()

	for _, p := range procs {
		_ = p.Close()
	}
}

func (m *Manager) readLoop(p *Process, onExit ExitHandler) {
	defer close(p.done)

	buf := make([]byte, 4096)
	for {
		n, err := p.reader.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			p.broadcast(chunk)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
				// On Linux, reading from PTY master after slave exit often returns EIO.
				if !errors.Is(err, syscall.EIO) {
					p.broadcast([]byte("\r\n[pty read error: " + err.Error() + "]\r\n"))
				}
			}
			break
		}
	}

	waitErr := p.cmd.Wait()
	exitCode := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	p.mu.Lock()
	p.closed = true
	snap := append([]byte(nil), p.scrollback...)
	if len(snap) == 0 && waitErr != nil {
		snap = []byte(fmt.Sprintf("[process exited with code %d]\r\n", exitCode))
	}
	for ch := range p.subscribers {
		close(ch)
		delete(p.subscribers, ch)
	}
	if p.writer != nil {
		_ = p.writer.Close()
	}
	if p.reader != nil {
		_ = p.reader.Close()
	}
	p.mu.Unlock()

	now := time.Now()
	m.mu.Lock()
	if current, ok := m.procs[p.id]; ok && current == p {
		delete(m.procs, p.id)
		m.recent[p.id] = recentOutput{data: snap, expiresAt: now.Add(recentOutputTTL)}
	}
	for k, v := range m.recent {
		if now.After(v.expiresAt) {
			delete(m.recent, k)
		}
	}
	m.mu.Unlock()

	if onExit != nil {
		onExit(exitCode, waitErr)
	}
}

func (p *Process) broadcast(chunk []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.scrollback = append(p.scrollback, chunk...)
	if len(p.scrollback) > maxScrollbackBytes {
		p.scrollback = append([]byte(nil), p.scrollback[len(p.scrollback)-maxScrollbackBytes:]...)
	}

	for ch := range p.subscribers {
		select {
		case ch <- chunk:
		default:
			// Drop chunk for slow consumer rather than blocking the PTY reader.
		}
	}
}

func (p *Process) Subscribe() ([]byte, <-chan []byte, func()) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snapshot := append([]byte(nil), p.scrollback...)
	ch := make(chan []byte, 64)
	if p.closed {
		close(ch)
		return snapshot, ch, func() {}
	}
	p.subscribers[ch] = struct{}{}

	unsubscribe := func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if _, ok := p.subscribers[ch]; ok {
			delete(p.subscribers, ch)
			close(ch)
		}
	}
	return snapshot, ch, unsubscribe
}

func (p *Process) Write(data []byte) (int, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0, os.ErrClosed
	}
	writer := p.writer
	p.mu.Unlock()
	return writer.Write(data)
}

func (p *Process) Resize(rows, cols uint16) error {
	if rows == 0 || cols == 0 {
		return nil
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return os.ErrClosed
	}
	resize := p.resize
	p.mu.Unlock()
	if resize == nil {
		return nil
	}
	return resize(rows, cols)
}

func (p *Process) Close() error {
	p.mu.Lock()
	alreadyClosed := p.closed
	pid := 0
	if p.cmd != nil && p.cmd.Process != nil {
		pid = p.cmd.Process.Pid
	}
	writer := p.writer
	reader := p.reader
	p.mu.Unlock()

	if alreadyClosed {
		return nil
	}

	if pid > 0 {
		// Signal the session process group so interactive shells exit promptly.
		terminateProcessGroup(pid, true)
	}
	if writer != nil {
		_ = writer.Close()
	}
	if reader != nil {
		_ = reader.Close()
	}

	select {
	case <-p.done:
	case <-time.After(1500 * time.Millisecond):
		if pid > 0 {
			killProcessGroup(pid)
		}
		select {
		case <-p.done:
		case <-time.After(500 * time.Millisecond):
		}
	}
	return nil
}
