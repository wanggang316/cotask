import type { Label } from "@cotask/core";
import { cn } from "@/lib/cn";

export function LabelChip({
  label,
  className,
}: {
  label: Label;
  className?: string;
}) {
  const color = label.color || "#8a92a3";
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 rounded-full border px-1.5 py-0.5 text-[11px] font-medium text-[var(--color-muted)]",
        className,
      )}
      style={{
        borderColor: `color-mix(in srgb, ${color} 34%, transparent)`,
        backgroundColor: `color-mix(in srgb, ${color} 10%, transparent)`,
      }}
    >
      <span
        className="h-[6px] w-[6px] shrink-0 rounded-full"
        style={{ backgroundColor: color, boxShadow: `0 0 5px ${color}99` }}
      />
      <span className="max-w-[120px] truncate">{label.name}</span>
    </span>
  );
}
