package api

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	lifecyclePingInterval = 20 * time.Second
	lifecyclePongWait     = 60 * time.Second
	lifecycleWriteWait    = 5 * time.Second
)

// lifecycleTracker monitors active GUI browser connections on /api/lifecycle.
// When auto-exit is enabled, the tracker invokes onExit after all connected
// clients disconnect and stay disconnected for the configured grace duration
// (preventing spurious exits during page reloads).
type lifecycleClient struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
	isLocal bool
}

type lifecycleTracker struct {
	mu             sync.Mutex
	active         int
	hadClient      bool
	autoExit       bool
	grace          time.Duration
	startupTimeout time.Duration
	onExit         func()
	exitTimer      *time.Timer
	startupTimer   *time.Timer
	exited         bool
	closed         bool
	conns          map[*websocket.Conn]*lifecycleClient
}

func newLifecycleTracker() *lifecycleTracker {
	return &lifecycleTracker{
		conns: make(map[*websocket.Conn]*lifecycleClient),
	}
}

func (l *lifecycleTracker) EnableAutoExit(grace, startupTimeout time.Duration, onExit func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.exited {
		return
	}
	l.autoExit = true
	l.grace = grace
	l.startupTimeout = startupTimeout
	l.onExit = onExit

	if l.startupTimer != nil {
		l.startupTimer.Stop()
		l.startupTimer = nil
	}
	if !l.hadClient && l.active == 0 && startupTimeout > 0 {
		l.startupTimer = time.AfterFunc(startupTimeout, l.fireStartupTimeout)
	}
}

func (l *lifecycleTracker) fireStartupTimeout() {
	l.mu.Lock()
	if l.closed || l.exited || !l.autoExit || l.hadClient || l.active > 0 {
		l.mu.Unlock()
		return
	}
	l.exited = true
	cb := l.onExit
	l.mu.Unlock()

	if cb != nil {
		cb()
	}
}

func (l *lifecycleTracker) fireGraceTimeout() {
	l.mu.Lock()
	if l.closed || l.exited || !l.autoExit || l.active > 0 {
		l.mu.Unlock()
		return
	}
	l.exited = true
	cb := l.onExit
	l.mu.Unlock()

	if cb != nil {
		cb()
	}
}

func (l *lifecycleTracker) addConn(conn *websocket.Conn, isLocal bool) *lifecycleClient {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	client := &lifecycleClient{conn: conn, isLocal: isLocal}
	l.conns[conn] = client
	l.active++
	l.hadClient = true
	if l.startupTimer != nil {
		l.startupTimer.Stop()
		l.startupTimer = nil
	}
	if l.exitTimer != nil {
		l.exitTimer.Stop()
		l.exitTimer = nil
	}
	return client
}

func (l *lifecycleTracker) removeConn(conn *websocket.Conn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.conns[conn]; !ok {
		return
	}
	delete(l.conns, conn)
	if l.active > 0 {
		l.active--
	}
	if l.closed || l.exited || !l.autoExit || l.active > 0 {
		return
	}
	if l.exitTimer != nil {
		l.exitTimer.Stop()
	}
	if l.grace <= 0 {
		l.exited = true
		cb := l.onExit
		go func() {
			if cb != nil {
				cb()
			}
		}()
		return
	}
	l.exitTimer = time.AfterFunc(l.grace, l.fireGraceTimeout)
}

func (l *lifecycleTracker) ActiveCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active
}

func (l *lifecycleTracker) Close() {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	l.closed = true
	if l.exitTimer != nil {
		l.exitTimer.Stop()
		l.exitTimer = nil
	}
	if l.startupTimer != nil {
		l.startupTimer.Stop()
		l.startupTimer = nil
	}
	conns := make([]*websocket.Conn, 0, len(l.conns))
	for c := range l.conns {
		conns = append(conns, c)
	}
	l.conns = make(map[*websocket.Conn]*lifecycleClient)
	l.active = 0
	l.mu.Unlock()

	for _, c := range conns {
		_ = c.Close()
	}
}

// BroadcastCloseConfirm notifies connected local GUI clients to show the
// in-app close confirmation modal. Returns true if at least one local client
// received the message.
func (l *lifecycleTracker) BroadcastCloseConfirm(count int) bool {
	payload, err := json.Marshal(struct {
		Type  string `json:"type"`
		Count int    `json:"count"`
	}{
		Type:  "close_confirm",
		Count: count,
	})
	if err != nil {
		return false
	}

	l.mu.Lock()
	targets := make([]*lifecycleClient, 0, len(l.conns))
	for _, c := range l.conns {
		if c.isLocal {
			targets = append(targets, c)
		}
	}
	l.mu.Unlock()

	sent := false
	for _, c := range targets {
		c.writeMu.Lock()
		_ = c.conn.SetWriteDeadline(time.Now().Add(lifecycleWriteWait))
		err := c.conn.WriteMessage(websocket.TextMessage, payload)
		c.writeMu.Unlock()
		if err == nil {
			sent = true
		}
	}
	return sent
}

// RequestCloseConfirm notifies connected local GUI clients to show the in-app
// close confirmation modal. Returns true if at least one local client received
// the notification.
func (s *Server) RequestCloseConfirm(count int) bool {
	if s.lifecycle == nil {
		return false
	}
	return s.lifecycle.BroadcastCloseConfirm(count)
}

// EnableAutoExit configures the server to invoke onExit after all connected
// GUI windows close and remain closed for grace. If no GUI client ever connects
// within startupTimeout (> 0), onExit is also triggered to avoid orphan servers.
func (s *Server) EnableAutoExit(grace, startupTimeout time.Duration, onExit func()) {
	s.lifecycle.EnableAutoExit(grace, startupTimeout, onExit)
}

func (s *Server) handleLifecycle(w http.ResponseWriter, r *http.Request) {
	isLocal := isDirectLocalRequest(r)
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	client := s.lifecycle.addConn(conn, isLocal)
	if client == nil {
		_ = conn.Close()
		return
	}
	defer func() {
		s.lifecycle.removeConn(conn)
		_ = conn.Close()
	}()

	conn.SetReadLimit(1024)
	_ = conn.SetReadDeadline(time.Now().Add(lifecyclePongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(lifecyclePongWait))
	})

	stopPing := make(chan struct{})
	defer close(stopPing)

	go func() {
		ticker := time.NewTicker(lifecyclePingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopPing:
				return
			case <-ticker.C:
				client.writeMu.Lock()
				_ = conn.SetWriteDeadline(time.Now().Add(lifecycleWriteWait))
				err := conn.WriteMessage(websocket.PingMessage, nil)
				client.writeMu.Unlock()
				if err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}
