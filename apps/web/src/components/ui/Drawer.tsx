import { useEffect, type ReactNode } from "react";
import { X } from "lucide-react";
import { cn } from "@/lib/cn";

interface DrawerProps {
  open: boolean;
  onClose: () => void;
  title?: ReactNode;
  children: ReactNode;
  /** Max-width tailwind class, e.g. "max-w-xl". */
  width?: string;
  footer?: ReactNode;
  /** The accessible name of the panel, when the title is not text. */
  label?: string;
}

/**
 * A panel that floats in from the right edge over the page, with the same
 * props as Modal: a title with a close button, a scrolling body, and a
 * footer. A click outside the panel or Escape closes it.
 */
export function Drawer({ open, onClose, title, children, width = "max-w-xl", footer, label }: DrawerProps) {
  useEffect(() => {
    if (!open) return;
    function onKey(e: KeyboardEvent) {
      if (e.key === "Escape") onClose();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <div className="fixed inset-0 z-50 flex justify-end">
      <div className="fixed inset-0 animate-fade bg-black/25" onClick={onClose} aria-hidden />
      <div
        role="dialog"
        aria-modal="true"
        aria-label={label ?? (typeof title === "string" ? title : undefined)}
        className={cn(
          "relative flex h-full w-full animate-drawer flex-col border-l border-[var(--color-line-strong)] bg-[var(--color-surface)] shadow-[var(--shadow-lg)]",
          width,
        )}
      >
        {title !== undefined && (
          <div className="flex shrink-0 items-center justify-between gap-3 border-b border-[var(--color-hairline)] px-5 py-3.5">
            <div className="min-w-0 truncate text-[14px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
              {title}
            </div>
            <button
              onClick={onClose}
              className="-mr-1 rounded-[var(--radius-sm)] p-1 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
              aria-label="Close"
            >
              <X size={15} />
            </button>
          </div>
        )}
        <div className="min-h-0 flex-1 overflow-y-auto px-4 py-4 sm:px-5">{children}</div>
        {footer && (
          <div className="flex shrink-0 items-center justify-end gap-2 border-t border-[var(--color-hairline)] px-5 py-3.5">
            {footer}
          </div>
        )}
      </div>
    </div>
  );
}
