import { useRef, type KeyboardEvent, type PointerEvent } from "react";
import type { ResizableWidth } from "@/hooks/useResizableWidth";
import { cn } from "@/lib/cn";

const KEY_STEP = 16;

/**
 * A vertical handle on one edge of a panel. A drag or the arrow keys change
 * the width of the panel; a double click resets it. `edge` is the side of the
 * panel that the handle is on: a drag away from the panel makes it wider.
 */
export function ResizeHandle({
  label,
  edge,
  resizable,
}: {
  label: string;
  edge: "left" | "right";
  resizable: ResizableWidth;
}) {
  const { width, min, max, setWidth, reset } = resizable;
  const start = useRef<{ x: number; width: number } | null>(null);
  const sign = edge === "right" ? 1 : -1;

  function onPointerDown(e: PointerEvent<HTMLDivElement>) {
    if (e.button !== 0) return;
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
    start.current = { x: e.clientX, width };
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
  }

  function onPointerMove(e: PointerEvent<HTMLDivElement>) {
    if (!start.current) return;
    setWidth(start.current.width + sign * (e.clientX - start.current.x));
  }

  function onPointerUp(e: PointerEvent<HTMLDivElement>) {
    if (!start.current) return;
    start.current = null;
    e.currentTarget.releasePointerCapture(e.pointerId);
    document.body.style.cursor = "";
    document.body.style.userSelect = "";
  }

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    const step = e.shiftKey ? KEY_STEP * 4 : KEY_STEP;
    const moves: Record<string, number> = {
      ArrowRight: width + sign * step,
      ArrowLeft: width - sign * step,
      Home: min,
      End: max,
    };
    if (!(e.key in moves)) return;
    e.preventDefault();
    setWidth(moves[e.key]);
  }

  return (
    <div
      role="separator"
      aria-label={label}
      aria-orientation="vertical"
      aria-valuenow={width}
      aria-valuemin={min}
      aria-valuemax={max}
      tabIndex={0}
      title="Drag to resize. Double-click to reset."
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      onDoubleClick={reset}
      onKeyDown={onKeyDown}
      className={cn(
        "group absolute inset-y-0 z-20 hidden w-2 cursor-col-resize touch-none outline-none md:block",
        edge === "right" ? "-right-1" : "-left-1",
      )}
    >
      <span className="pointer-events-none absolute inset-y-0 left-1/2 w-[2px] -translate-x-1/2 bg-transparent transition-colors group-hover:bg-[var(--color-accent)] group-focus-visible:bg-[var(--color-accent)] group-active:bg-[var(--color-accent)]" />
    </div>
  );
}
