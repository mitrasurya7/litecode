import { useEffect, useRef } from 'react';

const INITIAL_RETRY_MS = 500;
const MAX_RETRY_MS = 3000;

/**
 * Maintains a lightweight WebSocket connection to /api/lifecycle so the Go
 * backend can detect when all GUI browser windows have been closed and exit
 * cleanly without leaving orphan processes behind. Also forwards desktop
 * close-confirmation prompts so the UI can show a themed modal.
 */
export function useAppLifecycle(onCloseConfirm?: (count: number) => void) {
  const onCloseConfirmRef = useRef(onCloseConfirm);
  onCloseConfirmRef.current = onCloseConfirm;

  useEffect(() => {
    let disposed = false;
    let unloading = false;
    let ws: WebSocket | null = null;
    let retryTimer: number | null = null;
    let retryDelay = INITIAL_RETRY_MS;

    const clearRetry = () => {
      if (retryTimer !== null) {
        window.clearTimeout(retryTimer);
        retryTimer = null;
      }
    };

    const connect = () => {
      if (disposed || unloading) return;
      clearRetry();

      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const url = `${proto}//${window.location.host}/api/lifecycle`;

      try {
        const socket = new WebSocket(url);
        ws = socket;

        socket.onopen = () => {
          retryDelay = INITIAL_RETRY_MS;
        };

        socket.onmessage = (event) => {
          if (typeof event.data !== 'string') return;
          try {
            const msg = JSON.parse(event.data) as { type?: string; count?: number };
            if (msg.type === 'close_confirm') {
              const count = typeof msg.count === 'number' && msg.count > 0 ? msg.count : 1;
              onCloseConfirmRef.current?.(count);
            }
          } catch {
            // ignore malformed lifecycle messages
          }
        };

        socket.onerror = () => {
          if (socket.readyState === WebSocket.OPEN || socket.readyState === WebSocket.CONNECTING) {
            socket.close();
          }
        };

        socket.onclose = () => {
          if (ws === socket) {
            ws = null;
          }
          if (disposed || unloading) return;
          const delay = retryDelay;
          retryDelay = Math.min(retryDelay * 2, MAX_RETRY_MS);
          retryTimer = window.setTimeout(connect, delay);
        };
      } catch {
        if (!disposed && !unloading) {
          retryTimer = window.setTimeout(connect, retryDelay);
        }
      }
    };

    const onPageHide = () => {
      unloading = true;
      clearRetry();
      if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
        try {
          ws.close(1000, 'pagehide');
        } catch {
          // ignore close errors during unload
        }
      }
      ws = null;
    };

    const onPageShow = (event: PageTransitionEvent) => {
      if (event.persisted) {
        unloading = false;
        if (!ws) {
          connect();
        }
      }
    };

    window.addEventListener('pagehide', onPageHide);
    window.addEventListener('pageshow', onPageShow);
    connect();

    return () => {
      disposed = true;
      clearRetry();
      window.removeEventListener('pagehide', onPageHide);
      window.removeEventListener('pageshow', onPageShow);
      if (ws) {
        try {
          ws.close(1000, 'unmount');
        } catch {
          // ignore close errors on unmount
        }
        ws = null;
      }
    };
  }, []);
}
