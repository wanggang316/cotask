import { Check, Circle } from "lucide-react";
import { cn } from "@/lib/cn";

export interface SetupStep {
  label: string;
  hint: string;
  done: boolean;
  /** A step that is useful but not necessary for agents to work. */
  optional?: boolean;
}

/**
 * What is left before agents can work on the issues of a project. It hides
 * itself when every necessary step is done.
 */
export function SetupChecklist({ steps }: { steps: SetupStep[] }) {
  if (steps.every((s) => s.done || s.optional)) return null;
  return (
    <section
      aria-label="Setup"
      className="panel-raised rounded-[var(--radius-xl)] border border-[var(--color-border)] p-4"
    >
      <h2 className="text-[13px] font-semibold text-[var(--color-fg-strong)]">
        Before agents can work on this project
      </h2>
      <ol className="mt-2.5 flex flex-col gap-2">
        {steps.map((step) => (
          <li key={step.label} className="flex items-start gap-2.5 text-[12.5px]">
            <span
              className={cn(
                "mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full",
                step.done
                  ? "bg-[var(--color-status-done)] text-[var(--color-bg)]"
                  : "text-[var(--color-faint)]",
              )}
            >
              {step.done ? <Check size={11} strokeWidth={3.5} /> : <Circle size={14} />}
            </span>
            <span>
              <span
                className={
                  step.done ? "text-[var(--color-muted)] line-through" : "text-[var(--color-fg)]"
                }
              >
                {step.label}
              </span>
              {step.optional && !step.done && (
                <span className="ml-1.5 text-[11px] text-[var(--color-faint)]">optional</span>
              )}
              {!step.done && (
                <span className="block text-[12px] leading-relaxed text-[var(--color-faint)]">
                  {step.hint}
                </span>
              )}
            </span>
          </li>
        ))}
      </ol>
    </section>
  );
}
