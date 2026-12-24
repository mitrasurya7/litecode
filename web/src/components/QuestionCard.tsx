import { useMemo, useState } from 'react';
import { SendHorizontal } from 'lucide-react';
import { cn } from '../lib/utils';
import { Button } from './ui/button';

export interface ParsedQuestionOption {
  index: number;
  label: string;
  recommended: boolean;
}

export interface ParsedQuestion {
  prompt: string;
  options: ParsedQuestionOption[];
}

const OPTION_RE = /^\s*(?:[-*]\s*)?\[(\d+)\]\s+(.+?)\s*$/;
const RECOMMENDED_RE = /^\(recommended\)\s*/i;

/**
 * Extracts structured `[1] ...`, `[2] ...` question blocks from assistant text
 * (e.g. ask_question fallbacks). Requires at least 2 contiguous options starting at [1].
 */
export function parseQuestions(text: string): ParsedQuestion[] {
  const lines = text.split(/\r?\n/);
  const questions: ParsedQuestion[] = [];

  let i = 0;
  while (i < lines.length) {
    const m = lines[i].match(OPTION_RE);
    if (!m || Number(m[1]) !== 1) {
      i++;
      continue;
    }

    const opts: ParsedQuestionOption[] = [];
    let j = i;
    while (j < lines.length) {
      const om = lines[j].match(OPTION_RE);
      if (!om) break;
      const raw = om[2].trim();
      const recommended = RECOMMENDED_RE.test(raw);
      opts.push({
        index: Number(om[1]),
        label: raw.replace(RECOMMENDED_RE, '').trim(),
        recommended,
      });
      j++;
    }

    if (opts.length >= 2) {
      let prompt = '';
      for (let k = i - 1; k >= 0; k--) {
        const trimmed = lines[k].trim();
        if (trimmed) {
          prompt = trimmed.replace(/^#+\s*/, '').replace(/\*\*/g, '');
          break;
        }
      }
      questions.push({ prompt: prompt || 'Select an option', options: opts });
      i = j;
    } else {
      i++;
    }
  }

  return questions;
}

interface QuestionCardProps {
  questions: ParsedQuestion[];
  disabled?: boolean;
  onSubmit: (answerText: string) => void;
}

export function QuestionCard({ questions, disabled = false, onSubmit }: QuestionCardProps) {
  const defaults = useMemo(() => {
    const map: Record<number, number> = {};
    questions.forEach((q, qi) => {
      const rec = q.options.find((o) => o.recommended) ?? q.options[0];
      if (rec) map[qi] = rec.index;
    });
    return map;
  }, [questions]);

  const [selected, setSelected] = useState<Record<number, number>>(defaults);
  const [submitted, setSubmitted] = useState(false);

  if (questions.length === 0 || submitted) return null;

  function handleSubmit() {
    const lines = questions.map((q, qi) => {
      const chosenIdx = selected[qi] ?? q.options[0]?.index;
      const opt = q.options.find((o) => o.index === chosenIdx) ?? q.options[0];
      if (questions.length === 1) {
        return `[${opt.index}] ${opt.label}`;
      }
      return `${qi + 1}. ${q.prompt} -> [${opt.index}] ${opt.label}`;
    });
    setSubmitted(true);
    onSubmit(lines.join('\n'));
  }

  return (
    <div className="mt-2 rounded-xl border border-border/80 bg-secondary/20 p-3.5">
      <div className="flex flex-col gap-4">
        {questions.map((q, qi) => {
          const activeIdx = selected[qi];
          return (
            <div key={`${qi}-${q.prompt}`} className="flex flex-col gap-2">
              <div className="text-[12.5px] font-medium text-foreground">{q.prompt}</div>
              <div className="flex flex-col gap-1.5" role="radiogroup" aria-label={q.prompt}>
                {q.options.map((opt) => {
                  const active = activeIdx === opt.index;
                  return (
                    <button
                      key={opt.index}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      disabled={disabled}
                      onClick={() => setSelected((prev) => ({ ...prev, [qi]: opt.index }))}
                      className={cn(
                        'flex w-full cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2 text-left text-xs transition-colors',
                        active
                          ? 'border-primary/50 bg-accent text-foreground'
                          : 'border-border/70 bg-background/40 text-muted-foreground hover:border-border hover:bg-accent/50 hover:text-foreground',
                      )}
                    >
                      <span
                        className={cn(
                          'mt-0.5 flex size-3.5 shrink-0 items-center justify-center rounded-full border',
                          active ? 'border-primary' : 'border-muted-foreground/50',
                        )}
                      >
                        {active && <span className="size-1.5 rounded-full bg-primary" />}
                      </span>
                      <span className="min-w-0 flex-1 leading-relaxed">
                        <span className="mr-1.5 font-mono text-[11px] text-muted-foreground">
                          [{opt.index}]
                        </span>
                        <span>{opt.label}</span>
                        {opt.recommended && (
                          <span className="ml-2 inline-flex items-center rounded bg-primary/15 px-1.5 py-0.5 text-[10px] font-medium text-primary">
                            Recommended
                          </span>
                        )}
                      </span>
                    </button>
                  );
                })}
              </div>
            </div>
          );
        })}
      </div>
      <div className="mt-3 flex justify-end">
        <Button size="sm" disabled={disabled} onClick={handleSubmit}>
          <SendHorizontal className="size-3.5" />
          Submit
        </Button>
      </div>
    </div>
  );
}
