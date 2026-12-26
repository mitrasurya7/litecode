import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { ClipboardPaste, Copy, Scissors, TextSelect } from 'lucide-react';
import { api } from '../api';
import { cn } from '../lib/utils';

const NON_TEXT_INPUT_TYPES = new Set([
  'button',
  'checkbox',
  'color',
  'file',
  'hidden',
  'image',
  'radio',
  'range',
  'reset',
  'submit',
]);

const IS_MAC = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/i.test(navigator.platform);
const MOD = IS_MAC ? '⌘' : 'Ctrl+';

interface MenuState {
  x: number;
  y: number;
  target: HTMLElement | null;
  textInput: HTMLInputElement | HTMLTextAreaElement | null;
  selStart: number | null;
  selEnd: number | null;
  selectedText: string;
  canCut: boolean;
  canCopy: boolean;
  canPaste: boolean;
}

function asTextInput(el: HTMLElement | null): HTMLInputElement | HTMLTextAreaElement | null {
  if (!el) return null;
  if (el instanceof HTMLTextAreaElement) return el;
  if (el instanceof HTMLInputElement && !NON_TEXT_INPUT_TYPES.has(el.type)) return el;
  return null;
}

function getInputSelection(el: HTMLInputElement | HTMLTextAreaElement): {
  start: number;
  end: number;
  text: string;
} | null {
  try {
    const start = el.selectionStart;
    const end = el.selectionEnd;
    if (start === null || end === null) return null;
    return { start, end, text: el.value.slice(start, end) };
  } catch {
    return null;
  }
}

function copyTextFallback(text: string) {
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.left = '-9999px';
  document.body.appendChild(ta);
  ta.select();
  try {
    document.execCommand('copy');
  } finally {
    document.body.removeChild(ta);
  }
}

function writeClipboardText(text: string) {
  if (!text) return;
  if (navigator.clipboard?.writeText) {
    void navigator.clipboard.writeText(text).catch(() => copyTextFallback(text));
    return;
  }
  copyTextFallback(text);
}

async function readClipboardText(): Promise<string | null> {
  if (navigator.clipboard?.readText) {
    try {
      return await navigator.clipboard.readText();
    } catch {
      // Fall through to local OS clipboard endpoint (e.g. Linux WebKitGTK).
    }
  }
  try {
    return await api.readClipboardText();
  } catch {
    return null;
  }
}

function replaceInputRange(
  el: HTMLInputElement | HTMLTextAreaElement,
  start: number | null,
  end: number | null,
  replacement: string,
) {
  el.focus();
  const s = start ?? el.selectionStart ?? el.value.length;
  const e = end ?? el.selectionEnd ?? s;
  try {
    el.setSelectionRange(s, e);
  } catch {
    // Some input types do not support setSelectionRange.
  }

  const prev = el.value;
  const expected = prev.slice(0, s) + replacement + prev.slice(e);
  if (expected === prev) return;

  // Prefer execCommand to preserve undo stack and trigger React onChange natively.
  const ok =
    replacement === ''
      ? document.execCommand('delete')
      : document.execCommand('insertText', false, replacement);
  if (ok && el.value === expected) return;

  const proto =
    el instanceof HTMLTextAreaElement
      ? HTMLTextAreaElement.prototype
      : HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
  if (setter) {
    setter.call(el, expected);
  } else {
    el.value = expected;
  }
  try {
    const caret = s + replacement.length;
    el.setSelectionRange(caret, caret);
  } catch {
    // ignore
  }
  el.dispatchEvent(new Event('input', { bubbles: true }));
}

function findEditableRoot(el: HTMLElement): HTMLElement {
  let root = el;
  while (root.parentElement?.isContentEditable) {
    root = root.parentElement;
  }
  return root;
}

