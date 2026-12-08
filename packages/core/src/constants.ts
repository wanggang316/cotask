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

/**
 * The order of the status groups of an issue list: active work first, then
 * what is planned, then what is closed (as Linear lists them).
 */
export const STATUS_GROUP_ORDER: TaskStatus[] = [
  "in_progress",
  "todo",
  "backlog",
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
  { value: "folder", label: "Folder" },
  { value: "file", label: "File" },
  { value: "note", label: "Note" },
  { value: "database", label: "Database" },
  { value: "terminal", label: "Terminal" },
  { value: "braces", label: "Braces" },
  { value: "git", label: "Branch" },
  { value: "cpu", label: "Chip" },
  { value: "browser", label: "Browser" },
  { value: "monitor", label: "Desktop" },
  { value: "keyboard", label: "Keyboard" },
  { value: "printer", label: "Printer" },
  { value: "wifi", label: "Network" },
  { value: "link", label: "Link" },
  { value: "apps", label: "Apps" },
  { value: "table", label: "Table" },
  { value: "org", label: "Organization" },
  { value: "trend", label: "Growth" },
  { value: "lab", label: "Lab" },
  { value: "atom", label: "Science" },
  { value: "idea", label: "Ideas" },
  { value: "tools", label: "Tools" },
  { value: "hammer", label: "Build" },
  { value: "ruler", label: "Ruler" },
  { value: "layers", label: "Layers" },
  { value: "shapes", label: "Shapes" },
  { value: "puzzle", label: "Puzzle" },
  { value: "brush", label: "Brush" },
  { value: "pen", label: "Writing" },
  { value: "eraser", label: "Eraser" },
  { value: "text", label: "Text" },
  { value: "image", label: "Image" },
  { value: "camera", label: "Camera" },
  { value: "video", label: "Video" },
  { value: "film", label: "Film" },
  { value: "music", label: "Music" },
  { value: "mic", label: "Podcast" },
  { value: "volume", label: "Audio" },
  { value: "education", label: "Education" },
  { value: "library", label: "Library" },
  { value: "newspaper", label: "News" },
  { value: "bookmark", label: "Bookmark" },
  { value: "tag", label: "Tag" },
  { value: "checklist", label: "Checklist" },
  { value: "clipboard", label: "Clipboard" },
  { value: "inbox", label: "Inbox" },
  { value: "archive", label: "Archive" },
  { value: "mail", label: "Mail" },
  { value: "chat", label: "Chat" },
  { value: "phone", label: "Phone" },
  { value: "send", label: "Send" },
  { value: "bell", label: "Notifications" },
  { value: "contact", label: "Contacts" },
  { value: "smile", label: "Fun" },
  { value: "like", label: "Feedback" },
  { value: "heart", label: "Heart" },
  { value: "health", label: "Health" },
  { value: "pill", label: "Medicine" },
  { value: "fitness", label: "Fitness" },
  { value: "bike", label: "Cycling" },
  { value: "eye", label: "Review" },
  { value: "explore", label: "Explore" },
  { value: "scan", label: "Scan" },
  { value: "lock", label: "Lock" },
  { value: "key", label: "Key" },
  { value: "legal", label: "Legal" },
  { value: "bank", label: "Bank" },
  { value: "building", label: "Company" },
  { value: "store", label: "Store" },
  { value: "cart", label: "Shopping" },
  { value: "dollar", label: "Revenue" },
  { value: "percent", label: "Percent" },
  { value: "hash", label: "Channel" },
  { value: "ticket", label: "Tickets" },
  { value: "gift", label: "Gift" },
  { value: "trophy", label: "Trophy" },
  { value: "crown", label: "Crown" },
  { value: "gem", label: "Gem" },
  { value: "flag", label: "Flag" },
  { value: "pin", label: "Pin" },
  { value: "location", label: "Location" },
  { value: "map", label: "Map" },
  { value: "signpost", label: "Roadmap" },
  { value: "plane", label: "Travel" },
  { value: "car", label: "Car" },
  { value: "truck", label: "Delivery" },
  { value: "clock", label: "Clock" },
  { value: "timer", label: "Timer" },
  { value: "alarm", label: "Alarm" },
  { value: "bolt", label: "Fast" },
  { value: "flame", label: "Hot" },
  { value: "sun", label: "Sun" },
  { value: "sunrise", label: "Morning" },
  { value: "moon", label: "Moon" },
  { value: "night", label: "Night" },
  { value: "umbrella", label: "Umbrella" },
  { value: "temperature", label: "Temperature" },
  { value: "leaf", label: "Nature" },
  { value: "tree", label: "Tree" },
  { value: "mountain", label: "Outdoors" },
  { value: "bird", label: "Bird" },
  { value: "paw", label: "Pets" },
  { value: "coffee", label: "Coffee" },
  { value: "hand", label: "Hand" },
  { value: "tap", label: "Interaction" },
  { value: "accessibility", label: "Accessibility" },
];
