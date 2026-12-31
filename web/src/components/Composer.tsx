import { useEffect, useMemo, useRef, useState, type ClipboardEvent, type KeyboardEvent, type ReactNode } from 'react';
import {
  ArrowUp,
  AtSign,
  Bot,
  Clock,
  ListChecks,
  Loader2,
  Mic,
  Paperclip,
  Sparkles,
  Square,
  Terminal,
  X,
  Zap,
} from 'lucide-react';
import { api } from '../api';
import { useVoiceInput } from '../hooks/useVoiceInput';
import { FileIcon, FolderIcon } from './FileIcon';
import { buildModelMentionMap, splitMentions } from './MentionText';
import { ProviderMark, providerIconSrc, type PickerModel } from './ModelPickerPopover';
import { cn } from '../lib/utils';
import type { FileEntry, Session, Skill, UploadedAttachment, VoiceLanguage } from '../types/api';
import { Button } from './ui/button';
import { Separator } from './ui/input';

export function modelMentionToken(model: PickerModel): string {
  return model.id.trim().replace(/\s+/g, '-');
}

function slugifyMention(text: string): string {
  return text
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
}

export function subagentLabel(sub: Session): string {
  return sub.role?.trim() || sub.title?.trim() || sub.id;
}

export function parseDelegatedSubagent(
  rawPrompt: string,
  subagents: Session[],
): { subagent: Session; rest: string } | null {
  if (subagents.length === 0) return null;
  const m = /^\s*@([^\s]+)(?:\s+([\s\S]*))?$/.exec(rawPrompt);
  if (!m) return null;
  const token = m[1].toLowerCase();
  const target = subagents.find(
    (s) =>
      s.id.toLowerCase() === token ||
      (s.role ? slugifyMention(s.role) === token : false) ||
      (s.title ? slugifyMention(s.title) === token : false),
  );
  if (!target) return null;
  return { subagent: target, rest: (m[2] ?? '').trim() };
}

export function parseDelegatedModel(
  rawPrompt: string,
  models: PickerModel[],
): { model: PickerModel; rest: string } | null {
  const m = /^\s*@([^\s]+)(?:\s+([\s\S]*))?$/.exec(rawPrompt);
  if (!m) return null;
  const token = m[1].toLowerCase();
  const target = models.find(
    (model) =>
      model.installed !== false &&
      (modelMentionToken(model).toLowerCase() === token ||
        (model.rawModelId?.toLowerCase() === token && model.provider === 'acp')),
  );
  if (!target) return null;
  return { model: target, rest: (m[2] ?? '').trim() };
}

const IMAGE_TOKEN_RE = /\bimage(\d+)\b/g;
const GENERIC_IMAGE_NAME_RE = /^(?:pasted(?:-\d+)*|image)\.[a-z0-9]+$/i;

export function imagePlaceholderToken(index: number): string {
  return `image${index}`;
}

export function parseAttachmentIndex(name: string): number | null {
  const m = /^image(\d+)\b/.exec(name);
  return m ? Number(m[1]) : null;
}

export function formatAttachmentName(index: number, origName: string): string {
  const clean = origName.replace(/["\]\r\n]/g, '').trim();
  if (!clean || GENERIC_IMAGE_NAME_RE.test(clean) || /^image\d+\b/.test(clean)) {
    return `image${index}`;
  }
  return `image${index} (${clean})`;
}

export function nextImageIndex(
  text: string,
  attachments: UploadedAttachment[],
  pendingIndices: Iterable<number> = [],
): number {
  let max = 0;
  for (const m of text.matchAll(IMAGE_TOKEN_RE)) {
    const n = Number(m[1]);
    if (Number.isSafeInteger(n) && n > max) max = n;
  }
  for (const a of attachments) {
    const n = parseAttachmentIndex(a.name);
    if (n !== null && n > max) max = n;
  }
  for (const n of pendingIndices) {
    if (n > max) max = n;
  }
  return max + 1;
}

export function insertInlineText(
  text: string,
  start: number,
  end: number,
  inserted: string,
): { value: string; cursor: number } {
  const s = Math.max(0, Math.min(start, text.length));
  const e = Math.max(s, Math.min(end, text.length));
  const before = text.slice(0, s);
  const after = text.slice(e);
  const lead = before.length > 0 && !/\s$/.test(before) ? ' ' : '';
  const trail = after.length === 0 || !/^\s/.test(after) ? ' ' : '';
  const chunk = `${lead}${inserted}${trail}`;
  return {
    value: `${before}${chunk}${after}`,
    cursor: s + chunk.length,
  };
}

export function removeImageToken(text: string, index: number): string {
  const token = imagePlaceholderToken(index);
  return text
    .replace(new RegExp(`[ \\t]+\\b${token}\\b[ \\t]+`, 'g'), ' ')
    .replace(new RegExp(`\\b${token}\\b[ \\t]+`, 'g'), '')
    .replace(new RegExp(`[ \\t]+\\b${token}\\b`, 'g'), '')
    .replace(new RegExp(`\\b${token}\\b`, 'g'), '');
}

const SVG_NS = 'http://www.w3.org/2000/svg';
const BLOCK_TAGS = new Set(['DIV', 'P', 'LI', 'BLOCKQUOTE']);

function createImageChip(token: string): HTMLSpanElement {
  const chip = document.createElement('span');
  chip.contentEditable = 'false';
  chip.dataset.imageToken = token;
  chip.className =
    'mx-0.5 inline-flex select-none items-center gap-1 rounded bg-muted/60 px-1.5 py-px align-baseline text-[13px] font-medium leading-snug text-foreground';

  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('width', '13');
  svg.setAttribute('height', '13');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '2');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('class', 'shrink-0 opacity-80');

  const rect = document.createElementNS(SVG_NS, 'rect');
  rect.setAttribute('width', '18');
  rect.setAttribute('height', '18');
  rect.setAttribute('x', '3');
  rect.setAttribute('y', '3');
  rect.setAttribute('rx', '2');
  rect.setAttribute('ry', '2');
  const circle = document.createElementNS(SVG_NS, 'circle');
  circle.setAttribute('cx', '9');
  circle.setAttribute('cy', '9');
  circle.setAttribute('r', '2');
  const path = document.createElementNS(SVG_NS, 'path');
  path.setAttribute('d', 'm21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21');
  svg.append(rect, circle, path);

  const label = document.createElement('span');
  label.textContent = token;

  chip.append(svg, label);
  return chip;
}

function getChipToken(el: HTMLElement): string | undefined {
  return el.dataset.imageToken || el.dataset.mentionToken;
}

function createMentionChip(raw: string, isDir: boolean): HTMLSpanElement {
  const chip = document.createElement('span');
  chip.contentEditable = 'false';
  chip.dataset.mentionToken = raw;
  chip.title = isDir ? `Folder: ${raw.slice(1)}` : `File: ${raw.slice(1)}`;
  chip.className =
    'mx-0.5 inline-flex select-none items-center gap-1 rounded bg-muted/60 px-1.5 py-px align-baseline text-[13px] font-medium leading-snug text-foreground';

  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('width', '13');
  svg.setAttribute('height', '13');
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '2');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('class', isDir ? 'shrink-0 text-amber-400' : 'shrink-0 text-sky-400');

  if (isDir) {
    const p = document.createElementNS(SVG_NS, 'path');
    p.setAttribute(
      'd',
      'M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z',
    );
    svg.append(p);
  } else {
    const p1 = document.createElementNS(SVG_NS, 'path');
    p1.setAttribute('d', 'M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z');
    const p2 = document.createElementNS(SVG_NS, 'path');
    p2.setAttribute('d', 'M14 2v4a2 2 0 0 0 2 2h4');
    const l1 = document.createElementNS(SVG_NS, 'path');
    l1.setAttribute('d', 'M10 9H8');
    const l2 = document.createElementNS(SVG_NS, 'path');
    l2.setAttribute('d', 'M16 13H8');
    const l3 = document.createElementNS(SVG_NS, 'path');
    l3.setAttribute('d', 'M16 17H8');
    svg.append(p1, p2, l1, l2, l3);
  }

  const label = document.createElement('span');
  label.textContent = raw;

  chip.append(svg, label);
  return chip;
}

