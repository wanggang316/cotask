import { useEffect, type HTMLAttributes, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { X } from "lucide-react";
import { cn } from "@/lib/cn";

interface ModalProps {
  open: boolean;
  onClose: () => void;
  title?: ReactNode;
  children: ReactNode;
  /** Max-width tailwind class, e.g. "max-w-lg". */
  width?: string;
  footer?: ReactNode;
  /** Handlers on the whole dialog, so that a file dropped on the header or the footer is not lost. */
  fileHandlers?: Pick<HTMLAttributes<HTMLDivElement>, "onPaste" | "onDragOver" | "onDrop">;
}

export function Modal({
  open,
  onClose,
  title,
  children,
  width = "max-w-xl",
  footer,
  fileHandlers,
}: ModalProps) {
  useEffect(() => {
    if (!open) return;
    function onKey(e: KeyboardEvent) {
      if (e.key === "Escape") onClose();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  if (!open) return null;

  // On the body, so that a modal opened inside another dialog (such as an
  // agent in Settings) covers the screen and not only that dialog.
  return createPortal(
    <div className="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto p-2 pt-3 sm:p-4 sm:pt-[10vh]">
      <div
        className="fixed inset-0 animate-fade bg-black/55 backdrop-blur-[3px]"
        onClick={onClose}
        aria-hidden
      />
      <div
        role="dialog"
        aria-modal="true"
        {...fileHandlers}
        className={cn(
          "panel-raised relative w-full animate-scale-in rounded-[var(--radius-xl)] border border-[var(--color-border)] shadow-[var(--shadow-lg)]",
          width,
        )}
      >
        {title !== undefined && (
          <div className="flex items-center justify-between border-b border-[var(--color-hairline)] px-5 py-3.5">
            <div className="text-[14px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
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
        <div className="px-4 py-4 sm:px-5">{children}</div>
        {footer && (
          <div className="flex items-center justify-end gap-2 border-t border-[var(--color-hairline)] px-5 py-3.5">
            {footer}
          </div>
        )}
      </div>
    </div>,
    document.body,
  );
}
