import { useCallback, useLayoutEffect, useRef, useState } from "react";

/** The class that fades the end of a scroll area while more content is below. */
export const SCROLL_FADE = "[mask-image:linear-gradient(to_bottom,black_calc(100%-1.25rem),transparent)]";

/**
 * Whether a scroll area has more content below its visible part. Give `ref`
 * and `onScroll` to the area, and add `SCROLL_FADE` to it while `more` is
 * true.
 */
export function useScrollFade<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [more, setMore] = useState(false);
  const onScroll = useCallback(() => {
    const el = ref.current;
    if (el) setMore(el.scrollTop + el.clientHeight < el.scrollHeight - 1);
  }, []);
  // The content can change with no change of the size of the area, so measure
  // after each render too. React ignores a state that does not change.
  useLayoutEffect(onScroll);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const observer = new ResizeObserver(onScroll);
    observer.observe(el);
    return () => observer.disconnect();
  }, [onScroll]);
  return { ref, more, onScroll };
}
