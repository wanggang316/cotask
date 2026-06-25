import type { Priority, TaskStatus } from "./schemas";

export interface StatusMeta {
  value: TaskStatus;
  label: string;
  /** Hex color for the status indicator. */
  color: string;
}

/**
 * Status metadata in canonical display order.
 */
export const STATUS_META: Record<TaskStatus, StatusMeta> = {
  backlog: { value: "backlog", label: "Backlog", color: "#8a8f98" },
  todo: { value: "todo", label: "Todo", color: "#5a82d6" },
  in_progress: { value: "in_progress", label: "In Progress", color: "#f2c94c" },
  done: { value: "done", label: "Done", color: "#5e9e6e" },
  canceled: { value: "canceled", label: "Canceled", color: "#62666d" },
};

export const STATUS_ORDER: TaskStatus[] = [
  "backlog",
  "todo",
  "in_progress",
  "done",
  "canceled",
];

export const STATUS_LIST: StatusMeta[] = STATUS_ORDER.map((s) => STATUS_META[s]);

export interface PriorityMeta {
  value: Priority;
  label: string;
  color: string;
}

/**
 * Priority metadata keyed by int value.
 */
export const PRIORITY_META: Record<Priority, PriorityMeta> = {
  0: { value: 0, label: "No priority", color: "#62666d" },
  1: { value: 1, label: "Low", color: "#7a7f87" },
  2: { value: 2, label: "Medium", color: "#e0c44a" },
  3: { value: 3, label: "High", color: "#e5a04b" },
  4: { value: 4, label: "Urgent", color: "#d97757" },
};

export const PRIORITY_ORDER: Priority[] = [0, 1, 2, 3, 4];

export const PRIORITY_LIST: PriorityMeta[] = PRIORITY_ORDER.map(
  (p) => PRIORITY_META[p],
);
