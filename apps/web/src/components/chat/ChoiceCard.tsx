import { Check } from "lucide-react";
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
