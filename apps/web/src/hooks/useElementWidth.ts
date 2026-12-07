import { useEffect, useLayoutEffect, useState, type RefObject } from "react";

/** The width of the window. It changes when the window is resized. */
export function useWindowWidth(): number {
  const [width, setWidth] = useState(() => window.innerWidth);
  useEffect(() => {
    const update = () => setWidth(window.innerWidth);
    window.addEventListener("resize", update);
    return () => window.removeEventListener("resize", update);
  }, []);
  return width;
}

/**
 * The content width of the parent of an element, or null when `enabled` is
 * false. It changes with the window and with the panels next to the parent.
 */
export function useParentWidth(ref: RefObject<HTMLElement | null>, enabled: boolean): number | null {
  const [width, setWidth] = useState<number | null>(null);
  // A layout effect measures before the first paint, so the width does not jump.
  useLayoutEffect(() => {
    const parent = ref.current?.parentElement;
    if (!enabled || !parent) {
      setWidth(null);
      return;
    }
    const update = () => setWidth(Math.round(parent.clientWidth));
    update();
    const observer = new ResizeObserver(update);
    observer.observe(parent);
    return () => observer.disconnect();
  }, [ref, enabled]);
  return width;
}
