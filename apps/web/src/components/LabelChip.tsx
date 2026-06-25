import type { Label } from "@cotask/core";
import { cn } from "@/lib/cn";

export function LabelChip({
  label,
  className,
}: {
  label: Label;
  className?: string;
}) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-full border border-[var(--color-border)] px-1.5 py-0.5 text-[11px] text-[var(--color-muted)]",
        className,
      )}
    >
      <span
        className="h-2 w-2 shrink-0 rounded-full"
        style={{ backgroundColor: label.color || "#8a8f98" }}
      />
      <span className="max-w-[110px] truncate">{label.name}</span>
    </span>
  );
}
