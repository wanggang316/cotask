import type { Task } from "@cotask/core";

/**
 * Compute a fractional position for a task being inserted into `ordered`
 * (the destination column's tasks, sorted by position) at index `to`.
 * `to` is the slot index in the column AFTER removing the dragged task.
 *
 *  - empty column        → 0
 *  - top                 → first - 1
 *  - bottom              → last + 1
 *  - between a and b      → (a + b) / 2
 */
export function computePosition(ordered: Task[], to: number): number {
  if (ordered.length === 0) return 0;
  if (to <= 0) return ordered[0].position - 1;
  if (to >= ordered.length) return ordered[ordered.length - 1].position + 1;
  const before = ordered[to - 1].position;
  const after = ordered[to].position;
  return (before + after) / 2;
}
