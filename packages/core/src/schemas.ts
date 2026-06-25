import { z } from "zod";

/**
 * Task status enum. The array order is the canonical display / board-column order.
 */
export const TASK_STATUSES = [
  "backlog",
  "todo",
  "in_progress",
  "done",
  "canceled",
] as const;

export const taskStatusSchema = z.enum(TASK_STATUSES);
export type TaskStatus = z.infer<typeof taskStatusSchema>;

/**
 * Priority is an int 0..4. 0 none, 1 low, 2 medium, 3 high, 4 urgent.
 */
export const PRIORITIES = [0, 1, 2, 3, 4] as const;
export const prioritySchema = z.union([
  z.literal(0),
  z.literal(1),
  z.literal(2),
  z.literal(3),
  z.literal(4),
]);
export type Priority = z.infer<typeof prioritySchema>;

export const projectStatusSchema = z.enum(["active", "archived"]);
export type ProjectStatus = z.infer<typeof projectStatusSchema>;

export const userSchema = z.object({
  id: z.string(),
  email: z.string(),
  name: z.string(),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type User = z.infer<typeof userSchema>;

export const labelSchema = z.object({
  id: z.string(),
  name: z.string(),
  color: z.string(),
  createdAt: z.string(),
});
export type Label = z.infer<typeof labelSchema>;

export const projectSchema = z.object({
  id: z.string(),
  key: z.string(),
  name: z.string(),
  description: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  color: z.string(),
  icon: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  status: projectStatusSchema,
  taskCounter: z.number(),
  position: z.number(),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type Project = z.infer<typeof projectSchema>;

export const taskSchema = z.object({
  id: z.string(),
  number: z.number(),
  identifier: z.string(),
  title: z.string(),
  description: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  status: taskStatusSchema,
  priority: prioritySchema,
  projectId: z.string().nullable(),
  assigneeId: z.string().nullable(),
  estimate: z.number().nullable(),
  dueDate: z.string().nullable(),
  position: z.number(),
  labels: z
    .array(labelSchema)
    .optional()
    .transform((v) => v ?? []),
  createdAt: z.string(),
  updatedAt: z.string(),
  completedAt: z.string().nullable(),
});
export type Task = z.infer<typeof taskSchema>;

export const authResponseSchema = z.object({
  token: z.string(),
  user: userSchema,
});
export type AuthResponse = z.infer<typeof authResponseSchema>;

export const authStatusSchema = z.object({
  initialized: z.boolean(),
});
export type AuthStatus = z.infer<typeof authStatusSchema>;

export const healthSchema = z.object({
  status: z.string(),
});

// ── Settings ────────────────────────────────────────────────────────────────
export const THEMES = ["light", "dark", "system"] as const;
export const themeSchema = z.enum(THEMES);
export type Theme = z.infer<typeof themeSchema>;

export const settingsSchema = z.object({
  theme: themeSchema,
  language: z.string().nullable(),
  timezone: z.string().nullable(),
  displayName: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  avatarUrl: z.string().nullable(),
  profileDescription: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  preferences: z
    .record(z.unknown())
    .nullable()
    .optional()
    .transform((v) => v ?? {}),
  updatedAt: z.string(),
});
export type Settings = z.infer<typeof settingsSchema>;

// ── Agents / runtimes ───────────────────────────────────────────────────────
export const runtimeStatusSchema = z.enum(["online", "offline"]);
export type RuntimeStatus = z.infer<typeof runtimeStatusSchema>;

export const runtimeSchema = z.object({
  id: z.string(),
  daemonId: z.string(),
  name: z.string(),
  provider: z.string(),
  version: z.string(),
  status: runtimeStatusSchema,
  lastSeenAt: z.string().nullable(),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type Runtime = z.infer<typeof runtimeSchema>;

export const agentSchema = z.object({
  id: z.string(),
  runtimeId: z.string(),
  name: z.string(),
  description: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  instructions: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  model: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  thinkingLevel: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  customArgs: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  maxConcurrentTasks: z.number(),
  provider: z.string(),
  runtimeStatus: runtimeStatusSchema,
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type Agent = z.infer<typeof agentSchema>;

// ── Chat ────────────────────────────────────────────────────────────────────
export const chatSessionSchema = z.object({
  id: z.string(),
  agentId: z.string(),
  title: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  status: z.enum(["active", "archived"]),
  hasUnread: z.boolean().optional().transform((v) => v ?? false),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type ChatSession = z.infer<typeof chatSessionSchema>;

export const chatMessageSchema = z.object({
  id: z.string(),
  chatSessionId: z.string(),
  role: z.enum(["user", "assistant"]),
  content: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  taskId: z.string().nullable(),
  failureReason: z.string().nullable().optional(),
  elapsedMs: z.number().nullable().optional(),
  createdAt: z.string(),
});
export type ChatMessage = z.infer<typeof chatMessageSchema>;

export const TASK_MESSAGE_TYPES = [
  "text",
  "thinking",
  "tool_use",
  "tool_result",
  "error",
] as const;
export const taskMessageSchema = z.object({
  taskId: z.string(),
  seq: z.number(),
  type: z.enum(TASK_MESSAGE_TYPES),
  tool: z.string().optional().transform((v) => v ?? ""),
  content: z.string().optional().transform((v) => v ?? ""),
  input: z.unknown().optional(),
  output: z.string().optional().transform((v) => v ?? ""),
  createdAt: z.string().optional(),
});
export type TaskMessage = z.infer<typeof taskMessageSchema>;

export const sendChatMessageResponseSchema = z.object({
  messageId: z.string(),
  taskId: z.string(),
  createdAt: z.string(),
});
export type SendChatMessageResponse = z.infer<typeof sendChatMessageResponseSchema>;

export const pendingTaskSchema = z.object({
  taskId: z.string().nullable().optional(),
  status: z.string().nullable().optional(),
  createdAt: z.string().nullable().optional(),
});
export type PendingTask = z.infer<typeof pendingTaskSchema>;

// ── Lark / Feishu ───────────────────────────────────────────────────────────
export const larkBindingSchema = z.object({
  id: z.string(),
  name: z.string().optional().transform((v) => v ?? ""),
  appId: z.string(),
  botOpenId: z.string().optional().transform((v) => v ?? ""),
  defaultChatId: z.string().optional().transform((v) => v ?? ""),
  region: z.enum(["feishu", "lark"]),
  agentId: z.string().nullable(),
  status: z.enum(["active", "revoked"]),
  webhookUrl: z.string().optional().transform((v) => v ?? ""),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type LarkBinding = z.infer<typeof larkBindingSchema>;
