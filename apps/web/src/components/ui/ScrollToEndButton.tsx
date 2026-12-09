import { useEffect, useState, type RefObject } from "react";
import { ArrowDown } from "lucide-react";

/**
 * A round button with a down arrow at the bottom of a long scrolling list, as
 * a message box sits under it: it shows when the end of the list is out of
 * view, and a click scrolls to the end. Put it as the last child of the
 * scrolling element; it takes no height.
 */
export function ScrollToEndButton({ scrollRef }: { scrollRef: RefObject<HTMLElement | null> }) {
  const [show, setShow] = useState(false);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const update = () => setShow(el.scrollHeight - el.scrollTop - el.clientHeight > 240);
    update();
    el.addEventListener("scroll", update, { passive: true });
    // The list grows when entries arrive; its children change their size.
    const observer = new ResizeObserver(update);
    observer.observe(el);
    for (const child of Array.from(el.children)) observer.observe(child);
    return () => {
      el.removeEventListener("scroll", update);
      observer.disconnect();
    };
  }, [scrollRef]);

  if (!show) return null;
  return (
    <div className="pointer-events-none sticky bottom-3 z-10 flex h-0 justify-center">
      <button
        type="button"
        aria-label="Scroll to the end"
        title="Scroll to the end"
        onClick={() => {
          const el = scrollRef.current;
          el?.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
        }}
        className="pointer-events-auto flex h-8 w-8 -translate-y-full items-center justify-center rounded-full border border-[var(--color-border)] bg-[var(--color-surface)]/90 text-[var(--color-muted)] shadow-[var(--shadow-md)] backdrop-blur transition-colors hover:text-[var(--color-fg)] focus-ring"
      >
        <ArrowDown size={15} />
      </button>
    </div>
  );
}
