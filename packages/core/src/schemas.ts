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
