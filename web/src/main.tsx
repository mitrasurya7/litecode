import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App';
import './index.css';

if (import.meta.env.PROD) {
  window.addEventListener(
    'keydown',
    (e) => {
      const key = e.key.toLowerCase();
      const isBlockedFnKey = e.key === 'F10' || e.key === 'F12';
      const isDevToolsCombo =
        (e.ctrlKey || e.metaKey) &&
        ((e.shiftKey && (key === 'i' || key === 'j' || key === 'c')) ||
          (e.altKey && (key === 'i' || key === 'j' || key === 'c')) ||
          key === 'u');

      if (isBlockedFnKey || isDevToolsCombo) {
        e.preventDefault();
        e.stopPropagation();
      }
    },
    true,
  );

  window.addEventListener(
    'contextmenu',
    (e) => {
      const target = e.target as HTMLElement | null;
      if (
        target?.closest('input, textarea, [contenteditable="true"], .xterm') ||
        window.getSelection()?.toString()
      ) {
        return;
      }
      e.preventDefault();
    },
    true,
  );
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
