import { useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../api';
import type { VoiceLanguage } from '../types/api';

function synthLang(language: VoiceLanguage): string {
  if (language === 'id') return 'id-ID';
  if (language === 'en') return 'en-US';
  return '';
}

export function cleanTextForSpeech(markdown: string): string {
  return markdown
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/!\[[^\]]*\]\([^)]+\)/g, ' ')
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/https?:\/\/\S+/g, ' ')
    .replace(/^#{1,6}\s+/gm, '')
    .replace(/^[>\-*+]\s+/gm, '')
    .replace(/[*_~]+/g, '')
    .replace(/\s+/g, ' ')
    .trim();
}

export interface UseVoiceOutputOptions {
  enabled: boolean;
  language: VoiceLanguage;
  rate: number;
}

export function useVoiceOutput({ enabled, language, rate }: UseVoiceOutputOptions) {
  const [speakingId, setSpeakingId] = useState<string | null>(null);
  const [piperReady, setPiperReady] = useState(false);
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const objectUrlRef = useRef<string | null>(null);
  const abortRef = useRef<AbortController | null>(null);

  const synthAvailable = typeof window !== 'undefined' && 'speechSynthesis' in window;
  const supported = enabled && (synthAvailable || piperReady);

  useEffect(() => {
    if (!enabled) {
      setPiperReady(false);
      return;
    }
    let cancelled = false;
    void api
      .getTTSStatus(language)
      .then((s) => {
        if (!cancelled) setPiperReady(Boolean(s.ready));
      })
      .catch(() => {
        if (!cancelled) setPiperReady(false);
      });
    return () => {
      cancelled = true;
    };
  }, [enabled, language]);

  const stop = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    if (audioRef.current) {
      audioRef.current.pause();
      audioRef.current.src = '';
      audioRef.current = null;
    }
    if (objectUrlRef.current) {
      URL.revokeObjectURL(objectUrlRef.current);
      objectUrlRef.current = null;
    }
    if (synthAvailable) {
      window.speechSynthesis.cancel();
    }
    setSpeakingId(null);
  }, [synthAvailable]);

  const speakWithBrowser = useCallback(
    (id: string, text: string) => {
      if (!synthAvailable) {
        setSpeakingId((cur) => (cur === id ? null : cur));
        return;
      }
      window.speechSynthesis.cancel();
      const utterance = new SpeechSynthesisUtterance(text);
      const lang = synthLang(language);
      if (lang) utterance.lang = lang;
      utterance.rate = rate;
      utterance.onend = () => setSpeakingId((cur) => (cur === id ? null : cur));
      utterance.onerror = () => setSpeakingId((cur) => (cur === id ? null : cur));
      setSpeakingId(id);
      window.speechSynthesis.speak(utterance);
    },
    [language, rate, synthAvailable],
  );

  const speak = useCallback(
    (id: string, markdown: string) => {
      if (!supported) return;
      if (speakingId === id) {
        stop();
        return;
      }
      const text = cleanTextForSpeech(markdown);
      if (!text) return;

      stop();
      if (!piperReady) {
        speakWithBrowser(id, text);
        return;
      }

      const controller = new AbortController();
      abortRef.current = controller;
      setSpeakingId(id);
      void api
        .synthesizeSpeech(text, language, rate, controller.signal)
        .then((blob) => {
          if (controller.signal.aborted) return;
          const url = URL.createObjectURL(blob);
          objectUrlRef.current = url;
          const audio = new Audio(url);
          audioRef.current = audio;
          const cleanup = () => {
            if (objectUrlRef.current === url) {
              URL.revokeObjectURL(url);
              objectUrlRef.current = null;
            }
            if (audioRef.current === audio) audioRef.current = null;
            setSpeakingId((cur) => (cur === id ? null : cur));
          };
          audio.onended = cleanup;
          audio.onerror = cleanup;
          void audio.play().catch(() => {
            cleanup();
          });
        })
        .catch(() => {
          if (controller.signal.aborted) return;
          speakWithBrowser(id, text);
        });
    },
    [language, piperReady, rate, speakWithBrowser, speakingId, stop, supported],
  );

  useEffect(() => {
    if (!enabled) stop();
  }, [enabled, stop]);

  useEffect(() => {
    return () => {
      stop();
    };
  }, [stop]);

  return { supported, speakingId, speak, stop };
}
