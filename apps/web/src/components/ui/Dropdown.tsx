import { useEffect, useRef, useState, type ReactNode } from "react";
import { Check } from "lucide-react";
import { cn } from "@/lib/cn";

interface DropdownProps {
  trigger: ReactNode;
  children: (close: () => void) => ReactNode;
  align?: "left" | "right";
  className?: string;
  contentClassName?: string;
}

export function Dropdown({
  trigger,
  children,
  align = "left",
  className,
  contentClassName,
}: DropdownProps) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    function onDoc(e: MouseEvent) {
      if (ref.current && !ref.current.contains(e.target as Node)) {
        setOpen(false);
      }
    }
    function onKey(e: KeyboardEvent) {
      if (e.key === "Escape") setOpen(false);
    }
    document.addEventListener("mousedown", onDoc);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDoc);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  return (
    <div ref={ref} className={cn("relative", className)}>
      <div onClick={() => setOpen((v) => !v)}>{trigger}</div>
      {open && (
        <div
          className={cn(
            "absolute z-40 mt-1.5 min-w-[210px] origin-top animate-pop overflow-hidden rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-overlay)] p-1 shadow-[var(--shadow-pop)] [box-shadow:inset_0_1px_0_0_#ffffff10,var(--shadow-pop)]",
            align === "right" ? "right-0" : "left-0",
            contentClassName,
          )}
        >
          {children(() => setOpen(false))}
        </div>
      )}
    </div>
  );
}

interface DropdownItemProps {
  onClick?: () => void;
  selected?: boolean;
  children: ReactNode;
  className?: string;
}

export function DropdownItem({
  onClick,
  selected,
  children,
  className,
}: DropdownItemProps) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "flex w-full items-center gap-2 rounded-[var(--radius-sm)] px-2 py-1.5 text-left text-[13px] transition-colors",
        selected
          ? "bg-[color-mix(in_srgb,var(--color-accent)_15%,transparent)] text-[var(--color-fg-strong)]"
          : "text-[var(--color-fg)] hover:bg-[var(--color-elevated)]",
        className,
      )}
    >
      <span className="flex-1 truncate">{children}</span>
      {selected && (
        <Check size={14} className="shrink-0 text-[var(--color-accent)]" />
      )}
    </button>
  );
}