function createModelMentionChip(raw: string, model: PickerModel): HTMLSpanElement {
  const chip = document.createElement('span');
  chip.contentEditable = 'false';
  chip.dataset.mentionToken = raw;
  chip.title = model.group ? `${model.group}: ${model.name}` : model.name;
  chip.className =
    'mx-0.5 inline-flex select-none items-center gap-1 rounded bg-muted/60 px-1.5 py-px align-baseline text-[13px] font-medium leading-snug text-foreground';

  const iconSrc = model.provider === 'terminal' ? undefined : providerIconSrc(model.mark);
  if (model.provider === 'terminal') {
    const svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('width', '13');
    svg.setAttribute('height', '13');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2');
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('class', 'shrink-0 text-muted-foreground');
    const p = document.createElementNS(SVG_NS, 'path');
    p.setAttribute('d', 'm7 11 2-2-2-2');
    const l = document.createElementNS(SVG_NS, 'path');
    l.setAttribute('d', 'M11 13h4');
    const r = document.createElementNS(SVG_NS, 'rect');
    r.setAttribute('width', '18');
    r.setAttribute('height', '18');
    r.setAttribute('x', '3');
    r.setAttribute('y', '3');
    r.setAttribute('rx', '2');
    r.setAttribute('ry', '2');
    svg.append(p, l, r);
    chip.append(svg);
  } else if (iconSrc) {
    const img = document.createElement('img');
    img.src = iconSrc;
    img.alt = '';
    img.setAttribute('aria-hidden', 'true');
    img.draggable = false;
    img.className = cn(
      'size-3.5 shrink-0 select-none object-contain',
      model.mark === 'Cx' && 'dark:invert',
      model.mark === 'Om' && 'rounded-[3px]',
    );
    chip.append(img);
  } else if (model.mark === 'Oc') {
    const svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 240 300');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('class', 'size-3.5 shrink-0');
    const p1 = document.createElementNS(SVG_NS, 'path');
    p1.setAttribute('d', 'M180 240H60V120H180V240Z');
    p1.setAttribute('fill', '#4B4B4B');
    const p2 = document.createElementNS(SVG_NS, 'path');
    p2.setAttribute('d', 'M180 60H60V240H180V60ZM240 300H0V0H240V300Z');
    p2.setAttribute('fill', '#EEEEEE');
    svg.append(p1, p2);
    chip.append(svg);
  } else {
    const badge = document.createElement('span');
    badge.className =
      'inline-flex size-3.5 shrink-0 items-center justify-center rounded-[3px] bg-foreground/90 text-[8px] font-bold leading-none text-background';
    badge.textContent = (model.mark || 'AI').slice(0, 2);
    chip.append(badge);
  }

  const label = document.createElement('span');
  label.textContent = raw;

  chip.append(label);
  return chip;
}

function appendTextWithBreaks(
  frag: DocumentFragment,
  chunk: string,
  modelMap?: ReadonlyMap<string, PickerModel>,
) {
  if (!chunk) return;
  for (const part of splitMentions(chunk, modelMap)) {
    if (typeof part !== 'string') {
      if ('model' in part) {
        frag.append(createModelMentionChip(part.raw, part.model));
      } else {
        frag.append(createMentionChip(part.raw, part.isDir));
      }
      continue;
    }
    const lines = part.split('\n');
    for (let i = 0; i < lines.length; i++) {
      if (i > 0) {
        const br = document.createElement('br');
        br.dataset.newline = 'true';
        frag.append(br);
      }
      if (lines[i]) frag.append(document.createTextNode(lines[i]));
    }
  }
}

function buildEditorDom(
  el: HTMLElement,
  text: string,
  activeIndices: ReadonlySet<number>,
  modelMap?: ReadonlyMap<string, PickerModel>,
) {
  const frag = document.createDocumentFragment();
  if (text) {
    let lastIdx = 0;
    for (const m of text.matchAll(IMAGE_TOKEN_RE)) {
      const idx = Number(m[1]);
      if (!activeIndices.has(idx) || m.index === undefined) continue;
      if (m.index > lastIdx) appendTextWithBreaks(frag, text.slice(lastIdx, m.index), modelMap);
      frag.append(createImageChip(m[0]));
      lastIdx = m.index + m[0].length;
    }
    if (lastIdx < text.length) appendTextWithBreaks(frag, text.slice(lastIdx), modelMap);
    if (text.endsWith('\n')) {
      const sentinel = document.createElement('br');
      sentinel.dataset.sentinel = 'true';
      frag.append(sentinel);
    }
  }
  el.replaceChildren(frag);
}

function normalizeEditorText(s: string): string {
  return s.replace(/\u200B/g, '').replace(/\u00A0/g, ' ');
}

function isBogusTrailingBr(node: Node, root: HTMLElement): boolean {
  if (node.nodeType !== Node.ELEMENT_NODE) return false;
  const el = node as HTMLElement;
  if (el.tagName !== 'BR' || el.dataset.newline === 'true' || el.dataset.sentinel === 'true') {
    return false;
  }
  return node.parentNode === root && node === root.lastChild;
}

function serializeNode(node: Node, root: HTMLElement): string {
  if (node.nodeType === Node.TEXT_NODE) {
    return normalizeEditorText((node as Text).data);
  }
  if (node.nodeType !== Node.ELEMENT_NODE) return '';
  const el = node as HTMLElement;
  const chipToken = getChipToken(el);
  if (chipToken) return chipToken;
  if (el.tagName === 'BR') {
    if (el.dataset.sentinel === 'true' || isBogusTrailingBr(el, root)) return '';
    return '\n';
  }
  let out = '';
  for (let i = 0; i < el.childNodes.length; i++) {
    const child = el.childNodes[i];
    if (
      i > 0 &&
      child.nodeType === Node.ELEMENT_NODE &&
      BLOCK_TAGS.has((child as HTMLElement).tagName) &&
      out.length > 0 &&
      !out.endsWith('\n')
    ) {
      out += '\n';
    }
    out += serializeNode(child, root);
  }
  return out;
}

function serializeEditor(el: HTMLElement): string {
  // Browsers often leave a lone <br> or <div><br></div> after deleting all content.
  if (el.childNodes.length === 0) return '';
  if (el.childNodes.length === 1) {
    const only = el.firstChild;
    if (only?.nodeName === 'BR' && (only as HTMLElement).dataset.newline !== 'true') return '';
    if (
      only?.nodeType === Node.ELEMENT_NODE &&
      BLOCK_TAGS.has((only as HTMLElement).tagName) &&
      only.childNodes.length === 1 &&
      only.firstChild?.nodeName === 'BR' &&
      (only.firstChild as HTMLElement).dataset.newline !== 'true'
    ) {
      return '';
    }
  }
  return serializeNode(el, el);
}

