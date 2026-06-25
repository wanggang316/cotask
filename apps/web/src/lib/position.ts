/**
 * Fractional position for a task dropped between two neighbours (each a
 * task's `position`, or undefined at a column edge). Callers reorder the
 * column with `arrayMove` first, then read off the new slot's neighbours.
 *
 *  - empty column         → 0
 *  - top (no prev)        → next - 1
 *  - bottom (no next)     → prev + 1
 *  - between prev & next  → (prev + next) / 2
 */
export function positionBetween(prev?: number, next?: number): number {
  if (prev == null && next == null) return 0;
  if (prev == null) return next! - 1;
  if (next == null) return prev + 1;
  return (prev + next) / 2;
}
