import { useCallback, useState } from "react";

export interface WidthLimits {
  /** The localStorage key that keeps the width across reloads. */
  storageKey: string;
  initial: number;
  min: number;
  max: number;
}

export interface ResizableWidth extends WidthLimits {
  width: number;
  /** Sets the width, clamped to the limits, and stores it. */
  setWidth: (next: number) => void;
  reset: () => void;
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, Math.round(value)));
}

function read({ storageKey, initial, min, max }: WidthLimits): number {
  try {
    const stored = Number(localStorage.getItem(storageKey));
    return stored > 0 ? clamp(stored, min, max) : initial;
  } catch {
    return initial;
  }
}

/** A panel width that the person can change and that stays after a reload. */
export function useResizableWidth(limits: WidthLimits): ResizableWidth {
  const [width, setState] = useState(() => read(limits));
  const { storageKey, initial, min, max } = limits;

  const setWidth = useCallback(
    (next: number) => {
      const value = clamp(next, min, max);
      setState(value);
      try {
        if (value === initial) localStorage.removeItem(storageKey);
        else localStorage.setItem(storageKey, String(value));
      } catch {
        // The width then lasts only for this page.
      }
    },
    [storageKey, initial, min, max],
  );

  const reset = useCallback(() => setWidth(initial), [setWidth, initial]);

  // The limits can change, for example with the size of the window.
  return { ...limits, width: clamp(width, min, max), setWidth, reset };
}