function domPointToTextOffset(root: HTMLElement, targetNode: Node, targetOffset: number): number {
  let count = 0;
  let found = false;

  const walk = (node: Node) => {
    if (found) return;
    if (node === targetNode) {
      if (node.nodeType === Node.TEXT_NODE) {
        count += normalizeEditorText((node as Text).data.slice(0, targetOffset)).length;
      } else if (node.nodeType === Node.ELEMENT_NODE) {
        const el = node as HTMLElement;
        const chipToken = getChipToken(el);
        if (chipToken) {
          count += targetOffset > 0 ? chipToken.length : 0;
        } else {
          const limit = Math.min(targetOffset, el.childNodes.length);
          for (let i = 0; i < limit; i++) {
            const child = el.childNodes[i];
            if (
              i > 0 &&
              child.nodeType === Node.ELEMENT_NODE &&
              BLOCK_TAGS.has((child as HTMLElement).tagName) &&
              count > 0
            ) {
              const prev = serializeNode(el.childNodes[i - 1], root);
              if (prev.length > 0 && !prev.endsWith('\n')) count += 1;
            }
            count += serializeNode(child, root).length;
          }
        }
      }
      found = true;
      return;
    }
    if (node.nodeType === Node.TEXT_NODE) {
      count += normalizeEditorText((node as Text).data).length;
      return;
    }
    if (node.nodeType !== Node.ELEMENT_NODE) return;
    const el = node as HTMLElement;
    const chipToken = getChipToken(el);
    if (chipToken) {
      if (el.contains(targetNode)) {
        count += chipToken.length;
        found = true;
      } else {
        count += chipToken.length;
      }
      return;
    }
    if (el.tagName === 'BR') {
      if (el.dataset.sentinel !== 'true' && !isBogusTrailingBr(el, root)) count += 1;
      return;
    }
    for (let i = 0; i < el.childNodes.length; i++) {
      const child = el.childNodes[i];
      if (
        i > 0 &&
        child.nodeType === Node.ELEMENT_NODE &&
        BLOCK_TAGS.has((child as HTMLElement).tagName) &&
        count > 0
      ) {
        const prev = serializeNode(el.childNodes[i - 1], root);
        if (prev.length > 0 && !prev.endsWith('\n')) count += 1;
      }
      walk(child);
      if (found) return;
    }
  };

  walk(root);
  return count;
}

function getSelectionOffsets(el: HTMLElement): { start: number; end: number } | null {
  const sel = window.getSelection();
  if (!sel || sel.rangeCount === 0) return null;
  const range = sel.getRangeAt(0);
  if (!el.contains(range.startContainer) || !el.contains(range.endContainer)) return null;
  const start = domPointToTextOffset(el, range.startContainer, range.startOffset);
  const end = range.collapsed ? start : domPointToTextOffset(el, range.endContainer, range.endOffset);
  return start <= end ? { start, end } : { start: end, end: start };
}

function setCaretOffset(el: HTMLElement, targetOffset: number) {
  const sel = window.getSelection();
  if (!sel) return;
  const range = document.createRange();
  let count = 0;
  let placed = false;

  const place = (node: Node, offset: number) => {
    range.setStart(node, offset);
    range.collapse(true);
    sel.removeAllRanges();
    sel.addRange(range);
    placed = true;
  };

  const walk = (parent: HTMLElement) => {
    for (let i = 0; i < parent.childNodes.length; i++) {
      if (placed) return;
      const child = parent.childNodes[i];
      if (child.nodeType === Node.TEXT_NODE) {
        const data = (child as Text).data;
        const len = normalizeEditorText(data).length;
        if (targetOffset <= count + len) {
          place(child, Math.max(0, Math.min(targetOffset - count, data.length)));
          return;
        }
        count += len;
      } else if (child.nodeType === Node.ELEMENT_NODE) {
        const childEl = child as HTMLElement;
        const chipToken = getChipToken(childEl);
        if (chipToken) {
          const len = chipToken.length;
          if (targetOffset <= count) {
            place(parent, i);
            return;
          }
          if (targetOffset <= count + len) {
            place(parent, i + 1);
            return;
          }
          count += len;
        } else if (childEl.tagName === 'BR') {
          if (childEl.dataset.sentinel === 'true') continue;
          if (targetOffset <= count) {
            place(parent, i);
            return;
          }
          count += 1;
          if (targetOffset === count) {
            const next = parent.childNodes[i + 1];
            if (next && next.nodeType === Node.TEXT_NODE) {
              place(next, 0);
            } else {
              place(parent, i + 1);
            }
            return;
          }
        } else {
          walk(childEl);
        }
      }
    }
  };

  walk(el);
  if (!placed) {
    let endIdx = el.childNodes.length;
    while (
      endIdx > 0 &&
      el.childNodes[endIdx - 1].nodeType === Node.ELEMENT_NODE &&
      (el.childNodes[endIdx - 1] as HTMLElement).dataset.sentinel === 'true'
    ) {
      endIdx -= 1;
    }
    const last = endIdx > 0 ? el.childNodes[endIdx - 1] : null;
    if (last && last.nodeType === Node.TEXT_NODE) {
      place(last, (last as Text).data.length);
    } else {
      place(el, endIdx);
    }
  }
}

export function formatPromptWithAttachments(prompt: string, attachments: UploadedAttachment[]): string {
  const text = prompt.trim();
  if (attachments.length === 0) return text;
  const lines = attachments.map((a) => `[Attached image "${a.name}": ${a.path}]`);
  return text ? `${text}\n\n${lines.join('\n')}` : lines.join('\n');
}

async function hashImageFile(file: File): Promise<string | null> {
  if (typeof crypto === 'undefined' || !crypto.subtle) return null;
  const digest = await crypto.subtle.digest('SHA-256', await file.arrayBuffer());
  return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, '0')).join('');
}

interface Suggestion {
  key: string;
  label: string;
  hint: string;
  insert: string;
  kind: 'command' | 'skill' | 'subagent' | 'model' | 'file';
  badge?: string;
  provider?: PickerModel['provider'];
  mark?: string;
}

const SLASH_COMMANDS: Suggestion[] = [
  { key: '/btw', label: '/btw', hint: 'Ephemeral sidechat — ask without interrupting or polluting context', insert: '/btw ', kind: 'command' },
  { key: '/plan', label: '/plan', hint: 'Propose a step-by-step plan before editing', insert: '/plan ', kind: 'command' },
  { key: '/goal', label: '/goal', hint: 'Run thoroughly until the goal is fully achieved', insert: '/goal ', kind: 'command' },
  { key: '/compact', label: '/compact', hint: 'Compact or summarize conversation context', insert: '/compact ', kind: 'command' },
  { key: '/review', label: '/review', hint: 'Review changes and surface bugs or risks', insert: '/review ', kind: 'command' },
  { key: '/browser', label: '/browser', hint: 'Web browsing or UI inspection task', insert: '/browser ', kind: 'command' },
  { key: '/schedule', label: '/schedule', hint: 'Run a task on a schedule or timer', insert: '/schedule ', kind: 'command' },
  { key: '/teamwork', label: '/teamwork', hint: 'Coordinate multiple agents on a large task', insert: '/teamwork ', kind: 'command' },
  { key: '/boost', label: '/boost', hint: 'Deep reasoning and rigorous verification', insert: '/boost ', kind: 'command' },
  { key: '/learn', label: '/learn', hint: 'Persist a convention or correction for later', insert: '/learn ', kind: 'command' },
  { key: '/usage', label: '/usage', hint: 'Show token/model usage and quota info', insert: '/usage ', kind: 'command' },
  { key: '/grill-me', label: '/grill-me', hint: 'Align on design decisions via quick Q&A', insert: '/grill-me ', kind: 'command' },
  { key: '/help', label: '/help', hint: 'Show available commands and tips', insert: '/help ', kind: 'command' },
];

const CONTEXT_MENTIONS: Suggestion[] = [
  { key: '@ctx:diff', label: '@diff', hint: 'Context — current uncommitted diff', insert: '@diff ', kind: 'skill' },
  { key: '@ctx:branch', label: '@branch', hint: 'Context — active worktree branch', insert: '@branch ', kind: 'skill' },
  { key: '@ctx:terminal', label: '@terminal', hint: 'Context — recent terminal output', insert: '@terminal ', kind: 'skill' },
  { key: '@ctx:docs', label: '@docs', hint: 'Context — project docs & AGENTS.md', insert: '@docs ', kind: 'skill' },
];

interface TriggerMatch {
  kind: 'slash' | 'at';
  query: string;
  start: number;
  end: number;
}

