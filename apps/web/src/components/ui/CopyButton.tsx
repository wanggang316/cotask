import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { cn } from "@/lib/cn";

/**
 * Copies `value` to the clipboard and briefly flips to a confirmation state.
 * Used for daemon commands, webhook URLs and other copy-paste affordances.
 */
export function CopyButton({
  value,
  label,
  className,
}: {
  value: string;
  label?: string;
  className?: string;
}) {
  const [copied, setCopied] = useState(false);

  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
    } catch {
      /* clipboard may be unavailable (insecure context); ignore */
    }
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1400);
  }

  return (
    <button
      type="button"
      onClick={copy}
      className={cn(
        "inline-flex h-7 items-center gap-1.5 rounded-[var(--radius-md)] border border-[var(--color-border)] px-2 text-[12px] text-[var(--color-muted)] transition-colors hover:border-[var(--color-line-strong)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring",
        className,
      )}
      aria-label={label ?? "Copy"}
    >
      {copied ? (
        <Check size={13} className="text-[var(--color-status-done)]" />
      ) : (
        <Copy size={13} />
      )}
      {label ?? (copied ? "Copied" : "Copy")}
    </button>
  );
}
