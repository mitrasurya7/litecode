import { useId, useMemo, useState } from 'react';
import { Check, Code2, Copy, Maximize2, Workflow } from 'lucide-react';
import { renderMermaidSVG } from 'beautiful-mermaid';
import { Dialog } from './ui/dialog';

interface MermaidBlockProps {
  content: string;
}

const RENDER_OPTIONS = {
  bg: 'var(--card)',
  fg: 'var(--foreground)',
  accent: 'var(--info)',
  transparent: true,
  padding: 20,
  font: 'Inter',
} as const;

function sanitizeSvg(raw: string, idPrefix: string, fitContainer: boolean): string | null {
  const doc = new DOMParser().parseFromString(raw, 'image/svg+xml');
  const svg = doc.documentElement;
  if (!svg || svg.tagName.toLowerCase() !== 'svg' || doc.querySelector('parsererror')) {
    return null;
  }

  // Strip external font imports to stay 100% offline.
  for (const style of svg.querySelectorAll('style')) {
    if (style.textContent) {
      style.textContent = style.textContent.replace(/@import\s+url\([^)]*\);?/gi, '');
    }
  }

  // Remove potentially unsafe SVG/HTML elements.
  for (const bad of svg.querySelectorAll('script, foreignObject, iframe, object, embed')) {
    bad.remove();
  }

  // Collect IDs to scope them per diagram instance so multiple diagrams never collide.
  const idMap = new Map<string, string>();
  for (const el of svg.querySelectorAll('[id]')) {
    const oldId = el.getAttribute('id');
    if (oldId) {
      const nextId = `${idPrefix}-${oldId}`;
      idMap.set(oldId, nextId);
      el.setAttribute('id', nextId);
    }
  }

  for (const el of [svg, ...Array.from(svg.querySelectorAll('*'))]) {
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase();
      if (
        name.startsWith('on') ||
        (/^(?:xlink:)?href$/i.test(name) && /^\s*javascript:/i.test(attr.value))
      ) {
        el.removeAttribute(attr.name);
        continue;
      }
      if (idMap.size > 0 && attr.value.includes('url(#')) {
        const replaced = attr.value.replace(/url\(#([^)]+)\)/g, (match, id: string) => {
          const mapped = idMap.get(id);
          return mapped ? `url(#${mapped})` : match;
        });
        if (replaced !== attr.value) {
          el.setAttribute(attr.name, replaced);
        }
      }
    }
  }

  svg.style.display = 'block';
  svg.style.height = 'auto';
  svg.style.maxWidth = fitContainer ? '100%' : 'none';

  return new XMLSerializer().serializeToString(svg);
}

export default function MermaidBlock({ content }: MermaidBlockProps) {
  const reactId = useId();
  const idPrefix = useMemo(() => `mmd-${reactId.replace(/[^a-zA-Z0-9_-]/g, '')}`, [reactId]);
  const [view, setView] = useState<'diagram' | 'code'>('diagram');
  const [expanded, setExpanded] = useState(false);
  const [copied, setCopied] = useState(false);

  const { rawSvg, error } = useMemo(() => {
    try {
      return { rawSvg: renderMermaidSVG(content, RENDER_OPTIONS), error: null };
    } catch (err) {
      return {
        rawSvg: null,
        error: err instanceof Error ? err.message : 'Unable to render diagram',
      };
    }
  }, [content]);

  const inlineSvg = useMemo(
    () => (rawSvg ? sanitizeSvg(rawSvg, idPrefix, true) : null),
    [rawSvg, idPrefix],
  );

  const modalSvg = useMemo(
    () => (expanded && rawSvg ? sanitizeSvg(rawSvg, `${idPrefix}-modal`, false) : null),
    [expanded, rawSvg, idPrefix],
  );

  const canRenderDiagram = inlineSvg !== null;
  const showDiagram = canRenderDiagram && view === 'diagram';

  const handleCopy = () => {
    const done = () => {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    };
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(content).then(done).catch(() => {});
      return;
    }
    const ta = document.createElement('textarea');
    ta.value = content;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
    done();
  };

  return (
    <>
      <div className="overflow-hidden rounded-lg border border-border bg-card">
        <div className="flex items-center justify-between gap-2 border-b border-border px-3 py-1 font-mono text-[10px] text-muted-foreground">
          <div className="flex items-center gap-2">
            <span>mermaid</span>
            {!canRenderDiagram && error && (
              <span
                title={error}
                className="rounded bg-muted px-1.5 py-0.5 font-sans text-[10px] text-muted-foreground"
              >
                source view
              </span>
            )}
          </div>
          <div className="flex items-center gap-1">
            {canRenderDiagram && (
              <>
                <div className="mr-1 inline-flex items-center rounded bg-muted/60 p-0.5">
                  <button
                    type="button"
                    onClick={() => setView('diagram')}
                    aria-pressed={showDiagram}
                    title="Diagram view"
                    className={`inline-flex cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[10px] transition-colors ${
                      showDiagram
                        ? 'bg-background text-foreground shadow-xs'
                        : 'text-muted-foreground hover:text-foreground'
                    }`}
                  >
                    <Workflow className="size-3" />
                    <span>Diagram</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => setView('code')}
                    aria-pressed={!showDiagram}
                    title="Source code"
                    className={`inline-flex cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[10px] transition-colors ${
                      !showDiagram
                        ? 'bg-background text-foreground shadow-xs'
                        : 'text-muted-foreground hover:text-foreground'
                    }`}
                  >
                    <Code2 className="size-3" />
                    <span>Code</span>
                  </button>
                </div>
                {showDiagram && (
                  <button
                    type="button"
                    onClick={() => setExpanded(true)}
                    aria-label="Expand diagram"
                    title="Expand diagram"
                    className="inline-flex cursor-pointer items-center rounded px-1.5 py-0.5 text-[10px] text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                  >
                    <Maximize2 className="size-3" />
                  </button>
                )}
              </>
            )}
            <button
              type="button"
              onClick={handleCopy}
              aria-label="Copy mermaid source"
              title={copied ? 'Copied' : 'Copy'}
              className="inline-flex cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[10px] text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
            >
              {copied ? <Check className="size-3 text-emerald-500" /> : <Copy className="size-3" />}
              <span>{copied ? 'Copied' : 'Copy'}</span>
            </button>
          </div>
        </div>

        {showDiagram ? (
          <div className="overflow-x-auto p-4">
            <div
              className="flex min-w-0 justify-center select-none"
              dangerouslySetInnerHTML={{ __html: inlineSvg }}
            />
          </div>
        ) : (
          <pre className="overflow-x-auto p-3 font-mono text-[12px] leading-5 text-foreground/90">
            <code>{content}</code>
          </pre>
        )}
      </div>

      {expanded && modalSvg && (
        <Dialog
          title="Mermaid Diagram"
          onClose={() => setExpanded(false)}
          className="max-w-5xl"
        >
          <div className="max-h-[80vh] overflow-auto bg-card p-6">
            <div
              className="flex min-w-fit justify-center select-none"
              dangerouslySetInnerHTML={{ __html: modalSvg }}
            />
          </div>
        </Dialog>
      )}
    </>
  );
}
