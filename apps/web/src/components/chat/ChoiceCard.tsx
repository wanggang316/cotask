import { useState } from "react";
import { Check, Square, CheckSquare } from "lucide-react";
import type { QuestionAnswerInput, StructuredQuestion } from "@cotask/core";
import { Button } from "@/components/ui/Button";
import { cn } from "@/lib/cn";

/**
 * A question of the agent with options, as a card in the conversation: the
 * question on top, each option as a row. While the agent waits, a click
 * answers; once answered, the chosen row has a check and the card says so.
 */
export function ChoiceCard({
  title,
  options,
  recommended,
  chosen,
  enabled,
  onChoose,
  error,
}: {
  title: string;
  options: string[];
  recommended: number;
  chosen: number | undefined;
  enabled: boolean;
  onChoose: (option: string) => void;
  error?: string;
}) {
  const answered = chosen !== undefined;
  return (
    <section
      aria-label="Decision"
      className="max-w-[560px] rounded-[18px] border border-[var(--color-hairline)] bg-[var(--color-elevated)]/40 p-1.5"
    >
      <h3 className="px-2.5 pb-1.5 pt-1.5 text-[12.5px] font-normal text-[var(--color-muted)]">{title}</h3>
      <div className="flex flex-col gap-1">
        {options.map((o, i) => (
          <button
            key={i}
            type="button"
            disabled={!enabled || answered}
            onClick={() => onChoose(o)}
            aria-pressed={chosen === i}
            className={cn(
              "flex w-full items-center gap-3 rounded-[12px] px-3 py-2.5 text-left transition-colors focus-ring",
              chosen === i
                ? "bg-[var(--color-elevated)]"
                : answered
                  ? "opacity-60"
                  : "bg-[var(--color-bg)] hover:bg-[var(--color-elevated)]",
              "disabled:cursor-default",
            )}
          >
            <span className="min-w-0 flex-1">
              <span className="block text-[13px] font-semibold text-[var(--color-fg-strong)]">{o}</span>
              {i === recommended && <span className="block text-[12px] text-[var(--color-faint)]">Recommended</span>}
            </span>
            {chosen === i && <Check size={16} className="shrink-0 text-[var(--color-fg-strong)]" />}
          </button>
        ))}
      </div>
      {answered && <p className="px-2.5 pb-1 pt-1.5 text-[12px] text-[var(--color-faint)]">Selected</p>}
      {error && <p className="px-2.5 pb-1 pt-1.5 text-[12px] text-[var(--color-danger-fg)]">{error}</p>}
    </section>
  );
}

/**
 * Structured multi-question decision card supporting single-select, multi-select,
 * recommended option hints, and per-question answer persistence.
 */
