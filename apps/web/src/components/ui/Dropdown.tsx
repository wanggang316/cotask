import { useEffect, useRef, useState, type ReactNode } from "react";
import { Check } from "lucide-react";
import { cn } from "@/lib/cn";

interface DropdownProps {
  /** A function gets the open state, for example to set `aria-expanded`. */
  trigger: ReactNode | ((open: boolean) => ReactNode);
  children: (close: () => void) => ReactNode;
  align?: "left" | "right";
  /** "top" opens the panel above the trigger, for a trigger at the bottom of the screen. */
  side?: "bottom" | "top";
  role?: "menu";
  className?: string;
  contentClassName?: string;
}

export function Dropdown({
  trigger,
  children,
  align = "left",
  side = "bottom",
  role,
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
      <div onClick={() => setOpen((v) => !v)}>
        {typeof trigger === "function" ? trigger(open) : trigger}
      </div>
      {open && (
        <div
          role={role}
          className={cn(
            "absolute z-40 min-w-[210px] animate-pop overflow-hidden rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-overlay)] p-1 [box-shadow:inset_0_1px_0_0_#ffffff10,var(--shadow-pop)]",
            side === "top" ? "bottom-full mb-1.5 origin-bottom" : "mt-1.5 origin-top",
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
  role?: "menuitem";
  children: ReactNode;
  className?: string;
}

export function DropdownItem({
  onClick,
  selected,
  role,
  children,
  className,
}: DropdownItemProps) {
  return (
    <button
      type="button"
      role={role}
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
