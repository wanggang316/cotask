import { useEffect, useState, type ReactNode } from "react";
import { PanelRightClose, PanelRightOpen, X } from "lucide-react";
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
 * props as Modal: a title with a collapse and a close button, a scrolling
 * body, and a footer. Escape closes it. Collapsed, it leaves a tab on the
 * right edge that opens it again, and what was typed in it stays.
 */
export function Drawer({ open, onClose, title, children, width = "max-w-xl", footer, label }: DrawerProps) {
  const [collapsed, setCollapsed] = useState(false);
  const name = label ?? (typeof title === "string" ? title : undefined);

  useEffect(() => {
    if (!open || collapsed) return;
    function onKey(e: KeyboardEvent) {
      if (e.key === "Escape") onClose();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, collapsed, onClose]);

  if (!open) return null;
  if (collapsed) return <DrawerTab label={name ?? "Details"} onOpen={() => setCollapsed(false)} />;

  return (
    <div className="pointer-events-none fixed inset-0 z-50 flex justify-end">
      <div
        role="dialog"
        aria-label={name}
        className={cn(
          "pointer-events-auto relative flex h-full w-full animate-drawer flex-col border-l border-[var(--color-line-strong)] bg-[var(--color-surface)] shadow-[var(--shadow-lg)]",
          width,
        )}
      >
        <div className="flex shrink-0 items-center justify-between gap-3 border-b border-[var(--color-hairline)] px-5 py-3.5">
          <div className="min-w-0 truncate text-[14px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
            {title}
          </div>
          <div className="-mr-1 flex items-center gap-0.5">
            <DrawerButton label="Collapse" onClick={() => setCollapsed(true)}>
              <PanelRightClose size={15} />
            </DrawerButton>
            <DrawerButton label="Close" onClick={onClose}>
              <X size={15} />
            </DrawerButton>
          </div>
        </div>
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

export function DrawerButton({
  label,
  onClick,
  children,
}: {
  label: string;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="rounded-[var(--radius-sm)] p-1.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
      aria-label={label}
      title={label}
    >
      {children}
    </button>
  );
}

/** The tab of a collapsed drawer, on the right edge of the window. */
export function DrawerTab({ label, onOpen }: { label: string; onOpen: () => void }) {
  return (
    <button
      type="button"
      onClick={onOpen}
      aria-label={`Expand ${label}`}
      title={`Expand ${label}`}
      className="fixed right-0 top-1/2 z-40 flex max-w-[200px] -translate-y-1/2 animate-drawer items-center gap-1.5 rounded-l-[var(--radius-md)] border border-r-0 border-[var(--color-line-strong)] bg-[var(--color-surface)] py-2 pl-2.5 pr-2 text-[12px] font-medium text-[var(--color-fg)] shadow-[var(--shadow-lg)] transition-colors hover:bg-[var(--color-elevated)] focus-ring"
    >
      <PanelRightOpen size={14} className="shrink-0 text-[var(--color-muted)]" />
      <span className="truncate">{label}</span>
    </button>
  );
}