export function StructuredAskCard({
  title,
  questions,
  enabled,
  submitting = false,
  onSubmit,
  error,
}: {
  title: string;
  questions: StructuredQuestion[];
  enabled: boolean;
  submitting?: boolean;
  onSubmit: (answers: QuestionAnswerInput[]) => void;
  error?: string;
}) {
  const [draft, setDraft] = useState<Record<string, string[]>>({});
  const [custom, setCustom] = useState<Record<string, string>>({});

  function toggle(q: StructuredQuestion, opt: string) {
    if (!enabled || submitting || q.answer.length > 0) return;
    if (!q.multi && questions.length === 1) {
      onSubmit([{ questionId: q.id, values: [opt] }]);
      return;
    }
    setDraft((prev) => {
      const cur = prev[q.id] ?? [];
      if (q.multi) {
        return {
          ...prev,
          [q.id]: cur.includes(opt) ? cur.filter((x) => x !== opt) : [...cur, opt],
        };
      }
      return { ...prev, [q.id]: [opt] };
    });
  }

  function handleSubmit() {
    const out: QuestionAnswerInput[] = [];
    for (const q of questions) {
      if (q.answer.length > 0) continue;
      const picked = [...(draft[q.id] ?? [])];
      const extra = (custom[q.id] ?? "").trim();
      if (extra) picked.push(extra);
      if (picked.length > 0) {
        out.push({ questionId: q.id, values: picked });
      }
    }
    if (out.length > 0) onSubmit(out);
  }

  const allAnswered = questions.every((q) => q.answer.length > 0);
  const needsExplicitSubmit =
    !allAnswered && (questions.length > 1 || questions.some((q) => q.multi || q.options.length === 0));
  const hasDraft = questions.some(
    (q) => q.answer.length === 0 && ((draft[q.id]?.length ?? 0) > 0 || (custom[q.id] ?? "").trim().length > 0),
  );

  return (
    <section
      aria-label="Structured decision"
      className="max-w-[560px] rounded-[18px] border border-[var(--color-hairline)] bg-[var(--color-elevated)]/40 p-2.5"
    >
      <h3 className="pb-2 text-[12.5px] font-medium text-[var(--color-muted)]">{title}</h3>
      <div className="flex flex-col gap-3">
        {questions.map((q) => {
          const answered = q.answer.length > 0;
          const selected = answered ? q.answer : (draft[q.id] ?? []);
          return (
            <div key={q.id} className="flex flex-col gap-1.5">
              {q.question && (
                <p className="text-[13px] font-medium text-[var(--color-fg-strong)]">
                  {q.question}
                  {q.multi && (
                    <span className="ml-1.5 text-[11px] font-normal text-[var(--color-faint)]">
                      (select one or more)
                    </span>
                  )}
                </p>
              )}
              <div className="flex flex-col gap-1">
                {q.options.map((opt, idx) => {
                  const isSelected = selected.includes(opt);
                  return (
                    <button
                      key={idx}
                      type="button"
                      disabled={!enabled || submitting || answered}
                      onClick={() => toggle(q, opt)}
                      aria-pressed={isSelected}
                      className={cn(
                        "flex w-full items-center gap-2.5 rounded-[12px] px-3 py-2 text-left transition-colors focus-ring",
                        isSelected
                          ? "bg-[var(--color-elevated)] ring-1 ring-[var(--color-accent)]/50"
                          : answered
                            ? "opacity-60"
                            : "bg-[var(--color-bg)] hover:bg-[var(--color-elevated)]",
                        "disabled:cursor-default",
                      )}
                    >
                      {q.multi && (
                        <span className="shrink-0 text-[var(--color-muted)]">
                          {isSelected ? <CheckSquare size={15} /> : <Square size={15} />}
                        </span>
                      )}
                      <span className="min-w-0 flex-1">
                        <span className="block text-[13px] font-semibold text-[var(--color-fg-strong)]">{opt}</span>
                        {idx === q.recommended && (
                          <span className="block text-[11.5px] text-[var(--color-faint)]">Recommended</span>
                        )}
                      </span>
                      {!q.multi && isSelected && <Check size={15} className="shrink-0 text-[var(--color-fg-strong)]" />}
                    </button>
                  );
                })}
              </div>
              {!answered && enabled && q.options.length === 0 && (
                <input
                  type="text"
                  value={custom[q.id] ?? ""}
                  onChange={(e) => setCustom((prev) => ({ ...prev, [q.id]: e.target.value }))}
                  placeholder="Type your answer…"
                  className="h-8 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2.5 text-[12.5px] text-[var(--color-fg)] focus-ring"
                />
              )}
              {answered && (
                <p className="text-[11.5px] text-[var(--color-faint)]">Answered: {q.answer.join(", ")}</p>
              )}
            </div>
          );
        })}
      </div>
      {needsExplicitSubmit && enabled && (
        <div className="mt-3 flex justify-end">
          <Button size="sm" variant="primary" disabled={!hasDraft || submitting} onClick={handleSubmit}>
            {submitting ? "Sending…" : "Submit answers"}
          </Button>
        </div>
      )}
      {error && <p className="pt-1.5 text-[12px] text-[var(--color-danger-fg)]">{error}</p>}
    </section>
  );
}