function detectTrigger(text: string, cursor: number): TriggerMatch | null {
  const before = text.slice(0, cursor);
  const m = /(^|\s)([/@])([^\s/@]*)$/.exec(before);
  if (!m) return null;
  const symbol = m[2];
  const query = m[3] ?? '';
  const start = before.length - symbol.length - query.length;
  return {
    kind: symbol === '/' ? 'slash' : 'at',
    query,
    start,
    end: cursor,
  };
}

interface ComposerProps {
  value: string;
  onChange: (value: string) => void;
  onSubmit: () => void;
  placeholder: string;
  /** Enables @file search against the active session worktree. */
  sessionId?: string;
  /** Enables @file/@folder search against the selected workspace before a session exists. */
  workspaceId?: string;
  /** Optional subfolder inside workspaceId for @file/@folder search. */
  workspaceSubpath?: string;
  /** Installed global & workspace skills for @mention autocomplete and active badge. */
  skills?: Skill[];
  /** Available AI models for @mention switching / sub-agent delegation. */
  models?: PickerModel[];
  /** Existing child sub-agents for @id / @name follow-up routing. */
  subagents?: Session[];
  /** Show a subtle delegation hint badge when the prompt starts with @model. */
  delegatesSubagent?: boolean;
  /** Opens the Skills manager modal. */
  onOpenSkills?: () => void;
  attachments?: UploadedAttachment[];
  onAttachmentsChange?: (next: UploadedAttachment[]) => void;
  disabled?: boolean;
  /** Agent is working: show stop plus queue/immediate controls. */
  busy?: boolean;
  onStop?: () => void;
  /** Interrupt the running task and send immediately while busy. */
  onSubmitImmediate?: () => void;
  submitting?: boolean;
  canSubmit?: boolean;
  rows?: number;
  /** Controls rendered after the built-in attach button (model picker, access, ...). */
  toolbar?: ReactNode;
  /** Controls pinned to the right edge before the send button (keeps right-aligned popovers stable). */
  toolbarRight?: ReactNode;
  /** Incrementing this counter focuses the composer textarea and moves the cursor to the end. */
  focusNonce?: number;
  voiceEnabled?: boolean;
  voiceLanguage?: VoiceLanguage;
  className?: string;
}

