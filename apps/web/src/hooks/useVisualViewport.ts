import { useEffect, useState } from "react";

export interface VisualViewportBox {
  height: number;
  offsetTop: number;
}

function read(): VisualViewportBox | null {
  const vv = window.visualViewport;
  return vv ? { height: Math.round(vv.height), offsetTop: Math.round(vv.offsetTop) } : null;
}

/**
 * The part of the page that the person can see. On iOS the on-screen
 * keyboard does not make the layout viewport (and `dvh`) smaller: it only
 * makes the visual viewport smaller and scrolls it. A fixed panel that uses
 * this box stays above the keyboard.
 */
export function useVisualViewport(): VisualViewportBox | null {
  const [box, setBox] = useState(read);
  useEffect(() => {
    const vv = window.visualViewport;
    if (!vv) return;
    const update = () =>
      setBox((prev) => {
        const next = read();
        return next && prev && next.height === prev.height && next.offsetTop === prev.offsetTop ? prev : next;
      });
    vv.addEventListener("resize", update);
    vv.addEventListener("scroll", update);
    return () => {
      vv.removeEventListener("resize", update);
      vv.removeEventListener("scroll", update);
    };
  }, []);
  return box;
}
