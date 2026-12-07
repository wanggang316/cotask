/**
 * The limits of the widths of the navigation and of the room. The board
 * between them keeps BOARD_MIN_WIDTH at each window width of `md` and wider,
 * also when both panels are at their max.
 */
export const BOARD_MIN_WIDTH = 320;

export const NAV_WIDTH = { initial: 240, min: 200, max: 400 };

/** The room is narrower than `min` only when the window is too small for it. */
export const ROOM_WIDTH = { initial: 560, min: 400, max: 960, narrowest: 240 };

export interface Limits {
  min: number;
  max: number;
}

/** The navigation leaves space for the board and for a narrow room. */
export function navLimits(windowWidth: number): Limits {
  const space = windowWidth - BOARD_MIN_WIDTH - ROOM_WIDTH.narrowest;
  return { min: NAV_WIDTH.min, max: Math.max(NAV_WIDTH.min, Math.min(NAV_WIDTH.max, space)) };
}

/**
 * The limits of the room. `pageWidth` is the width of the page that holds the
 * board and a docked room; it is null for a room that floats over the page.
 */
export function roomLimits(windowWidth: number, pageWidth: number | null): Limits {
  let max = Math.min(ROOM_WIDTH.max, Math.round(windowWidth * 0.62));
  if (pageWidth !== null) max = Math.min(max, pageWidth - BOARD_MIN_WIDTH);
  max = Math.max(ROOM_WIDTH.narrowest, max);
  return { min: Math.min(ROOM_WIDTH.min, max), max };
}