export function ContextMenu() {
  const [menu, setMenu] = useState<MenuState | null>(null);
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const onContextMenu = (e: MouseEvent) => {
      if (e.defaultPrevented) {
        setMenu(null);
        return;
      }
      e.preventDefault();
      const target = e.target instanceof HTMLElement ? e.target : null;
      const textInput = asTextInput(target);
      const editable = textInput
        ? !textInput.disabled && !textInput.readOnly
        : Boolean(target?.isContentEditable);

      let selStart: number | null = null;
      let selEnd: number | null = null;
      let selectedText = '';

      if (textInput) {
        const sel = getInputSelection(textInput);
        if (sel) {
          selStart = sel.start;
          selEnd = sel.end;
          selectedText = sel.text;
        } else {
          selectedText = window.getSelection()?.toString() ?? '';
        }
      } else {
        selectedText = window.getSelection()?.toString() ?? '';
      }

      const hasSelection = selectedText.length > 0;
      setPos({ left: e.clientX, top: e.clientY });
      setMenu({
        x: e.clientX,
        y: e.clientY,
        target,
        textInput,
        selStart,
        selEnd,
        selectedText,
        canCut: editable && hasSelection,
        canCopy: hasSelection,
        canPaste: editable,
      });
    };

    const close = () => setMenu(null);
    const onPointerDown = (e: MouseEvent) => {
      if (menuRef.current && e.target instanceof Node && menuRef.current.contains(e.target)) {
        return;
      }
      setMenu(null);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setMenu(null);
    };

    document.addEventListener('contextmenu', onContextMenu);
    document.addEventListener('mousedown', onPointerDown, true);
    document.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('blur', close);
    window.addEventListener('resize', close);
    window.addEventListener('scroll', close, true);
    return () => {
      document.removeEventListener('contextmenu', onContextMenu);
      document.removeEventListener('mousedown', onPointerDown, true);
      document.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('blur', close);
      window.removeEventListener('resize', close);
      window.removeEventListener('scroll', close, true);
    };
  }, []);

  useLayoutEffect(() => {
    if (!menu || !menuRef.current) return;
    const rect = menuRef.current.getBoundingClientRect();
    const margin = 8;
    const left = Math.max(margin, Math.min(menu.x, window.innerWidth - rect.width - margin));
    const top = Math.max(margin, Math.min(menu.y, window.innerHeight - rect.height - margin));
    setPos({ left, top });
  }, [menu]);

  if (!menu || !pos) return null;

  const handleCut = () => {
    const current = menu;
    setMenu(null);
    if (!current.canCut) return;
    writeClipboardText(current.selectedText);
    if (current.textInput) {
      replaceInputRange(current.textInput, current.selStart, current.selEnd, '');
    } else if (current.target?.isContentEditable) {
      current.target.focus();
      document.execCommand('delete');
    }
  };

  const handleCopy = () => {
    const current = menu;
    setMenu(null);
    if (!current.canCopy) return;
    writeClipboardText(current.selectedText);
  };

  const handlePaste = () => {
    const current = menu;
    setMenu(null);
    if (!current.canPaste) return;
    void readClipboardText().then((text) => {
      if (text === null) return;
      if (current.textInput) {
        replaceInputRange(current.textInput, current.selStart, current.selEnd, text);
      } else if (current.target?.isContentEditable) {
        current.target.focus();
        document.execCommand('insertText', false, text);
      }
    });
  };

  const handleSelectAll = () => {
    const current = menu;
    setMenu(null);
    if (current.textInput) {
      current.textInput.focus();
      current.textInput.select();
      return;
    }
    if (current.target?.isContentEditable) {
      const root = findEditableRoot(current.target);
      root.focus();
      const sel = window.getSelection();
      if (sel) {
        const range = document.createRange();
        range.selectNodeContents(root);
        sel.removeAllRanges();
        sel.addRange(range);
      }
      return;
    }
    if (!document.execCommand('selectAll')) {
      const sel = window.getSelection();
      if (sel) {
        const range = document.createRange();
        range.selectNodeContents(document.body);
        sel.removeAllRanges();
        sel.addRange(range);
      }
    }
  };

  const itemClass = (disabled: boolean) =>
    cn(
      'flex h-7 w-full items-center gap-2.5 rounded-md px-2 text-left text-xs transition-colors',
      disabled
        ? 'cursor-default opacity-40'
        : 'cursor-pointer hover:bg-accent hover:text-accent-foreground',
    );

  return (
    <div
      ref={menuRef}
      role="menu"
      aria-label="Edit actions"
      style={{ left: pos.left, top: pos.top }}
      onMouseDown={(e) => e.preventDefault()}
      onContextMenu={(e) => {
        e.preventDefault();
        e.stopPropagation();
      }}
      className="fixed z-[100] min-w-[184px] select-none rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-xl"
    >
      <button
        type="button"
        role="menuitem"
        disabled={!menu.canCut}
        onClick={handleCut}
        className={itemClass(!menu.canCut)}
      >
        <Scissors className="size-3.5 shrink-0 text-muted-foreground" />
        <span className="flex-1">Cut</span>
        <span className="text-[11px] text-muted-foreground">{MOD}X</span>
      </button>
      <button
        type="button"
        role="menuitem"
        disabled={!menu.canCopy}
        onClick={handleCopy}
        className={itemClass(!menu.canCopy)}
      >
        <Copy className="size-3.5 shrink-0 text-muted-foreground" />
        <span className="flex-1">Copy</span>
        <span className="text-[11px] text-muted-foreground">{MOD}C</span>
      </button>
      <button
        type="button"
        role="menuitem"
        disabled={!menu.canPaste}
        onClick={handlePaste}
        className={itemClass(!menu.canPaste)}
      >
        <ClipboardPaste className="size-3.5 shrink-0 text-muted-foreground" />
        <span className="flex-1">Paste</span>
        <span className="text-[11px] text-muted-foreground">{MOD}V</span>
      </button>
      <div role="separator" className="my-1 border-t border-border" />
      <button
        type="button"
        role="menuitem"
        onClick={handleSelectAll}
        className={itemClass(false)}
      >
        <TextSelect className="size-3.5 shrink-0 text-muted-foreground" />
        <span className="flex-1">Select All</span>
        <span className="text-[11px] text-muted-foreground">{MOD}A</span>
      </button>
    </div>
  );
}
