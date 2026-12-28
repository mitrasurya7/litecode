import { FileText, Folder } from 'lucide-react';
import { ProviderMark, type PickerModel } from './ModelPickerPopover';

export interface PathMention {
  raw: string;
  path: string;
  isDir: boolean;
}

const PATH_MENTION_RE = /@([A-Za-z0-9_.\-/]+)/g;
const MODEL_MENTION_RE = /@([A-Za-z0-9_.:/\-]+)/g;

function isPathLike(token: string): boolean {
  return token.includes('/') || /\.[A-Za-z0-9]{1,10}$/.test(token);
}

export function buildModelMentionMap(models: PickerModel[]): Map<string, PickerModel> {
  const map = new Map<string, PickerModel>();
  for (const m of models) {
    if (m.installed === false) continue;
    const token = m.id.trim().replace(/\s+/g, '-').toLowerCase();
    if (token) map.set(token, m);
    if (m.rawModelId && m.provider === 'acp') {
      const raw = m.rawModelId.trim().toLowerCase();
      if (raw && !map.has(raw)) map.set(raw, m);
    }
  }
  return map;
}

export type TextMentionPart =
  | string
  | PathMention
  | { raw: string; model: PickerModel };

export function splitMentions(
  text: string,
  modelMap?: ReadonlyMap<string, PickerModel>,
): TextMentionPart[] {
  if (!modelMap || modelMap.size === 0) return splitPathMentions(text);
  const parts: TextMentionPart[] = [];
  let lastIndex = 0;
  for (const m of text.matchAll(MODEL_MENTION_RE)) {
    const idx = m.index ?? 0;
    const token = m[1];
    const model = modelMap.get(token.toLowerCase());
    if (model) {
      if (idx > lastIndex) parts.push(...splitPathMentions(text.slice(lastIndex, idx)));
      parts.push({ raw: m[0], model });
      lastIndex = idx + m[0].length;
    }
  }
  if (lastIndex < text.length) parts.push(...splitPathMentions(text.slice(lastIndex)));
  return parts;
}

export function splitPathMentions(text: string): Array<string | PathMention> {
  const parts: Array<string | PathMention> = [];
  let lastIndex = 0;
  for (const m of text.matchAll(PATH_MENTION_RE)) {
    const idx = m.index ?? 0;
    const path = m[1];
    if (!isPathLike(path)) continue;
    if (idx > lastIndex) parts.push(text.slice(lastIndex, idx));
    parts.push({ raw: m[0], path, isDir: path.endsWith('/') });
    lastIndex = idx + m[0].length;
  }
  if (lastIndex < text.length) parts.push(text.slice(lastIndex));
  return parts;
}

function MentionBadge({ path, isDir }: { path: string; isDir: boolean }) {
  const Icon = isDir ? Folder : FileText;
  return (
    <span
      className="inline-flex items-center gap-1 rounded-md border border-border/70 bg-muted/60 px-1.5 py-0.5 align-baseline text-[12px] font-medium text-foreground"
      title={isDir ? `Folder: ${path}` : `File: ${path}`}
    >
      <Icon className={`size-3 shrink-0 ${isDir ? 'text-amber-400' : 'text-sky-400'}`} />
      <span>@{path}</span>
    </span>
  );
}

function ModelMentionBadge({ raw, model }: { raw: string; model: PickerModel }) {
  return (
    <span
      className="inline-flex items-center gap-1 rounded-md border border-border/70 bg-muted/60 px-1.5 py-0.5 align-baseline text-[12px] font-medium text-foreground"
      title={model.group ? `${model.group}: ${model.name}` : model.name}
    >
      <ProviderMark provider={model.provider} mark={model.mark} className="size-3.5" />
      <span>{raw}</span>
    </span>
  );
}

export function MentionText({ text, models }: { text: string; models?: PickerModel[] }) {
  const modelMap = models && models.length > 0 ? buildModelMentionMap(models) : undefined;
  const parts = splitMentions(text, modelMap);

  return (
    <div className="whitespace-pre-wrap">
      {parts.map((part, i) =>
        typeof part === 'string' ? (
          <span key={i}>{part}</span>
        ) : 'model' in part ? (
          <ModelMentionBadge key={`${part.raw}-${i}`} raw={part.raw} model={part.model} />
        ) : (
          <MentionBadge key={`${part.raw}-${i}`} path={part.path} isDir={part.isDir} />
        ),
      )}
    </div>
  );
}
