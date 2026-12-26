import { useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../api';
import type { VoiceLanguage } from '../types/api';

interface SpeechRecognitionAlternativeLike {
  transcript: string;
}

interface SpeechRecognitionResultLike {
  isFinal: boolean;
  length: number;
  [index: number]: SpeechRecognitionAlternativeLike;
}

interface SpeechRecognitionEventLike {
  resultIndex: number;
  results: {
    length: number;
    [index: number]: SpeechRecognitionResultLike;
  };
}

interface SpeechRecognitionErrorEventLike {
  error: string;
}

interface SpeechRecognitionLike {
  continuous: boolean;
  interimResults: boolean;
  lang: string;
  onresult: ((event: SpeechRecognitionEventLike) => void) | null;
  onerror: ((event: SpeechRecognitionErrorEventLike) => void) | null;
  onend: (() => void) | null;
  start: () => void;
  stop: () => void;
  abort?: () => void;
}

type SpeechRecognitionCtor = new () => SpeechRecognitionLike;

function getSpeechRecognitionCtor(): SpeechRecognitionCtor | null {
  if (typeof window === 'undefined') return null;
  const w = window as unknown as {
    SpeechRecognition?: SpeechRecognitionCtor;
    webkitSpeechRecognition?: SpeechRecognitionCtor;
  };
  return w.SpeechRecognition ?? w.webkitSpeechRecognition ?? null;
}

function browserLang(language: VoiceLanguage): string {
  if (language === 'id') return 'id-ID';
  if (language === 'en') return 'en-US';
  return navigator.language || 'en-US';
}

const ERROR_MESSAGES: Record<string, string> = {
  'not-allowed': 'Microphone permission denied',
  'service-not-allowed': 'Speech recognition is blocked',
  'audio-capture': 'No microphone found',
  network: 'Network error during speech recognition',
};

const FATAL_ERRORS = new Set(['not-allowed', 'service-not-allowed', 'audio-capture']);
const RESTART_DELAY_MS = 200;
const MAX_NETWORK_RETRIES = 2;

function appendSegment(base: string, segment: string): string {
  const trimmed = segment.trim();
  if (!trimmed) return base;
  if (!base) return trimmed;
  return /\s$/.test(base) ? `${base}${trimmed}` : `${base} ${trimmed}`;
}

export interface UseVoiceInputOptions {
  enabled: boolean;
  language: VoiceLanguage;
}

export function useVoiceInput(
  value: string,
  onChange: (next: string) => void,
  { enabled, language }: UseVoiceInputOptions,
) {
  const [listening, setListening] = useState(false);
  const [transcribing, setTranscribing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [whisperReady, setWhisperReady] = useState(false);

  const recognitionRef = useRef<SpeechRecognitionLike | null>(null);
  const recorderRef = useRef<MediaRecorder | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const chunksRef = useRef<Blob[]>([]);
  const restartTimerRef = useRef<number | null>(null);
  const wantListeningRef = useRef(false);
  const networkRetriesRef = useRef(0);
  const valueRef = useRef(value);
  const onChangeRef = useRef(onChange);
  const langRef = useRef(language);
  const baseTextRef = useRef('');
  const instanceFinalRef = useRef('');

  valueRef.current = value;
  onChangeRef.current = onChange;
  langRef.current = language;

  useEffect(() => {
    if (!enabled) {
      setWhisperReady(false);
      return;
    }
    let cancelled = false;
    void api
      .getVoiceStatus()
      .then((s) => {
        if (!cancelled) setWhisperReady(s.ready);
      })
      .catch(() => {
        if (!cancelled) setWhisperReady(false);
      });
    return () => {
      cancelled = true;
    };
  }, [enabled]);

  const browserSupported = getSpeechRecognitionCtor() !== null;
  const mediaSupported =
    typeof navigator !== 'undefined' && typeof navigator.mediaDevices?.getUserMedia === 'function' && typeof MediaRecorder !== 'undefined';
  const supported = enabled && ((whisperReady && mediaSupported) || browserSupported);

  const clearRestartTimer = useCallback(() => {
    if (restartTimerRef.current !== null) {
      window.clearTimeout(restartTimerRef.current);
      restartTimerRef.current = null;
    }
  }, []);

  const releaseStream = useCallback(() => {
    const stream = streamRef.current;
    streamRef.current = null;
    if (stream) {
      for (const track of stream.getTracks()) track.stop();
    }
  }, []);

  const stop = useCallback(() => {
    wantListeningRef.current = false;
    networkRetriesRef.current = 0;
    clearRestartTimer();

    const rec = recognitionRef.current;
    recognitionRef.current = null;
    if (rec) {
      rec.onresult = null;
      rec.onerror = null;
      rec.onend = null;
      try {
        rec.stop();
      } catch {
        // Already stopped.
      }
    }

    const recorder = recorderRef.current;
    if (recorder && recorder.state !== 'inactive') {
      try {
        recorder.stop();
      } catch {
        recorderRef.current = null;
        releaseStream();
      }
    } else {
      recorderRef.current = null;
      releaseStream();
    }

    setListening(false);
  }, [clearRestartTimer, releaseStream]);

  const startWhisperSession = useCallback(async () => {
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      streamRef.current = stream;
      chunksRef.current = [];
      const mimeType = MediaRecorder.isTypeSupported('audio/webm;codecs=opus')
        ? 'audio/webm;codecs=opus'
        : MediaRecorder.isTypeSupported('audio/webm')
          ? 'audio/webm'
          : '';
      const recorder = mimeType ? new MediaRecorder(stream, { mimeType }) : new MediaRecorder(stream);
      recorderRef.current = recorder;

      recorder.ondataavailable = (ev) => {
        if (ev.data.size > 0) chunksRef.current.push(ev.data);
      };
      recorder.onstop = () => {
        recorderRef.current = null;
        releaseStream();
        const blob = new Blob(chunksRef.current, { type: recorder.mimeType || 'audio/webm' });
        chunksRef.current = [];
        if (blob.size === 0) return;
        setTranscribing(true);
        setError(null);
        void api
          .transcribeVoice(blob, langRef.current)
          .then(({ text }) => {
            if (text.trim()) {
              onChangeRef.current(appendSegment(valueRef.current, text));
            }
          })
          .catch((err) => {
            setError(err instanceof Error ? err.message : 'Transcription failed');
          })
          .finally(() => {
            setTranscribing(false);
          });
      };

      recorder.start();
      setListening(true);
    } catch (err) {
      releaseStream();
      setListening(false);
      setError(err instanceof Error ? err.message : 'Microphone permission denied');
    }
  }, [releaseStream]);

  const startBrowserSession = useCallback(() => {
    const Ctor = getSpeechRecognitionCtor();
    if (!Ctor) {
      wantListeningRef.current = false;
      setListening(false);
      setError('Voice input is not supported in this browser');
      return;
    }

    const rec = new Ctor();
    rec.continuous = true;
    rec.interimResults = true;
    rec.lang = browserLang(langRef.current);
    instanceFinalRef.current = '';

    rec.onresult = (event) => {
      networkRetriesRef.current = 0;
      setError(null);
      let finalText = '';
      let interimText = '';
      for (let i = 0; i < event.results.length; i++) {
        const result = event.results[i];
        const transcript = result[0]?.transcript ?? '';
        if (result.isFinal) {
          finalText = appendSegment(finalText, transcript);
        } else {
          interimText = appendSegment(interimText, transcript);
        }
      }
      instanceFinalRef.current = finalText;
      onChangeRef.current(
        appendSegment(appendSegment(baseTextRef.current, finalText), interimText),
      );
    };

    rec.onerror = (event) => {
      if (event.error === 'aborted' || event.error === 'no-speech') return;
      if (FATAL_ERRORS.has(event.error)) {
        wantListeningRef.current = false;
        setError(ERROR_MESSAGES[event.error] ?? `Voice input error: ${event.error}`);
        return;
      }
      if (event.error === 'network') {
        networkRetriesRef.current += 1;
        if (networkRetriesRef.current > MAX_NETWORK_RETRIES) {
          wantListeningRef.current = false;
          setError(ERROR_MESSAGES.network);
        }
        return;
      }
      setError(ERROR_MESSAGES[event.error] ?? `Voice input error: ${event.error}`);
    };

    rec.onend = () => {
      if (recognitionRef.current !== rec) return;
      recognitionRef.current = null;

      if (instanceFinalRef.current) {
        baseTextRef.current = appendSegment(baseTextRef.current, instanceFinalRef.current);
        instanceFinalRef.current = '';
      }

      if (wantListeningRef.current) {
        clearRestartTimer();
        restartTimerRef.current = window.setTimeout(() => {
          restartTimerRef.current = null;
          if (wantListeningRef.current) startBrowserSession();
        }, RESTART_DELAY_MS);
        return;
      }

      setListening(false);
    };

    recognitionRef.current = rec;
    try {
      rec.start();
      setListening(true);
    } catch (err) {
      recognitionRef.current = null;
      wantListeningRef.current = false;
      setListening(false);
      setError(err instanceof Error ? err.message : 'Failed to start voice input');
    }
  }, [clearRestartTimer]);

  const toggle = useCallback(() => {
    if (transcribing) return;
    if (wantListeningRef.current || recognitionRef.current || recorderRef.current) {
      stop();
      return;
    }
    setError(null);
    if (whisperReady && mediaSupported) {
      void startWhisperSession();
      return;
    }
    wantListeningRef.current = true;
    networkRetriesRef.current = 0;
    baseTextRef.current = valueRef.current;
    startBrowserSession();
  }, [mediaSupported, startBrowserSession, startWhisperSession, stop, transcribing, whisperReady]);

  useEffect(() => {
    if (!enabled) stop();
  }, [enabled, stop]);

  useEffect(() => {
    return () => {
      wantListeningRef.current = false;
      clearRestartTimer();
      const rec = recognitionRef.current;
      recognitionRef.current = null;
      if (rec) {
        rec.onresult = null;
        rec.onerror = null;
        rec.onend = null;
        try {
          if (rec.abort) rec.abort();
          else rec.stop();
        } catch {
          // Already stopped.
        }
      }
      const recorder = recorderRef.current;
      recorderRef.current = null;
      if (recorder) {
        recorder.ondataavailable = null;
        recorder.onstop = null;
        try {
          if (recorder.state !== 'inactive') recorder.stop();
        } catch {
          // Already stopped.
        }
      }
      releaseStream();
    };
  }, [clearRestartTimer, releaseStream]);

  return { supported, listening, transcribing, error, whisperReady, toggle, stop };
}
