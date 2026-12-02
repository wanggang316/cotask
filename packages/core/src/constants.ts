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
  todo: { value: "todo", label: "Todo", color: "#5b8bff" },
  in_progress: { value: "in_progress", label: "In Progress", color: "#f5a524" },
  done: { value: "done", label: "Done", color: "#22c27a" },
  canceled: { value: "canceled", label: "Canceled", color: "#6b7385" },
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
  0: { value: 0, label: "No priority", color: "#6b7385" },
  1: { value: 1, label: "Low", color: "#7d8597" },
  2: { value: 2, label: "Medium", color: "#f5b82e" },
  3: { value: 3, label: "High", color: "#ff8a1f" },
  4: { value: 4, label: "Urgent", color: "#f2545b" },
};

export const PRIORITY_ORDER: Priority[] = [0, 1, 2, 3, 4];

export const PRIORITY_LIST: PriorityMeta[] = PRIORITY_ORDER.map(
  (p) => PRIORITY_META[p],
);

/** A built-in icon of a project. */
export interface ProjectIconMeta {
  /** The key stored in `Project.icon`. */
  value: string;
  label: string;
}

/**
 * The built-in icons of a project, in display order. The server accepts only
 * these keys (or "" for no icon), and the iOS app draws the same keys with SF
 * Symbols, so the three lists change together.
 */
export const PROJECT_ICONS: ProjectIconMeta[] = [
  { value: "code", label: "Code" },
  { value: "web", label: "Web" },
  { value: "mobile", label: "Mobile" },
  { value: "server", label: "Server" },
  { value: "cloud", label: "Cloud" },
  { value: "data", label: "Data" },
  { value: "ai", label: "AI" },
  { value: "design", label: "Design" },
  { value: "docs", label: "Docs" },
  { value: "book", label: "Knowledge" },
  { value: "research", label: "Research" },
  { value: "bug", label: "Bugs" },
  { value: "security", label: "Security" },
  { value: "product", label: "Product" },
  { value: "marketing", label: "Marketing" },
  { value: "sales", label: "Sales" },
  { value: "finance", label: "Finance" },
  { value: "support", label: "Support" },
  { value: "team", label: "Team" },
  { value: "calendar", label: "Events" },
  { value: "goal", label: "Goals" },
  { value: "game", label: "Game" },
  { value: "home", label: "Personal" },
  { value: "star", label: "Favorite" },
];