/** Shared prompt box used by the new-thread screen and the chat follow-up. */
export function Composer({
  value,
  onChange,
  onSubmit,
  placeholder,
  sessionId,
  workspaceId,
  workspaceSubpath,
  skills = [],
  models = [],
  subagents = [],
  delegatesSubagent = false,
  onOpenSkills,
  attachments = [],
  onAttachmentsChange,
  disabled,
  busy,
  onStop,
  onSubmitImmediate,
  submitting,
  canSubmit = true,
  rows = 2,
  toolbar,
  toolbarRight,
  focusNonce,
  voiceEnabled = false,
  voiceLanguage = 'auto',
  className,
}: ComposerProps) {
  const editorRef = useRef<HTMLDivElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const listboxRef = useRef<HTMLDivElement | null>(null);
  const domValueRef = useRef<string | null>(null);
  const domActiveKeyRef = useRef<string>('');
  const composingRef = useRef(false);
  const [pendingIndices, setPendingIndices] = useState<number[]>([]);
  const [cursor, setCursor] = useState(0);
  const [dismissedAt, setDismissedAt] = useState<number | null>(null);
  const [activeIdx, setActiveIdx] = useState(0);
  const [fileResults, setFileResults] = useState<FileEntry[]>([]);
  const [searchingFiles, setSearchingFiles] = useState(false);
  const [planMode, setPlanMode] = useState(false);
  const [uploadingCount, setUploadingCount] = useState(0);
  const [attachError, setAttachError] = useState<string | null>(null);
  const voice = useVoiceInput(value, onChange, { enabled: voiceEnabled, language: voiceLanguage });

  const trigger = useMemo(() => {
    if (disabled) return null;
    const t = detectTrigger(value, cursor);
    if (!t || t.start === dismissedAt) return null;
    return t;
  }, [value, cursor, disabled, dismissedAt]);

  // Fetch worktree or workspace files/folders for @ mentions.
  useEffect(() => {
    if (!trigger || trigger.kind !== 'at' || (!sessionId && !workspaceId)) {
      setFileResults([]);
      setSearchingFiles(false);
      return;
    }
    let cancelled = false;
    setSearchingFiles(true);
    const timer = window.setTimeout(() => {
      const req = sessionId
        ? api.searchSessionFiles(sessionId, trigger.query)
        : api.searchWorkspaceFiles(workspaceId!, trigger.query, workspaceSubpath);
      void req
        .then((res) => {
          if (!cancelled) setFileResults(res.entries ?? []);
        })
        .catch(() => {
          if (!cancelled) setFileResults([]);
        })
        .finally(() => {
          if (!cancelled) setSearchingFiles(false);
        });
    }, 100);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [trigger?.kind, trigger?.query, sessionId, workspaceId, workspaceSubpath]);

  const activeSkills = useMemo(() => skills.filter((s) => s.enabled), [skills]);

  const [promptTemplates, setPromptTemplates] = useState<import('../types/api').PromptTemplate[]>([]);

  useEffect(() => {
    let cancelled = false;
    api
      .listPromptTemplates()
      .then((list) => {
        if (!cancelled) setPromptTemplates(list);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);

  const suggestions = useMemo<Suggestion[]>(() => {
    if (!trigger) return [];
    const q = trigger.query.toLowerCase();
    if (trigger.kind === 'slash') {
      const tplSuggestions: Suggestion[] = promptTemplates
        .filter(
          (t) =>
            !q ||
            t.title.toLowerCase().includes(q) ||
            t.content.toLowerCase().includes(q),
        )
        .map((t) => ({
          key: `tpl:${t.id}`,
          label: `/${t.title}`,
          hint: t.content.slice(0, 72),
          insert: t.content,
          kind: 'command' as const,
        }));
      const base = SLASH_COMMANDS.filter(
        (c) => !q || c.label.toLowerCase().includes(q) || c.hint.toLowerCase().includes(q),
      );
      return [...tplSuggestions, ...base];
    }
    const installedIds = new Set(skills.map((s) => s.id.toLowerCase()));
    const dynamicSkills: Suggestion[] = skills
      .filter(
        (s) =>
          !q ||
          s.id.toLowerCase().includes(q) ||
          s.name.toLowerCase().includes(q) ||
          s.description.toLowerCase().includes(q),
      )
      .map((s) => ({
        key: `skill:${s.scope}:${s.id}`,
        label: `@${s.id}`,
        hint: s.description || `${s.scope === 'workspace' ? 'Project' : 'Global'} skill`,
        insert: `@${s.id} `,
        kind: 'skill',
        badge: s.enabled ? 'Active' : s.scope === 'workspace' ? 'Project' : 'Global',
      }));
    const contextItems = CONTEXT_MENTIONS.filter((c) => {
      const id = c.label.replace(/^@/, '').toLowerCase();
      if (installedIds.has(id)) return false;
      return !q || c.label.toLowerCase().includes(q) || c.hint.toLowerCase().includes(q);
    });
    const subagentItems: Suggestion[] = subagents
      .filter((s) => {
        if (!q) return true;
        return (
          s.id.toLowerCase().includes(q) ||
          (s.role?.toLowerCase().includes(q) ?? false) ||
          (s.title?.toLowerCase().includes(q) ?? false) ||
          (s.role ? slugifyMention(s.role).includes(q) : false) ||
          (s.title ? slugifyMention(s.title).includes(q) : false)
        );
      })
      .map((s) => ({
        key: `subagent:${s.id}`,
        label: `@${s.id}`,
        hint: `${subagentLabel(s)} · sub-agent`,
        insert: `@${s.id} `,
        kind: 'subagent',
        badge: s.is_working ? 'Working' : s.status,
      }));
    const modelItems: Suggestion[] = models
      .filter((m) => m.installed !== false)
      .filter((m) => {
        if (!q) return true;
        const token = modelMentionToken(m).toLowerCase();
        return (
          token.includes(q) ||
          m.name.toLowerCase().includes(q) ||
          (m.group?.toLowerCase().includes(q) ?? false) ||
          (m.providerId?.toLowerCase().includes(q) ?? false) ||
          (m.description?.toLowerCase().includes(q) ?? false)
        );
      })
      .slice(0, 12)
      .map((m) => ({
        key: `model:${m.id}`,
        label: `@${modelMentionToken(m)}`,
        hint: delegatesSubagent ? `${m.name} · new` : m.name,
        insert: `@${modelMentionToken(m)} `,
        kind: 'model',
        badge: m.group || m.providerId || 'Model',
        provider: m.provider,
        mark: m.mark,
      }));
    const files: Suggestion[] = fileResults.map((f) => ({
      key: `file:${f.path}`,
      label: f.path,
      hint: f.is_dir ? 'Folder' : 'File',
      insert: `@${f.path} `,
      kind: 'file',
    }));
    return [...subagentItems, ...modelItems, ...dynamicSkills, ...contextItems, ...files];
  }, [trigger, fileResults, skills, models, subagents, delegatesSubagent]);

  useEffect(() => {
    setActiveIdx(0);
  }, [trigger?.kind, trigger?.query]);

  useEffect(() => {
    if (!trigger || suggestions.length === 0) return;
    listboxRef.current
      ?.querySelector<HTMLElement>('[aria-selected="true"]')
      ?.scrollIntoView({ block: 'nearest' });
  }, [activeIdx, trigger, suggestions.length]);

  const activeIndices = useMemo(() => {
    const set = new Set<number>(pendingIndices);
    for (const a of attachments) {
      const idx = parseAttachmentIndex(a.name);
      if (idx !== null) set.add(idx);
    }
    return set;
  }, [attachments, pendingIndices]);

  const activeKey = useMemo(
    () => Array.from(activeIndices).sort((a, b) => a - b).join(','),
    [activeIndices],
  );

  const valueRef = useRef(value);
  valueRef.current = value;
  const attachmentsRef = useRef(attachments);
  attachmentsRef.current = attachments;
  const pendingIndicesRef = useRef<Set<number>>(new Set());
  const pendingHashesRef = useRef<Set<string>>(new Set());
  const selectionRef = useRef<{ start: number; end: number }>({
    start: value.length,
    end: value.length,
  });

  function currentActiveIndices(): Set<number> {
    const set = new Set<number>(pendingIndicesRef.current);
    for (const a of attachmentsRef.current) {
      const idx = parseAttachmentIndex(a.name);
      if (idx !== null) set.add(idx);
    }
    return set;
  }

  const modelMap = useMemo(() => buildModelMentionMap(models), [models]);
  const modelsKey = useMemo(() => models.map((m) => m.id).join(','), [models]);
  const domModelsKeyRef = useRef(modelsKey);

  function syncEditorDom(nextVal: string, caretOffset?: number, focus = false) {
    const el = editorRef.current;
    if (!el) return;
    const indices = currentActiveIndices();
    buildEditorDom(el, nextVal, indices, modelMap);
    domValueRef.current = nextVal;
    domActiveKeyRef.current = Array.from(indices).sort((a, b) => a - b).join(',');
    domModelsKeyRef.current = modelsKey;
    if (caretOffset !== undefined && (focus || document.activeElement === el)) {
      if (focus) el.focus();
      setCaretOffset(el, Math.max(0, Math.min(caretOffset, nextVal.length)));
    }
  }

  function commitValue(nextVal: string, nextCursor: number, focus = false) {
    const clamped = Math.max(0, Math.min(nextCursor, nextVal.length));
    valueRef.current = nextVal;
    selectionRef.current = { start: clamped, end: clamped };
    syncEditorDom(nextVal, clamped, focus);
    onChange(nextVal);
    setCursor(clamped);
  }

  useEffect(() => {
    if (composingRef.current) return;
    if (
      domValueRef.current === value &&
      domActiveKeyRef.current === activeKey &&
      domModelsKeyRef.current === modelsKey
    ) {
      return;
    }
    const el = editorRef.current;
    if (!el) return;
    const wasFocused = document.activeElement === el;
    const caret = wasFocused ? (getSelectionOffsets(el)?.start ?? selectionRef.current.start) : undefined;
    buildEditorDom(el, value, activeIndices, modelMap);
    domValueRef.current = value;
    domActiveKeyRef.current = activeKey;
    domModelsKeyRef.current = modelsKey;
    if (wasFocused && caret !== undefined) {
      setCaretOffset(el, Math.max(0, Math.min(caret, value.length)));
    }
  }, [value, activeKey, activeIndices, modelMap, modelsKey]);

  useEffect(() => {
    if (!focusNonce) return;
    requestAnimationFrame(() => {
      const el = editorRef.current;
      if (!el) return;
      el.focus();
      const end = valueRef.current.length;
      selectionRef.current = { start: end, end };
      setCaretOffset(el, end);
      setCursor(end);
    });
  }, [focusNonce]);

  function getSelectionRange(): { start: number; end: number } {
    const max = valueRef.current.length;
    const clamp = (r: { start: number; end: number }) => {
      const start = Math.max(0, Math.min(r.start, max));
      const end = Math.max(start, Math.min(r.end, max));
      return { start, end };
    };
    const el = editorRef.current;
    if (el && document.activeElement === el) {
      const offsets = getSelectionOffsets(el);
      if (offsets) return clamp(offsets);
    }
    return clamp(selectionRef.current);
  }

  function applySuggestion(s: Suggestion) {
    if (!trigger) return;
    const next = valueRef.current.slice(0, trigger.start) + s.insert + valueRef.current.slice(trigger.end);
    const nextCursor = trigger.start + s.insert.length;
    setDismissedAt(trigger.start);
    commitValue(next, nextCursor, true);
  }

  function insertTrigger(symbol: '/' | '@') {
    const { start, end } = getSelectionRange();
    const curVal = valueRef.current;
    const needsSpace = start > 0 && !/\s/.test(curVal[start - 1]);
    const insert = (needsSpace ? ' ' : '') + symbol;
    const next = curVal.slice(0, start) + insert + curVal.slice(end);
    const nextCursor = start + insert.length;
    setDismissedAt(null);
    commitValue(next, nextCursor, true);
  }

  function togglePlanMode() {
    const next = !planMode;
    setPlanMode(next);
    const curVal = valueRef.current;
    const trimmed = curVal.trimStart();
    if (next && !trimmed.startsWith('/plan ')) {
      commitValue(`/plan ${curVal}`, selectionRef.current.start + 6, true);
    } else if (!next && curVal.startsWith('/plan ')) {
      commitValue(curVal.slice(6), Math.max(0, selectionRef.current.start - 6), true);
    } else {
      editorRef.current?.focus();
    }
  }

  function insertAtCursor(inserted: string, focus = true) {
    const { start, end } = getSelectionRange();
    const { value: nextVal, cursor: nextCursor } = insertInlineText(
      valueRef.current,
      start,
      end,
      inserted,
    );
    setDismissedAt(null);
    commitValue(nextVal, nextCursor, focus);
  }

  function replaceSelection(rawText: string, focus = true) {
    const { start, end } = getSelectionRange();
    const curVal = valueRef.current;
    const nextVal = curVal.slice(0, start) + rawText + curVal.slice(end);
    setDismissedAt(null);
    commitValue(nextVal, start + rawText.length, focus);
  }

  function appendAttachment(uploaded: UploadedAttachment, index: number) {
    if (!onAttachmentsChange) return;
    const labeled: UploadedAttachment = {
      ...uploaded,
      name: formatAttachmentName(index, uploaded.name),
    };
    const next = [...attachmentsRef.current, labeled];
    attachmentsRef.current = next;
    onAttachmentsChange(next);
  }

  function removeAttachment(att: UploadedAttachment) {
    const nextAtts = attachmentsRef.current.filter((x) => x.id !== att.id);
    attachmentsRef.current = nextAtts;
    onAttachmentsChange?.(nextAtts);
    const idx = parseAttachmentIndex(att.name);
    if (idx !== null) {
      const nextVal = removeImageToken(valueRef.current, idx);
      if (nextVal !== valueRef.current) {
        const nextPos = Math.min(selectionRef.current.start, nextVal.length);
        commitValue(nextVal, nextPos, false);
        return;
      }
    }
    syncEditorDom(valueRef.current);
  }

  async function uploadImageFiles(files: File[]) {
    if (!onAttachmentsChange || files.length === 0) return;
    setAttachError(null);
    const hashed = await Promise.all(
      files.map(async (file) => ({ file, hash: await hashImageFile(file) })),
    );
    const seen = new Set<string>(pendingHashesRef.current);
    for (const a of attachmentsRef.current) {
      if (a.sha256) seen.add(a.sha256);
    }
    const unique: { file: File; hash: string | null }[] = [];
    let skipped = 0;
    for (const item of hashed) {
      if (item.hash && seen.has(item.hash)) {
        skipped += 1;
        continue;
      }
      if (item.hash) seen.add(item.hash);
      unique.push(item);
    }
    if (skipped > 0 && unique.length > 0) {
      setAttachError('Duplicate images were skipped.');
    }
    if (unique.length === 0) return;

    const startIdx = nextImageIndex(
      valueRef.current,
      attachmentsRef.current,
      pendingIndicesRef.current,
    );
    const entries = unique.map(({ file, hash }, offset) => ({
      file,
      hash,
      index: startIdx + offset,
    }));
    for (const { index, hash } of entries) {
      pendingIndicesRef.current.add(index);
      if (hash) pendingHashesRef.current.add(hash);
    }
    setPendingIndices(Array.from(pendingIndicesRef.current));
    insertAtCursor(entries.map((entry) => imagePlaceholderToken(entry.index)).join(' '), true);
    setUploadingCount((c) => c + entries.length);
    for (const { file, hash, index } of entries) {
      try {
        const uploaded = await api.uploadAttachment(file);
        if (new RegExp(`\\b${imagePlaceholderToken(index)}\\b`).test(valueRef.current)) {
          appendAttachment({ ...uploaded, sha256: uploaded.sha256 ?? hash ?? undefined }, index);
        }
      } catch (err) {
        const cleaned = removeImageToken(valueRef.current, index);
        if (cleaned !== valueRef.current) {
          const nextPos = Math.min(selectionRef.current.start, cleaned.length);
          commitValue(cleaned, nextPos, false);
        }
        setAttachError(err instanceof Error ? err.message : 'Failed to upload image');
      } finally {
        pendingIndicesRef.current.delete(index);
        if (hash) pendingHashesRef.current.delete(hash);
        setPendingIndices(Array.from(pendingIndicesRef.current));
        setUploadingCount((c) => Math.max(0, c - 1));
      }
    }
  }

  function handlePaste(e: ClipboardEvent<HTMLDivElement>) {
    const images: File[] = [];
    const others: File[] = [];
    const pushFile = (file: File, mime: string) => {
      if (mime.startsWith('image/') && onAttachmentsChange) {
        const ext = mime.split('/')[1]?.replace('jpeg', 'jpg') || 'png';
        const named =
          file.name && file.name !== 'image.png'
            ? file
            : new File([file], `pasted-${Date.now()}-${images.length + 1}.${ext}`, { type: mime });
        images.push(named);
      } else {
        others.push(file);
      }
    };

    const items = e.clipboardData?.items;
    if (items) {
      for (const item of Array.from(items)) {
        if (item.kind !== 'file') continue;
        const file = item.getAsFile();
        if (file) pushFile(file, item.type || file.type);
      }
    }
    if (images.length === 0 && others.length === 0 && e.clipboardData?.files?.length) {
      for (const file of Array.from(e.clipboardData.files)) {
        pushFile(file, file.type);
      }
    }
    if (images.length > 0 || others.length > 0) {
      e.preventDefault();
      if (images.length > 0) {
        void uploadImageFiles(images);
      }
      if (others.length > 0) {
        insertAtCursor(others.map((f) => `@${f.name}`).join(' '), true);
      }
      return;
    }

    const plain = e.clipboardData?.getData('text/plain') ?? '';
    if (plain) {
      e.preventDefault();
      replaceSelection(plain.replace(/\r\n?/g, '\n'), true);
      return;
    }

    // Fallback for Linux WebKitGTK (Wails .deb), where pasting an image into an
    // editable element often omits image entries from clipboardData.
    if (onAttachmentsChange) {
      e.preventDefault();
      setAttachError(null);
      setUploadingCount((c) => c + 1);
      void api
        .pasteClipboardImage()
        .then((uploaded) => {
          if (uploaded) {
            if (
              uploaded.sha256 &&
              (pendingHashesRef.current.has(uploaded.sha256) ||
                attachmentsRef.current.some((a) => a.sha256 === uploaded.sha256))
            ) {
              return;
            }
            const idx = nextImageIndex(
              valueRef.current,
              attachmentsRef.current,
              pendingIndicesRef.current,
            );
            appendAttachment(uploaded, idx);
            insertAtCursor(imagePlaceholderToken(idx), false);
          }
        })
        .catch(() => {
          // Ignore clipboard probe failures on non-image pastes.
        })
        .finally(() => {
          setUploadingCount((c) => Math.max(0, c - 1));
        });
    }
  }

  function handleAttachFiles(files: FileList | null) {
    if (!files || files.length === 0) return;
    const all = Array.from(files);
    const images = all.filter((f) => f.type.startsWith('image/'));
    const others = all.filter((f) => !f.type.startsWith('image/'));
    if (images.length > 0 && onAttachmentsChange) {
      void uploadImageFiles(images);
    }
    const textFiles = onAttachmentsChange ? others : all;
    if (textFiles.length > 0) {
      insertAtCursor(textFiles.map((f) => `@${f.name}`).join(' '), true);
    }
    editorRef.current?.focus();
    if (fileInputRef.current) fileInputRef.current.value = '';
  }

  const effectiveCanSubmit =
    (canSubmit || attachments.length > 0) && uploadingCount === 0;

  function pruneDeletedAttachments(prevVal: string, nextVal: string) {
    if (!onAttachmentsChange || attachmentsRef.current.length === 0) return;
    const nextAtts = attachmentsRef.current.filter((a) => {
      const idx = parseAttachmentIndex(a.name);
      if (idx === null) return true;
      const re = new RegExp(`\\b${imagePlaceholderToken(idx)}\\b`);
      return !re.test(prevVal) || re.test(nextVal);
    });
    if (nextAtts.length !== attachmentsRef.current.length) {
      attachmentsRef.current = nextAtts;
      onAttachmentsChange(nextAtts);
    }
  }

  function handleInput() {
    const el = editorRef.current;
    if (!el) return;
    const prevVal = valueRef.current;
    const nextVal = serializeEditor(el);
    const offsets = getSelectionOffsets(el) ?? { start: nextVal.length, end: nextVal.length };
    domValueRef.current = nextVal;
    valueRef.current = nextVal;
    selectionRef.current = offsets;
    onChange(nextVal);
    setCursor(offsets.start);
    setDismissedAt(null);
    if (!composingRef.current) {
      pruneDeletedAttachments(prevVal, nextVal);
    }
  }

  function handleKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (trigger && suggestions.length > 0) {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setActiveIdx((i) => (i + 1) % suggestions.length);
        return;
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault();
        setActiveIdx((i) => (i - 1 + suggestions.length) % suggestions.length);
        return;
      }
      if (e.key === 'Enter' || e.key === 'Tab') {
        const picked = suggestions[activeIdx] ?? suggestions[0];
        const typedToken = value.slice(trigger.start, trigger.end);
        // If the user typed an exact standalone command (e.g. "/usage") and hit Enter, send it.
        if (e.key === 'Enter' && !e.shiftKey && trigger.kind === 'slash' && typedToken === picked.label) {
          setDismissedAt(trigger.start);
          if (effectiveCanSubmit && !submitting) {
            e.preventDefault();
            onSubmit();
          }
          return;
        }
        e.preventDefault();
        applySuggestion(picked);
        return;
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        setDismissedAt(trigger.start);
        return;
      }
    }
    if (
      (e.key === 'Backspace' || e.key === 'Delete') &&
      !e.ctrlKey &&
      !e.metaKey &&
      !e.altKey &&
      !e.nativeEvent.isComposing &&
      onAttachmentsChange
    ) {
      const { start, end } = getSelectionRange();
      if (start === end) {
        const curVal = valueRef.current;
        const pos = Math.min(start, curVal.length);
        let matchToken: string | null = null;
        let idx: number | null = null;
        let tokStart = pos;
        let tokEnd = pos;
        if (e.key === 'Backspace' && !/^\w/.test(curVal.slice(pos))) {
          const m = /\bimage(\d+)$/.exec(curVal.slice(0, pos));
          if (m) {
            matchToken = m[0];
            idx = Number(m[1]);
            tokStart = pos - m[0].length;
            tokEnd = pos;
          }
        } else if (e.key === 'Delete' && !/\w$/.test(curVal.slice(0, pos))) {
          const m = /^image(\d+)\b/.exec(curVal.slice(pos));
          if (m) {
            matchToken = m[0];
            idx = Number(m[1]);
            tokStart = pos;
            tokEnd = pos + m[0].length;
          }
        }
        if (
          matchToken &&
          idx !== null &&
          (attachmentsRef.current.some((a) => parseAttachmentIndex(a.name) === idx) ||
            pendingIndicesRef.current.has(idx))
        ) {
          e.preventDefault();
          if (
            tokStart > 0 &&
            curVal[tokStart - 1] === ' ' &&
            (tokEnd === curVal.length || curVal[tokEnd] === ' ')
          ) {
            tokStart -= 1;
          } else if (tokStart === 0 && curVal[tokEnd] === ' ') {
            tokEnd += 1;
          }
          const nextVal = curVal.slice(0, tokStart) + curVal.slice(tokEnd);
          if (!new RegExp(`\\b${matchToken}\\b`).test(nextVal)) {
            const nextAtts = attachmentsRef.current.filter(
              (a) => parseAttachmentIndex(a.name) !== idx,
            );
            if (nextAtts.length !== attachmentsRef.current.length) {
              attachmentsRef.current = nextAtts;
              onAttachmentsChange(nextAtts);
            }
          }
          commitValue(nextVal, tokStart, true);
          return;
        }
      }
    }
    if (e.key === 'Enter' && e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      replaceSelection('\n', true);
      return;
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      if (!effectiveCanSubmit || submitting) return;
      voice.stop();
      if (busy && (e.ctrlKey || e.metaKey) && onSubmitImmediate) {
        onSubmitImmediate();
      } else {
        onSubmit();
      }
    }
  }

  const syncCursor = () => {
    const el = editorRef.current;
    if (!el) return;
    const offsets = getSelectionOffsets(el);
    if (!offsets) return;
    selectionRef.current = offsets;
    setCursor(offsets.start);
    setDismissedAt(null);
  };

  const isBtwDraft = /^\s*\/btw(?:\s|$)/i.test(value);
  const delegatedSubagentDraft = useMemo(
    () => (subagents.length > 0 ? parseDelegatedSubagent(value, subagents) : null),
    [value, subagents],
  );
  const delegatedDraft = useMemo(
    () =>
      !delegatedSubagentDraft && models.length > 0
        ? parseDelegatedModel(value, models)
        : null,
    [value, models, delegatedSubagentDraft],
  );

  return (
    <div className={cn('relative', className)}>
      {trigger && (suggestions.length > 0 || searchingFiles) && (
        <div
          ref={listboxRef}
          role="listbox"
          className="absolute bottom-full left-0 z-50 mb-2 max-h-64 w-full max-w-[460px] overflow-y-auto rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg"
        >
          <div className="flex items-center justify-between px-2 py-1 text-[10px] font-medium uppercase tracking-wide text-muted-foreground">
            <span>
              {trigger.kind === 'slash'
                ? 'Commands'
                : subagents.length > 0
                  ? 'Sub-agents, Models, Skills & Files'
                  : models.length > 0
                    ? 'Models, Skills & Files'
                    : 'Skills & Files'}
            </span>
            {searchingFiles && <Loader2 className="size-3 animate-spin" />}
          </div>
          {suggestions.map((s, i) => {
            const active = i === activeIdx;
            return (
              <button
                key={s.key}
                type="button"
                role="option"
                aria-selected={active}
                onMouseEnter={() => setActiveIdx(i)}
                onMouseDown={(e) => {
                  e.preventDefault();
                  applySuggestion(s);
                }}
                className={cn(
                  'flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs',
                  active ? 'bg-accent text-accent-foreground' : 'text-popover-foreground hover:bg-accent/60',
                )}
              >
                {s.kind === 'command' ? (
                  <Terminal className="size-3.5 shrink-0 text-violet-300" />
                ) : s.kind === 'subagent' ? (
                  <Bot className="size-3.5 shrink-0 text-emerald-400" />
                ) : s.kind === 'model' ? (
                  <ProviderMark provider={s.provider} mark={s.mark} className="size-3.5" />
                ) : s.kind === 'skill' ? (
                  <Sparkles className="size-3.5 shrink-0 text-amber-300" />
                ) : s.hint === 'Folder' ? (
                  <FolderIcon name={s.label} className="size-3.5" />
                ) : (
                  <FileIcon name={s.label} className="size-3.5" />
                )}
                <span className="shrink-0 font-mono text-[11.5px] font-medium">{s.label}</span>
                {s.badge && (
                  <span
                    className={cn(
                      'shrink-0 rounded px-1 py-px text-[9.5px] font-medium',
                      s.badge === 'Active'
                        ? 'bg-amber-500/15 text-amber-300'
                        : 'bg-muted text-muted-foreground',
                    )}
                  >
                    {s.badge}
                  </span>
                )}
                <span className="ml-auto truncate text-[11px] text-muted-foreground">{s.hint}</span>
              </button>
            );
          })}
        </div>
      )}

      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (effectiveCanSubmit && !submitting) {
            voice.stop();
            onSubmit();
          }
        }}
        className={cn(
          'rounded-xl border border-input bg-card shadow-xs transition-colors focus-within:border-ring/60',
          disabled && 'opacity-60',
        )}
      >
        {(attachments.length > 0 || uploadingCount > 0 || attachError || voice.error) && (
          <div className="flex flex-wrap items-center gap-2 px-3 pt-2.5">
            {attachments.map((att) => (
              <div
                key={att.id}
                className="group relative size-14 shrink-0 overflow-hidden rounded-lg border border-border bg-muted/40"
                title={att.name}
              >
                <img
                  src={att.url}
                  alt={att.name}
                  className="size-full object-cover"
                />
                <button
                  type="button"
                  aria-label={`Remove ${att.name}`}
                  onClick={() => removeAttachment(att)}
                  className="absolute right-1 top-1 flex size-5 items-center justify-center rounded-full border border-white/20 bg-black/75 text-white transition-colors hover:bg-black"
                >
                  <X className="size-3" />
                </button>
              </div>
            ))}
            {uploadingCount > 0 && (
              <div
                aria-label="Uploading image"
                title="Uploading image…"
                className="flex size-14 shrink-0 items-center justify-center rounded-lg border border-border bg-muted/40 text-muted-foreground"
              >
                <Loader2 className="size-4 animate-spin" />
              </div>
            )}
            {attachError && <span className="text-[11px] text-destructive">{attachError}</span>}
            {voice.error && <span className="text-[11px] text-destructive">{voice.error}</span>}
          </div>
        )}
        <div className="relative">
          {!value && (
            <div
              aria-hidden="true"
              className="pointer-events-none absolute inset-x-3.5 top-3 truncate text-sm leading-relaxed text-muted-foreground"
            >
              {placeholder}
            </div>
          )}
          <div
            ref={editorRef}
            role="textbox"
            aria-multiline="true"
            aria-label={placeholder}
            aria-disabled={disabled || undefined}
            tabIndex={disabled ? -1 : 0}
            contentEditable={!disabled}
            suppressContentEditableWarning
            onInput={handleInput}
            onPaste={handlePaste}
            onKeyDown={handleKeyDown}
            onKeyUp={(e) => {
              if (['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) {
                syncCursor();
              }
            }}
            onMouseUp={syncCursor}
            onClick={syncCursor}
            onFocus={syncCursor}
            onCompositionStart={() => {
              composingRef.current = true;
            }}
            onCompositionEnd={() => {
              composingRef.current = false;
              handleInput();
            }}
            style={{ minHeight: rows > 2 ? `${rows * 1.5 + 0.75}rem` : '3rem' }}
            className={cn(
              'block max-h-60 w-full overflow-y-auto whitespace-pre-wrap break-words px-3.5 pt-3 text-sm leading-relaxed text-foreground outline-none',
              disabled && 'cursor-not-allowed',
            )}
          />
        </div>
        <div className="flex min-w-0 flex-wrap items-center gap-1 px-2 pb-2 pt-1">
          <input
            ref={fileInputRef}
            type="file"
            multiple
            className="hidden"
            onChange={(e) => handleAttachFiles(e.target.files)}
          />
          <Button
            variant="ghost"
            size="icon-sm"
            title="Attach file reference"
            disabled={disabled}
            onClick={() => fileInputRef.current?.click()}
          >
            <Paperclip className="size-4" />
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            title="Slash commands (/)"
            disabled={disabled}
            onClick={() => insertTrigger('/')}
          >
            <span className="font-mono text-xs font-semibold">/</span>
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            title="Mention model, skill, or file (@)"
            disabled={disabled}
            onClick={() => insertTrigger('@')}
          >
            <AtSign className="size-3.5" />
          </Button>
          {toolbar}
          <Separator vertical className="mx-0.5" />
          <Button
            variant="ghost"
            size="xs"
            title="Plan mode: prefixes prompt with /plan"
            disabled={disabled}
            aria-pressed={planMode}
            onClick={togglePlanMode}
            className={cn(planMode && 'bg-accent text-foreground')}
          >
            <ListChecks className="size-3.5" />
            Plan
          </Button>
          {onOpenSkills && (
            <Button
              variant="ghost"
              size="xs"
              disabled={disabled}
              onClick={onOpenSkills}
              title={
                activeSkills.length > 0
                  ? `Active global skills: ${activeSkills.map((s) => `@${s.id}`).join(', ')} — click to manage`
                  : 'Manage global & workspace skills (Ponytail, etc.)'
              }
              className={cn(
                activeSkills.length > 0
                  ? 'bg-amber-500/12 text-amber-300 hover:bg-amber-500/20 hover:text-amber-200'
                  : 'text-muted-foreground hover:text-foreground',
              )}
            >
              <Sparkles className="size-3.5" />
              {activeSkills.length === 1
                ? activeSkills[0].id
                : activeSkills.length > 1
                  ? `${activeSkills.length} skills`
                  : 'Skills'}
            </Button>
          )}

          <div className="ml-auto flex max-w-full flex-wrap items-center justify-end gap-1">
            {isBtwDraft && (
              <span className="hidden rounded-md border border-info/35 bg-info/10 px-1.5 py-0.5 font-mono text-[10px] font-medium text-info sm:inline-flex">
                /btw sidechat
              </span>
            )}
            {!isBtwDraft && delegatedSubagentDraft && (
              <span className="hidden max-w-[200px] items-center gap-1 truncate rounded-md border border-emerald-500/35 bg-emerald-500/10 px-1.5 py-0.5 text-[10px] font-medium text-emerald-300 sm:inline-flex">
                <Bot className="size-3 shrink-0" />
                <span className="truncate">
                  {delegatedSubagentDraft.rest
                    ? `→ ${subagentLabel(delegatedSubagentDraft.subagent)}`
                    : `open → ${subagentLabel(delegatedSubagentDraft.subagent)}`}
                </span>
              </span>
            )}
            {!isBtwDraft && !delegatedSubagentDraft && delegatedDraft && (
              <span className="hidden max-w-[180px] items-center gap-1 truncate rounded-md border border-border bg-secondary/70 px-1.5 py-0.5 text-[10px] font-medium text-foreground sm:inline-flex">
                <ProviderMark
                  provider={delegatedDraft.model.provider}
                  mark={delegatedDraft.model.mark}
                  className="size-3"
                />
                <span className="truncate">
                  {delegatesSubagent
                    ? delegatedDraft.rest
                      ? `→ ${delegatedDraft.model.name}`
                      : `switch → ${delegatedDraft.model.name}`
                    : `model: ${delegatedDraft.model.name}`}
                </span>
              </span>
            )}
            {toolbarRight}
            {voice.supported && (
              <Button
                variant="ghost"
                size="icon-sm"
                title={
                  voice.transcribing
                    ? 'Transcribing audio…'
                    : voice.listening
                      ? 'Stop voice input'
                      : voice.whisperReady
                        ? 'Voice input (local Whisper)'
                        : 'Voice input (browser fallback)'
                }
                aria-label={voice.listening ? 'Stop voice input' : 'Start voice input'}
                aria-pressed={voice.listening}
                disabled={disabled || voice.transcribing}
                onClick={voice.toggle}
                className={cn(
                  'rounded-full',
                  voice.listening && 'bg-destructive/15 text-destructive hover:bg-destructive/20 hover:text-destructive',
                )}
              >
                {voice.transcribing ? (
                  <Loader2 className="size-4 animate-spin" />
                ) : (
                  <Mic className={cn('size-4', voice.listening && 'animate-pulse')} />
                )}
              </Button>
            )}
            {busy && !isBtwDraft && !delegatedSubagentDraft && !delegatedDraft ? (
              <>
                {effectiveCanSubmit && onSubmitImmediate && (
                  <Button
                    variant="outline"
                    size="xs"
                    disabled={disabled || submitting}
                    title="Interrupt current task and run immediately (Ctrl/⌘+Enter)"
                    onClick={onSubmitImmediate}
                    className="h-7 px-2 text-[11px]"
                  >
                    <Zap className="size-3 text-warning" />
                    Immediately
                  </Button>
                )}
                {effectiveCanSubmit && (
                  <Button
                    type="submit"
                    size="icon-sm"
                    title="Add to waiting queue (Enter)"
                    disabled={disabled || submitting}
                    className="rounded-full"
                  >
                    <Clock className="size-3.5" />
                  </Button>
                )}
                <Button variant="secondary" size="icon-sm" title="Stop" onClick={onStop} className="rounded-full">
                  <Square className="size-3 fill-current" />
                </Button>
              </>
            ) : (
              <Button
                type="submit"
                size="icon-sm"
                title={isBtwDraft ? 'Ask in /btw sidechat (Enter)' : 'Send (Enter)'}
                disabled={disabled || submitting || !effectiveCanSubmit}
                className="rounded-full"
              >
                {submitting ? <Loader2 className="size-4 animate-spin" /> : <ArrowUp className="size-4" />}
              </Button>
            )}
          </div>
        </div>
      </form>
    </div>
  );
}
