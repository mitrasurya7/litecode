import { useCallback, useEffect, useRef, useState } from 'react';
import type { WsClientMessage } from '../types/api';

export type StreamState = 'idle' | 'connecting' | 'open' | 'closed' | 'error';

interface UseSessionStreamOptions {
  sessionId: string | null;
  onData: (data: string) => void;
  onClose?: () => void;
}

export function useSessionStream({ sessionId, onData, onClose }: UseSessionStreamOptions) {
  const [state, setState] = useState<StreamState>('idle');
  const wsRef = useRef<WebSocket | null>(null);
  const onDataRef = useRef(onData);
  const onCloseRef = useRef(onClose);

  onDataRef.current = onData;
  onCloseRef.current = onClose;

  useEffect(() => {
    if (!sessionId) {
      setState('idle');
      return;
    }

    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const url = `${proto}//${window.location.host}/api/sessions/${encodeURIComponent(sessionId)}/stream`;
    setState('connecting');

    const ws = new WebSocket(url);
    wsRef.current = ws;

    ws.onopen = () => {
      setState('open');
    };

    ws.onmessage = (event) => {
      if (typeof event.data === 'string') {
        onDataRef.current(event.data);
      }
    };

    ws.onerror = () => {
      setState('error');
    };

    ws.onclose = () => {
      if (wsRef.current === ws) {
        wsRef.current = null;
      }
      setState('closed');
      onCloseRef.current?.();
    };

    return () => {
      wsRef.current = null;
      ws.close();
    };
  }, [sessionId]);

  const send = useCallback((msg: WsClientMessage) => {
    if (wsRef.current?.readyState === WebSocket.OPEN) {
      wsRef.current.send(JSON.stringify(msg));
    }
  }, []);

  const sendInput = useCallback((data: string) => send({ type: 'input', data }), [send]);
  const sendResize = useCallback(
    (rows: number, cols: number) => send({ type: 'resize', rows, cols }),
    [send],
  );

  return { state, sendInput, sendResize };
}
