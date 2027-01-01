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

export const PR_MERGE_POLICIES = ["done", "wake_owner", "none"] as const;
export const prMergePolicySchema = z.enum(PR_MERGE_POLICIES);
export type PRMergePolicy = z.infer<typeof prMergePolicySchema>;

export const userSchema = z.object({
  id: z.string(),
  email: z.string(),
  name: z.string(),
  /**
   * The avatar of the user: the one set in the settings, else the picture
   * of the Google account.
   */
  avatarUrl: z.string().optional(),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type User = z.infer<typeof userSchema>;

export const teamRoleSchema = z.enum(["owner", "admin", "member"]);
export type TeamRole = z.infer<typeof teamRoleSchema>;

/** The tenant: projects, tasks, labels, skills and integrations belong to a team. */
export const teamSchema = z.object({
  id: z.string(),
  name: z.string(),
  slug: z.string(),
  createdAt: z.string(),
  updatedAt: z.string(),
  /** The role of the caller, in the list of the caller's teams. */
  role: teamRoleSchema.optional(),
});
export type Team = z.infer<typeof teamSchema>;

export const memberSchema = z.object({
  teamId: z.string(),
  userId: z.string(),
  email: z.string(),
  name: z.string(),
  avatarUrl: z.string().optional(),
  role: teamRoleSchema,
  createdAt: z.string(),
});
export type Member = z.infer<typeof memberSchema>;

/** A join link can give these roles; it never makes an owner. */
export const joinLinkRoleSchema = z.enum(["admin", "member"]);
export type JoinLinkRole = z.infer<typeof joinLinkRoleSchema>;

/** A link that lets a person join a team. The code is its secret. */
export const joinLinkSchema = z.object({
  id: z.string(),
  teamId: z.string(),
  code: z.string(),
  role: joinLinkRoleSchema,
  createdBy: z.string().nullable(),
  expiresAt: z.string().nullable(),
  maxUses: z.number().int().nullable(),
  useCount: z.number().int(),
  disabledAt: z.string().nullable(),
  createdAt: z.string(),
});
export type JoinLink = z.infer<typeof joinLinkSchema>;

/** What a visitor of a valid join link sees. */
export const joinLinkInfoSchema = z.object({
  teamName: z.string(),
  role: joinLinkRoleSchema,
});
export type JoinLinkInfo = z.infer<typeof joinLinkInfoSchema>;

export const labelSchema = z.object({
  id: z.string(),
  name: z.string(),
  color: z.string(),
  createdAt: z.string(),
});
export type Label = z.infer<typeof labelSchema>;

/**
 * What the bot of a project does: a turn runs (working), it waits for a
 * person (needs_input), its last turn failed (error), or nothing (idle).
 */
export const BOT_STATUSES = ["idle", "working", "needs_input", "error"] as const;
export type BotStatus = (typeof BOT_STATUSES)[number];
export const botStatusSchema = z.enum(BOT_STATUSES).catch("idle");

export const projectSchema = z.object({
  id: z.string(),
  /** The user who created it; only an owner, an admin or the creator deletes it. */
  createdBy: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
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
  /** The agent that owns the tasks of the project. */
  ownerAgentId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  /** The agent that manages the project from its channel (ADR 0015). */
  botAgentId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  /** Whether the owner can move a task out of a state that it handles. */
  ownerMayMerge: z
    .boolean()
    .optional()
    .transform((v) => v ?? false),
  /**
   * The git repository of the project, e.g. https://github.com/owner/name. A
   * machine without a path of its own for it clones it. "" when none.
   */
  repoUrl: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  /** The base branch of repoUrl; "" is the default branch of the remote. */
  repoBranch: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  /** How merged pull requests affect tasks of this project. */
  prMergePolicy: prMergePolicySchema
    .optional()
    .catch("done")
    .transform((v) => v ?? "done"),
  position: z.number(),
  createdAt: z.string(),
  updatedAt: z.string(),
  /**
   * The latest of updatedAt, of the update of one of the tasks of the project
   * and of an event of its channel.
   */
  lastActivityAt: z.string().optional(),
  /** The status of the bot of the project; null when it has no bot. */
  botStatus: botStatusSchema
    .nullable()
    .optional()
    .transform((v) => v ?? null),
});
export type Project = z.infer<typeof projectSchema>;

/**
 * What a person must know about the room of a task. The server derives it
 * from the task's run and jobs.
 */
export const ROOM_STATUSES = [
  "idle",
  "working",
  "waiting",
  "needs_input",
  "error",
  "done",
] as const;
export const roomStatusSchema = z
  .enum(ROOM_STATUSES)
  .optional()
  .catch("idle")
  .transform((v) => v ?? "idle");
export type RoomStatus = (typeof ROOM_STATUSES)[number];

// ── Pull requests and files of a task ───────────────────────────────────────
export const PULL_REQUEST_STATES = ["open", "closed", "merged"] as const;
export type PullRequestState = (typeof PULL_REQUEST_STATES)[number];

export const pullRequestSchema = z.object({
  id: z.string(),
  taskId: z.string(),
  repo: z.string(),
  number: z.number(),
  url: z.string(),
  title: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  state: z.enum(PULL_REQUEST_STATES).catch("open"),
  draft: z
    .boolean()
    .optional()
    .transform((v) => v ?? false),
  headRef: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  baseRef: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  headSha: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  additions: z
    .number()
    .optional()
    .transform((v) => v ?? 0),
  deletions: z
    .number()
    .optional()
    .transform((v) => v ?? 0),
  /** The result of the checks of the head commit: "", pending, success or failure. */
  checks: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  failedChecks: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  /** False when only the link is known: the state is not current. */
  live: z
    .boolean()
    .optional()
    .transform((v) => v ?? false),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type PullRequest = z.infer<typeof pullRequestSchema>;

/** A file that belongs to a task, or to the channel of a project (taskId is empty then). */
export const attachmentSchema = z.object({
  id: z.string(),
  taskId: z.string(),
  projectId: z.string().optional(),
  name: z.string(),
  contentType: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  size: z.number(),
  /** Who added the file: user, owner or agent. */
  createdBy: z
    .string()
    .optional()
    .transform((v) => v ?? "user"),
  createdAt: z.string(),
});
export type Attachment = z.infer<typeof attachmentSchema>;

export const structuredQuestionSchema = z.object({
  id: z.string(),
  question: z.string(),
  options: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  recommended: z.number().int().optional().default(-1),
  multi: z.boolean().optional().default(false),
  answer: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  answeredBy: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  answeredAt: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
});
export type StructuredQuestion = z.infer<typeof structuredQuestionSchema>;

export interface QuestionAnswerInput {
  questionId: string;
  values: string[];
}

export const taskSchema = z.object({
  id: z.string(),
  /** The user who created it; only an owner, an admin or the creator deletes it. */
  createdBy: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  number: z.number(),
  identifier: z.string(),
  title: z.string(),
  description: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  /** Optimistic-concurrency version incremented on every update. */
  version: z.number().int().optional().default(1),
  /** Clear completion criteria for the task. */
  doneMeans: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  /** External wait reason while the task waits for CI, deploy, or a third party. */
  waitingNote: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  waitingSince: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  closeReason: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  /** The category of the task's state. */
  status: taskStatusSchema,
  /** The state of the task in its project; null without a project. */
  stateId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  /** The name of the state; empty without a project. */
  state: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  roomStatus: roomStatusSchema,
  roomDetail: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  priority: prioritySchema,
  projectId: z.string().nullable(),
  /** The parent task of a sub-task. */
  parentId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  assigneeId: z.string().nullable(),
  /** The agent directly assigned to run the task outside a workflow. */
  assigneeAgentId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  /** Overrides the project PR merge policy; null inherits the project default. */
  closeOnMerge: z
    .boolean()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  estimate: z.number().nullable(),
  dueDate: z.string().nullable(),
  position: z.number(),
  labels: z
    .array(labelSchema)
    .optional()
    .transform((v) => v ?? []),
  /** The pull requests of the task, the newest first. */
  pullRequests: z
    .array(pullRequestSchema)
    .nullable()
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
  /**
   * True when this Google sign-in removed the password of an account that
   * never signed in with Google: the account signs in with Google from now on.
   */
  passwordRemoved: z.boolean().optional(),
});
export type AuthResponse = z.infer<typeof authResponseSchema>;

export const signupModeSchema = z.enum(["open", "allowlist", "closed"]);
export type SignupMode = z.infer<typeof signupModeSchema>;

export const authStatusSchema = z.object({
  initialized: z.boolean(),
  /** Who can sign up without a join link. An older server does not tell. */
  signup: signupModeSchema.optional(),
});
export type AuthStatus = z.infer<typeof authStatusSchema>;

/** The Google sign-in of the server; the server has none when it is off. */
export const googleConfigSchema = z.object({
  /** The OAuth client ID of the web app. */
  clientId: z.string(),
});
export type GoogleConfig = z.infer<typeof googleConfigSchema>;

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
  /** The name of the machine: the name a person gave it, or else its device name. */
  name: z.string(),
  /** The name that the daemon reports for its machine. */
  deviceName: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  /**
   * The kind of the machine that the daemon reports: macbook, mac-mini, imac,
   * mac-studio, mac-pro, mac, laptop, pc or server. Empty when not known.
   */
  deviceKind: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  /** macos, linux or windows; empty when not known. */
  deviceOs: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  provider: z.string(),
  version: z.string(),
  status: runtimeStatusSchema,
  /** The machine has a token from a connect command, which a person can revoke. */
  connected: z.boolean().default(false),
  lastSeenAt: z.string().nullable(),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type Runtime = z.infer<typeof runtimeSchema>;

/** The code of a connect command: it works one time, until `expiresAt`. */
export const connectCodeSchema = z.object({
  code: z.string(),
  expiresAt: z.string(),
});
export type ConnectCode = z.infer<typeof connectCodeSchema>;

export const AGENT_STATUSES = ["archived", "offline", "working", "idle"] as const;
export type AgentStatus = (typeof AGENT_STATUSES)[number];

/** Who can bind an agent: its owner only, or the owners and admins too. */
export const AGENT_VISIBILITIES = ["private", "team"] as const;
export type AgentVisibility = (typeof AGENT_VISIBILITIES)[number];

export const agentSchema = z.object({
  id: z.string(),
  teamId: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  /** The user who owns the agent; its jobs run on the machine of this user. */
  ownerId: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  visibility: z
    .enum(AGENT_VISIBILITIES)
    .optional()
    .catch("private")
    .transform((v) => v ?? "private"),
  /** The caller may bind the agent to the work of the team. */
  canBind: z
    .boolean()
    .optional()
    .transform((v) => v ?? false),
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
  runtimeName: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  daemonId: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  /** The kind and the OS of the machine of the agent, as on its runtime. */
  machineKind: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  machineOs: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  /** Set for an agent that no longer takes work. */
  archivedAt: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  /** The names of the agent's environment variables; never the values. */
  envKeys: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  status: z
    .enum(AGENT_STATUSES)
    .optional()
    .catch("idle")
    .transform((v) => v ?? "idle"),
  runningTasks: z
    .number()
    .optional()
    .transform((v) => v ?? 0),
  queuedTasks: z
    .number()
    .optional()
    .transform((v) => v ?? 0),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type Agent = z.infer<typeof agentSchema>;

/** One turn of an agent, for its activity list. */
export const agentJobSchema = z.object({
  id: z.string(),
  kind: z.string(),
  status: z.string(),
  role: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  taskId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  taskIdentifier: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  taskTitle: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  /** The team of the task; its room opens there. */
  team: z
    .object({ id: z.string(), slug: z.string() })
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  chatSessionId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  failureReason: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  inputTokens: z.number(),
  outputTokens: z.number(),
  createdAt: z.string(),
  startedAt: z.string().nullable(),
  completedAt: z.string().nullable(),
});
export type AgentJob = z.infer<typeof agentJobSchema>;

export const agentUsageSchema = z.object({
  days: z.number(),
  turns: z.number(),
  completed: z.number(),
  failed: z.number(),
  inputTokens: z.number(),
  outputTokens: z.number(),
  cacheReadTokens: z.number(),
  cacheWriteTokens: z.number(),
});
export type AgentUsage = z.infer<typeof agentUsageSchema>;

export const agentEnvSchema = z.object({
  env: z
    .record(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? {}),
});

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
  projectId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  status: z.enum(["active", "revoked"]),
  webhookUrl: z.string().optional().transform((v) => v ?? ""),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type LarkBinding = z.infer<typeof larkBindingSchema>;

// ── Project states ──────────────────────────────────────────────────────────
export const projectStateSchema = z.object({
  id: z.string(),
  projectId: z.string(),
  name: z.string(),
  category: taskStatusSchema,
  position: z.number(),
  createdAt: z.string(),
  /** The line of the state in the state table. Empty: a person decides. */
  handler: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  agentId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  skillId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  nextStateId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  backStateId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
});
export type ProjectState = z.infer<typeof projectStateSchema>;

export const STATE_HANDLERS = ["", "agent", "owner"] as const;
export type StateHandler = (typeof STATE_HANDLERS)[number];

// ── Skills ──────────────────────────────────────────────────────────────────
/** Instructions in Markdown that a handler or the owner follows. */
export const skillSchema = z.object({
  id: z.string(),
  /** The user who created it; only an owner, an admin or the creator deletes it. */
  createdBy: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  slug: z.string(),
  name: z.string(),
  description: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  content: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  builtin: z
    .boolean()
    .optional()
    .transform((v) => v ?? false),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type Skill = z.infer<typeof skillSchema>;

/** The slug of the skill that says how the owner works in general. */
export const OWNER_SKILL_SLUG = "owner";

// ── Workflows ───────────────────────────────────────────────────────────────
export const WORKFLOW_STEP_KINDS = [
  "launch",
  "message",
  "run",
  "wait",
  "input",
  "set",
  "while",
  "transition",
  "attention",
  "note",
  "close",
] as const;
export type WorkflowStepKind = (typeof WORKFLOW_STEP_KINDS)[number];

export interface WorkflowExpect {
  delivery: string;
  format?: string;
  sections?: string[];
  verdicts?: string[];
  timeoutMinutes?: number;
  onTimeout?: string;
  strict?: boolean;
}

/** One node of a workflow's step tree. Only the fields of its kind are set. */
export interface WorkflowStep {
  id: string;
  kind: WorkflowStepKind;
  name?: string;
  if?: string;
  timeoutMinutes?: number;
  continueOnError?: boolean;
  role?: string;
  prompt?: string;
  promptRef?: string;
  resumePrompt?: string;
  resumePromptRef?: string;
  expect?: WorkflowExpect;
  run?: string;
  workingDirectory?: string;
  env?: Record<string, string>;
  until?: string;
  set?: Record<string, unknown>;
  while?: string;
  maxIterations?: number;
  steps?: WorkflowStep[];
  state?: string;
  comment?: string;
  text?: string;
  close?: string;
}

export interface WorkflowInput {
  type: string;
  default?: unknown;
  required?: boolean;
  min?: number;
  max?: number;
  options?: string[];
  description?: string;
}

/** The content of one workflow version. */
export interface WorkflowDefinition {
  name: string;
  description?: string;
  on: { states: string[]; tracked?: boolean };
  onInterrupt?: string;
  inputs?: Record<string, WorkflowInput>;
  roles?: Record<string, { maxAttempts?: number }>;
  state?: Record<string, unknown>;
  prompts?: Record<string, string>;
  steps: WorkflowStep[];
}

const workflowDefinitionSchema = z.custom<WorkflowDefinition>(
  (v) => typeof v === "object" && v !== null,
);

export const workflowSchema = z.object({
  id: z.string(),
  slug: z.string(),
  name: z.string(),
  description: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  version: z.number(),
  versionId: z.string(),
  definition: workflowDefinitionSchema,
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type Workflow = z.infer<typeof workflowSchema>;

export const workflowIssueSchema = z.object({
  code: z.string(),
  stepId: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  message: z.string(),
});
export type WorkflowIssue = z.infer<typeof workflowIssueSchema>;

export const workflowValidationSchema = z.object({
  valid: z.boolean(),
  issues: z
    .array(workflowIssueSchema)
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  definition: workflowDefinitionSchema.optional(),
});
export type WorkflowValidation = z.infer<typeof workflowValidationSchema>;

export const projectWorkflowSchema = z.object({
  projectId: z.string(),
  workflowId: z.string(),
  slug: z.string(),
  name: z.string(),
  position: z.number(),
  roleAgents: z
    .record(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? {}),
  inputs: z
    .record(z.unknown())
    .nullable()
    .optional()
    .transform((v) => v ?? {}),
});
export type ProjectWorkflow = z.infer<typeof projectWorkflowSchema>;

export const projectRepoSchema = z.object({
  projectId: z.string(),
  /** The user of the machine: two users can send the same daemon id. */
  userId: z.string(),
  daemonId: z.string(),
  root: z.string(),
  baseBranch: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
});
export type ProjectRepo = z.infer<typeof projectRepoSchema>;

export const PROJECT_RESOURCE_KINDS = ["git_repo", "local_directory"] as const;
export const projectResourceKindSchema = z.enum(PROJECT_RESOURCE_KINDS);
export type ProjectResourceKind = z.infer<typeof projectResourceKindSchema>;

export const RESOURCE_EXECUTION_MODES = ["worktree", "in_place"] as const;
export const resourceExecutionModeSchema = z.enum(RESOURCE_EXECUTION_MODES);
export type ResourceExecutionMode = z.infer<typeof resourceExecutionModeSchema>;

export const projectResourceSchema = z.object({
  id: z.string(),
  projectId: z.string(),
  kind: projectResourceKindSchema,
  name: z.string(),
  repoUrl: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  baseBranch: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  sparsePaths: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  userId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  daemonId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  localPath: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  executionMode: resourceExecutionModeSchema.catch("worktree"),
  isPrimary: z
    .boolean()
    .optional()
    .transform((v) => v ?? false),
  position: z
    .number()
    .int()
    .optional()
    .transform((v) => v ?? 0),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type ProjectResource = z.infer<typeof projectResourceSchema>;

// ── Rooms ───────────────────────────────────────────────────────────────────
export const ROOM_EVENT_TYPES = [
  "message",
  "run_started",
  "run_finished",
  "turn_started",
  "turn_finished",
  "delivery",
  "attention",
  "resolved",
  "state_changed",
  "input_requested",
  "exec",
  "workspace",
  "subtask",
  "attachment",
  "pull_request",
  "wakeup",
  "mail_status",
  "external_escalation",
  "field_changed",
] as const;
export type RoomEventType = (typeof ROOM_EVENT_TYPES)[number];

export const roomEventSchema = z.object({
  taskId: z.string(),
  seq: z.number(),
  type: z.string(),
  runId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  payload: z
    .record(z.unknown())
    .nullable()
    .optional()
    .transform((v) => v ?? {}),
  createdAt: z.string(),
  /** The person who made the event; absent for an agent, the workflow or an integration. */
  author: z
    .object({ id: z.string(), name: z.string() })
    .nullable()
    .optional()
    .transform((v) => v ?? null),
});
export type RoomEvent = z.infer<typeof roomEventSchema>;
export type RoomAuthor = NonNullable<RoomEvent["author"]>;

export const ROOM_RESOLVE_ACTIONS = ["retry", "accept", "skip", "cancel", "restart"] as const;
export type RoomResolveAction = (typeof ROOM_RESOLVE_ACTIONS)[number];

const stringList = z
  .array(z.string())
  .nullable()
  .optional()
  .transform((v) => v ?? []);

export const roomWorkerQuestionSchema = z.object({
  id: z.string(),
  role: z.string(),
  stepId: z.string(),
  question: z.string(),
  askedAt: z.string(),
});
export type RoomWorkerQuestion = z.infer<typeof roomWorkerQuestionSchema>;

export const roomSchema = z.object({
  taskId: z.string(),
  status: roomStatusSchema,
  detail: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  /** Why no new run starts: "", cancelled, failed or finished. */
  parked: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  run: z
    .object({
      id: z.string(),
      workflow: z.string(),
      status: z.string(),
      stepId: z.string(),
      waitKind: z.string(),
      role: z.string(),
      jobId: z.string(),
      attention: z
        .object({
          kind: z.string(),
          reason: z.string(),
          stepId: z.string(),
          actions: stringList,
          verdicts: stringList,
        })
        .nullable(),
      startedAt: z.string(),
      /** Why the job the run waits for has not started; empty when it runs. */
      waiting: z
        .string()
        .optional()
        .transform((v) => v ?? ""),
    })
    .nullable(),
  roles: z
    .array(
      z.object({
        role: z.string(),
        agentId: z.string(),
        agentName: z.string(),
        /** The provider of the agent (claude, codex…), for its brand mark. */
        agentProvider: z
          .string()
          .optional()
          .transform((v) => v ?? ""),
        /** What the role does, for a role of the state table. */
        label: z
          .string()
          .optional()
          .transform((v) => v ?? ""),
      }),
    )
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  /** The owner of the task; null when the project has no owner. */
  owner: z
    .object({
      agentId: z.string(),
      agentName: z.string(),
      working: z.boolean(),
      jobId: z
        .string()
        .optional()
        .transform((v) => v ?? ""),
      /** Set while the owner waits for the person. */
      ask: z
        .object({
          status: z.string(),
          text: z.string(),
          options: stringList,
          recommended: z.number().int().optional().default(0),
          questions: z
            .array(structuredQuestionSchema)
            .nullable()
            .optional()
            .transform((v) => v ?? []),
        })
        .nullable()
        .optional()
        .transform((v) => v ?? null),
    })
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  pendingWorkerQuestions: z
    .array(roomWorkerQuestionSchema)
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  workspace: z
    .object({
      path: z.string(),
      branch: z.string(),
      base: z.string(),
    })
    .nullable(),
  hygieneWarnings: stringList,
  lastSeq: z.number(),
});
export type Room = z.infer<typeof roomSchema>;

// ---- GitHub ----
export const githubInstallationSchema = z.object({
  id: z.number(),
  account: z.string(),
  accountType: z.string(),
  avatarUrl: z.string(),
  allRepos: z.boolean(),
  suspended: z.boolean(),
  repos: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  manageUrl: z.string(),
});
export type GitHubInstallation = z.infer<typeof githubInstallationSchema>;

// How the server is connected to GitHub. appSlug is "" when the server has
// no GitHub App; webhook is false when it has no webhook secret.
export const githubConnectionSchema = z.object({
  appSlug: z.string(),
  installUrl: z.string(),
  webhook: z.boolean(),
  /** The server has the OAuth client of the App, so it can verify an installation. */
  verify: z.boolean().optional().default(false),
  installations: z
    .array(githubInstallationSchema)
    .nullable()
    .optional()
    .transform((v) => v ?? []),
});
export type GitHubConnection = z.infer<typeof githubConnectionSchema>;

// ---- the bot and the channel of a project (ADR 0015) ----

export const CHANNEL_EVENT_TYPES = [
  "message",
  "notice",
  "schedule",
  "action",
  "quiet",
  "turn_started",
  "proposal",
  "bot_status",
  "fresh_session",
  "external_escalation",
] as const;
export type ChannelEventType = (typeof CHANNEL_EVENT_TYPES)[number];

export const OWNER_WORK_STATUSES = ["queued", "active", "waiting", "failed"] as const;
export type OwnerWorkStatus = (typeof OWNER_WORK_STATUSES)[number];
export const ownerWorkStatusSchema = z.enum(OWNER_WORK_STATUSES);

/**
 * Unfinished owner handoffs keyed by `"<sourceSeq>"` (part 1) or
 * `"<sourceSeq>:<part>"` (part > 1). Unknown values are omitted.
 */
export const ownerWorkSchema = z
  .record(z.string())
  .nullable()
  .optional()
  .transform((raw): Record<string, OwnerWorkStatus> => {
    if (!raw) return {};
    const out: Record<string, OwnerWorkStatus> = {};
    for (const [key, value] of Object.entries(raw)) {
      const parsed = ownerWorkStatusSchema.safeParse(value);
      if (parsed.success) out[key] = parsed.data;
    }
    return out;
  });
export type OwnerWorkMap = z.infer<typeof ownerWorkSchema>;

export const channelPartCandidateSchema = z.object({
  id: z.string(),
  identifier: z.string(),
  title: z.string(),
});
export type ChannelPartCandidate = z.infer<typeof channelPartCandidateSchema>;

export const CHANNEL_PART_HANDLINGS = [
  "pending",
  "failed",
  "handed_off",
  "forwarded",
  "backlog",
  "started",
  "canceled",
] as const;
export type ChannelPartHandling = (typeof CHANNEL_PART_HANDLINGS)[number];

export const channelPartSchema = z.object({
  part: z.number(),
  sourceText: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  handling: z.string(),
  taskId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  identifier: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  title: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  candidates: z
    .array(channelPartCandidateSchema)
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  ownerWork: ownerWorkStatusSchema
    .nullable()
    .optional()
    .catch(null)
    .transform((v) => v ?? null),
});
export type ChannelPart = z.infer<typeof channelPartSchema>;

export const channelReplyRefSchema = z.object({
  projectId: z.string(),
  seq: z.number(),
  part: z.number().optional(),
});
export type ChannelReplyRef = z.infer<typeof channelReplyRefSchema>;

export const channelRouteResultSchema = z.object({
  handling: z.string(),
  identifier: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
});
export type ChannelRouteResult = z.infer<typeof channelRouteResultSchema>;

export const channelEventSchema = z.object({
  parts: z
    .array(channelPartSchema)
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  seq: z.number(),
  type: z.string(),
  payload: z
    .record(z.unknown())
    .nullable()
    .optional()
    .transform((v) => v ?? {}),
  /** The name of the person of the event; empty for the bot and the server. */
  author: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? ""),
  createdAt: z.string(),
  replyTo: channelReplyRefSchema.nullable().optional(),
});
export type ChannelEvent = z.infer<typeof channelEventSchema>;

export const projectBotAskSchema = z.object({
  /** waiting | escalate */
  status: z.string(),
  text: z.string(),
  options: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  recommended: z.number().optional().default(0),
  questions: z
    .array(structuredQuestionSchema)
    .nullable()
    .optional()
    .transform((v) => v ?? []),
});
export type ProjectBotAsk = z.infer<typeof projectBotAskSchema>;

export const projectBotSchema = z.object({
  agentId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  agentName: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  /** The provider of the agent of the bot, for its brand mark. */
  agentProvider: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  status: botStatusSchema.optional().transform((v) => v ?? "idle"),
  working: z.boolean().optional().default(false),
  jobId: z.string().optional(),
  /** Why the bot pauses; empty when it does not. */
  paused: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  limited: z.boolean().optional().default(false),
  ask: projectBotAskSchema
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  ownerWork: ownerWorkSchema,
});
export type ProjectBot = z.infer<typeof projectBotSchema>;

/**
 * One entry of the output of the running turn of a bot: `text` is Markdown
 * that the agent wrote, `step` a short line on what it does. A line with a
 * known seq replaces the earlier one.
 */
export const botOutputLineSchema = z.object({
  seq: z.number(),
  kind: z.enum(["text", "step"]).catch("step"),
  text: z.string(),
});
export type BotOutputLine = z.infer<typeof botOutputLineSchema>;

/** The output of the running turn of a bot so far; not kept in the history. */
export const botOutputSchema = z.object({
  /** The running turn; empty when no turn runs. */
  jobId: z.string().optional().transform((v) => v ?? ""),
  chatId: z.string().nullish(),
  lines: z
    .array(botOutputLineSchema)
    .nullable()
    .optional()
    .transform((v) => v ?? []),
});
export type BotOutput = z.infer<typeof botOutputSchema>;
// ── Schedules ───────────────────────────────────────────────────────────────
/** What a run of a schedule does. Only create_task is available now. */
export const SCHEDULE_MODES = ["create_task", "run_only"] as const;
export type ScheduleMode = (typeof SCHEDULE_MODES)[number];

export const SCHEDULE_STATUSES = ["active", "paused", "archived"] as const;
export type ScheduleStatus = (typeof SCHEDULE_STATUSES)[number];

export const SCHEDULE_RUN_STATUSES = ["pending", "running", "completed", "canceled", "skipped", "failed"] as const;
export type ScheduleRunStatus = (typeof SCHEDULE_RUN_STATUSES)[number];

/** A cron expression in an IANA time zone. */
export const scheduleTriggerSchema = z.object({
  id: z.string(),
  kind: z.string(),
  cron: z.string(),
  timezone: z.string(),
  enabled: z.boolean(),
  nextRunAt: z.string().nullable(),
  lastFiredAt: z.string().nullable(),
});
export type ScheduleTrigger = z.infer<typeof scheduleTriggerSchema>;

/** One start of a schedule, from a trigger or by hand. */
export const scheduleRunSchema = z.object({
  id: z.string(),
  scheduleId: z.string(),
  triggerId: z.string().nullable(),
  source: z.enum(["schedule", "manual"]),
  /** The run time of the trigger; null for a run by hand. */
  plannedAt: z.string().nullable(),
  status: z.enum(SCHEDULE_RUN_STATUSES),
  taskId: z.string().nullable(),
  /** The identifier of the task of the run, e.g. ENG-12. */
  taskIdentifier: z.string(),
  /** Why a run was skipped or failed. */
  reason: z.string(),
  startedBy: z.string().nullable(),
  createdAt: z.string(),
  completedAt: z.string().nullable(),
});
export type ScheduleRun = z.infer<typeof scheduleRunSchema>;

/**
 * Work of a project that starts at the times of its triggers. A create_task
 * run creates a task; a run_only run wakes the bot of the project.
 */
export const scheduleSchema = z.object({
  id: z.string(),
  teamId: z.string(),
  projectId: z.string(),
  name: z.string(),
  instructions: z.string(),
  agentId: z.string().nullable(),
  mode: z.enum(SCHEDULE_MODES),
  /** The state of a created task; null is the first todo state of the project. */
  initialStateId: z.string().nullable(),
  /** The title of a created task; can use {{name}}, {{date}} and {{time}}. */
  titleTemplate: z.string(),
  precheckCmd: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  precheckTimeoutSec: z.number().int().optional().default(30),
  runsIn: z
    .string()
    .optional()
    .transform((v) => v || "channel"),
  resultsTo: z
    .string()
    .optional()
    .transform((v) => v || "channel"),
  status: z.enum(SCHEDULE_STATUSES),
  /** Why the server paused the schedule; empty when a person paused it. */
  pausedReason: z.string(),
  failureStreak: z.number().int(),
  createdBy: z.string().nullable(),
  lastRunAt: z.string().nullable(),
  createdAt: z.string(),
  updatedAt: z.string(),
  triggers: z
    .array(scheduleTriggerSchema)
    .nullable()
    .transform((v) => v ?? []),
  /** The earliest next run of the enabled triggers of an active schedule. */
  nextRunAt: z.string().nullable(),
  lastRun: scheduleRunSchema.nullable(),
});
export type Schedule = z.infer<typeof scheduleSchema>;

/** The default title of a task of a schedule. */
export const DEFAULT_SCHEDULE_TITLE = "{{name}} · {{date}}";

export const WAKEUP_STATUSES = ["active", "done", "canceled"] as const;
export type WakeupStatus = (typeof WAKEUP_STATUSES)[number];

/**
 * A time on a task, once or on a cron until an end date, at which the owner
 * of the task gets a turn with the instruction.
 */
export const wakeupSchema = z.object({
  id: z.string(),
  taskId: z.string(),
  instruction: z.string(),
  /** Empty for a wakeup that fires once. */
  cron: z.string(),
  timezone: z.string(),
  until: z.string().nullable(),
  status: z.enum(WAKEUP_STATUSES),
  nextRunAt: z.string().nullable(),
  lastFiredAt: z.string().nullable(),
  fireCount: z.number().int(),
  /** Who set it: user, owner, agent or bot. */
  createdRole: z.string(),
  createdBy: z.string().nullable(),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type Wakeup = z.infer<typeof wakeupSchema>;

/** The kinds of activity that put a task in the inbox. */
export const NOTIFICATION_TYPES = [
  "needs_input",
  "comment",
  "assigned",
  "completed",
  "canceled",
  "pull_request",
  "subtask",
] as const;
export type NotificationType = (typeof NOTIFICATION_TYPES)[number];

/**
 * One row of the inbox: the latest activity of a task that the person
 * follows. A task has one row; new activity updates it and makes it unread.
 */
export const notificationSchema = z.object({
  id: z.string(),
  taskId: z.string(),
  /** A type this client does not know is shown as a comment. */
  type: z.string(),
  actor: z.object({
    kind: z.enum(["user", "agent", "system"]).catch("system"),
    id: z.string(),
    name: z.string(),
    avatarUrl: z.string().optional(),
    /** The provider of the runtime of an agent. */
    provider: z.string().optional(),
  }),
  text: z.string(),
  task: z.object({
    id: z.string(),
    identifier: z.string(),
    title: z.string(),
    status: taskStatusSchema,
    state: z.string(),
    priority: z.number().int(),
    projectId: z.string().nullable(),
    /** What the agents of the task are doing; the inbox groups by it. */
    roomStatus: roomStatusSchema,
  }),
  createdAt: z.string(),
  sortAt: z.string(),
  snoozedUntil: z.string().nullable(),
  readAt: z.string().nullable(),
});
export type Notification = z.infer<typeof notificationSchema>;

/**
 * The groups of the inbox, in the order the inbox shows them: what waits for
 * the person's decision or answer first, closed work last, the other
 * activity between them.
 */
export const INBOX_GROUPS = [
  { key: "needs", label: "Needs you" },
  { key: "updates", label: "Updates" },
  { key: "done", label: "Done" },
] as const;
export type InboxGroup = (typeof INBOX_GROUPS)[number]["key"];

/** The inbox group of a row. */
export function inboxGroupOf(n: Notification): InboxGroup {
  const t = n.task;
  if (t.status === "done" || t.status === "canceled" || t.roomStatus === "done") return "done";
  if (t.roomStatus === "needs_input" || t.roomStatus === "error") return "needs";
  return "updates";
}

export const inboxCountSchema = z.object({
  unread: z.number().int(),
  needsInput: z.number().int(),
});
export type InboxCount = z.infer<typeof inboxCountSchema>;

// ── Bot Charter & Durable Memory ────────────────────────────────────────────
export const BOT_ONBOARDING_STATES = ["pending", "greeted", "done"] as const;
export type BotOnboardingState = (typeof BOT_ONBOARDING_STATES)[number];

export const EVENT_WAIT_KINDS = ["event", "watch_pr"] as const;
export type EventWaitKind = (typeof EVENT_WAIT_KINDS)[number];

export const EVENT_WAIT_STATUSES = ["active", "fired", "expired", "canceled"] as const;
export type EventWaitStatus = (typeof EVENT_WAIT_STATUSES)[number];

export const eventWaitSchema = z.object({
  id: z.string(),
  projectId: z.string(),
  taskId: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  kind: z.enum(EVENT_WAIT_KINDS).catch("event"),
  eventPattern: z.string(),
  filter: z
    .record(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? {}),
  instruction: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  deadlineAt: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  status: z.enum(EVENT_WAIT_STATUSES).catch("active"),
  maxAttempts: z.number().int().optional().default(1),
  attemptCount: z.number().int().optional().default(0),
  lastEventSummary: z
    .string()
    .optional()
    .transform((v) => v ?? ""),
  createdRole: z
    .string()
    .optional()
    .transform((v) => v ?? "user"),
  createdBy: z
    .string()
    .nullable()
    .optional()
    .transform((v) => v ?? null),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type EventWait = z.infer<typeof eventWaitSchema>;

export const botCharterSchema = z.object({
  projectId: z.string(),
  purpose: z.string().optional().transform((v) => v ?? ""),
  howIWork: z.string().optional().transform((v) => v ?? ""),
  neverRules: z.string().optional().transform((v) => v ?? ""),
  trustedGithubLogins: z
    .array(z.string())
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  version: z.number().int().optional().transform((v) => v ?? 1),
  onboardingState: z.enum(BOT_ONBOARDING_STATES).catch("done"),
  updatedAt: z.string().nullable().optional().transform((v) => v ?? null),
  updatedBy: z.string().nullable().optional().transform((v) => v ?? null),
});
export type BotCharter = z.infer<typeof botCharterSchema>;

export const botMemoryFactSchema = z.object({
  id: z.string(),
  projectId: z.string(),
  content: z.string(),
  sourceRef: z.string().optional().transform((v) => v ?? ""),
  createdByRole: z.string().optional().transform((v) => v ?? "user"),
  createdById: z.string().nullable().optional().transform((v) => v ?? null),
  createdAt: z.string(),
  updatedAt: z.string(),
  forgottenAt: z.string().nullable().optional().transform((v) => v ?? null),
  forgottenBy: z.string().optional().transform((v) => v ?? ""),
});
export type BotMemoryFact = z.infer<typeof botMemoryFactSchema>;

export const botMemoryTopicSummarySchema = z.object({
  slug: z.string(),
  title: z.string(),
  updatedAt: z.string(),
});
export type BotMemoryTopicSummary = z.infer<typeof botMemoryTopicSummarySchema>;

export const botMemoryTopicSchema = z.object({
  id: z.string(),
  projectId: z.string(),
  slug: z.string(),
  title: z.string(),
  content: z.string(),
  sourceRef: z.string().optional().transform((v) => v ?? ""),
  createdByRole: z.string().optional().transform((v) => v ?? "user"),
  createdById: z.string().nullable().optional().transform((v) => v ?? null),
  createdAt: z.string(),
  updatedAt: z.string(),
});
export type BotMemoryTopic = z.infer<typeof botMemoryTopicSchema>;

export const botMemoryMatchSchema = z.object({
  kind: z.enum(["fact", "topic", "task"]).catch("fact"),
  id: z.string(),
  ref: z.string(),
  title: z.string().optional().transform((v) => v ?? ""),
  snippet: z.string().optional().transform((v) => v ?? ""),
  updatedAt: z.string(),
});
export type BotMemoryMatch = z.infer<typeof botMemoryMatchSchema>;

export const botMemorySnapshotSchema = z.object({
  version: z.number().int().optional().transform((v) => v ?? 0),
  facts: z.array(botMemoryFactSchema).optional().transform((v) => v ?? []),
  topics: z.array(botMemoryTopicSummarySchema).optional().transform((v) => v ?? []),
  matches: z.array(botMemoryMatchSchema).optional().transform((v) => v ?? []),
});
export type BotMemorySnapshot = z.infer<typeof botMemorySnapshotSchema>;

export const botSettingsSchema = z.object({
  projectId: z.string(),
  codeWorkMode: z.enum(["delegate", "direct"]).catch("delegate"),
  askMode: z.enum(["structured", "chat"]).catch("structured"),
  defaultModel: z.string().optional().transform((v) => v ?? ""),
  defaultThinkingLevel: z.string().optional().transform((v) => v ?? ""),
  updatedAt: z.string().nullable().optional().transform((v) => v ?? null),
});
export type BotSettings = z.infer<typeof botSettingsSchema>;

export const botWorkItemSchema = z.object({
  taskId: z.string(),
  identifier: z.string(),
  title: z.string(),
  state: z.string().optional().transform((v) => v ?? ""),
  status: z.string().optional().transform((v) => v ?? ""),
  roomStatus: roomStatusSchema,
  role: z.string().optional().transform((v) => v ?? ""),
  jobId: z.string().optional().transform((v) => v ?? ""),
  jobStatus: z.string().optional().transform((v) => v ?? ""),
  agentId: z.string().optional().transform((v) => v ?? ""),
  agentName: z.string().optional().transform((v) => v ?? ""),
  branch: z.string().optional().transform((v) => v ?? ""),
  prNumber: z.number().int().optional().default(0),
  prUrl: z.string().optional().transform((v) => v ?? ""),
  prState: z.string().optional().transform((v) => v ?? ""),
  updatedAt: z.string(),
});
export type BotWorkItem = z.infer<typeof botWorkItemSchema>;

export const botChatSchema = z.object({
  id: z.string(),
  projectId: z.string(),
  title: z.string(),
  status: z.enum(["open", "closed"]).catch("open"),
  resultsTo: z.enum(["none", "channel"]).catch("none"),
  working: z.boolean().optional().default(false),
  botStatus: botStatusSchema.optional().transform((v) => v ?? "idle"),
  lastAsk: z.string().optional().transform((v) => v ?? ""),
  lastSaid: z.string().optional().transform((v) => v ?? ""),
  createdBy: z.string().nullable().optional().transform((v) => v ?? null),
  createdAt: z.string(),
  updatedAt: z.string(),
  closedAt: z.string().nullable().optional().transform((v) => v ?? null),
});
export type BotChat = z.infer<typeof botChatSchema>;

export const mutedThreadSchema = z.object({
  id: z.string(),
  teamId: z.string(),
  projectId: z.string().nullable().optional().transform((v) => v ?? null),
  source: z.string(),
  externalChatId: z.string(),
  threadId: z.string().optional().transform((v) => v ?? ""),
  reason: z.string().optional().transform((v) => v ?? ""),
  mutedByRole: z.string().optional().transform((v) => v ?? "bot"),
  createdAt: z.string(),
});
export type MutedThread = z.infer<typeof mutedThreadSchema>;

// ── Proactive Look-Around, Suggestions & Cross-Bot Mail ─────────────────────

export const lookAroundSettingsSchema = z.object({
  projectId: z.string(),
  enabled: z.boolean().optional().default(false),
  intervalMin: z.number().int().optional().default(1440),
  focus: z.string().optional().transform((v) => v ?? ""),
  lastAt: z.string().nullable().optional().transform((v) => v ?? null),
  nextAt: z.string().nullable().optional().transform((v) => v ?? null),
});
export type LookAroundSettings = z.infer<typeof lookAroundSettingsSchema>;

export const proposedTaskSchema = z.object({
  title: z.string().optional().transform((v) => v ?? ""),
  description: z.string().optional().transform((v) => v ?? ""),
  priority: z.number().int().optional().default(0),
  doneMeans: z.string().optional().transform((v) => v ?? ""),
  stateName: z.string().optional().transform((v) => v ?? ""),
});
export type ProposedTask = z.infer<typeof proposedTaskSchema>;

export const botSuggestionSchema = z.object({
  id: z.string(),
  projectId: z.string(),
  dedupeKey: z.string(),
  title: z.string(),
  rationale: z.string().optional().transform((v) => v ?? ""),
  proposedTask: proposedTaskSchema.optional().default({}),
  status: z.enum(["open", "accepted", "dismissed", "snoozed"]).catch("open"),
  taskId: z.string().nullable().optional().transform((v) => v ?? null),
  snoozedUntil: z.string().nullable().optional().transform((v) => v ?? null),
  decidedBy: z.string().nullable().optional().transform((v) => v ?? null),
  decidedAt: z.string().nullable().optional().transform((v) => v ?? null),
  createdAt: z.string(),
});
export type BotSuggestion = z.infer<typeof botSuggestionSchema>;

export const teamBotSchema = z.object({
  projectId: z.string(),
  projectKey: z.string(),
  projectName: z.string(),
  agentId: z.string(),
  agentName: z.string().optional().transform((v) => v ?? ""),
  purpose: z.string().optional().transform((v) => v ?? ""),
  status: z.string().optional().transform((v) => v ?? "idle"),
});
export type TeamBot = z.infer<typeof teamBotSchema>;

export const mailReplySchema = z.object({
  body: z.string(),
  byRole: z.string(),
  byUserId: z.string().nullable().optional().transform((v) => v ?? null),
  createdAt: z.string(),
});
export type MailReply = z.infer<typeof mailReplySchema>;

export const agentMailSchema = z.object({
  id: z.string(),
  teamId: z.string(),
  kind: z.enum(["handoff", "question", "status"]),
  fromRole: z.string(),
  fromProjectId: z.string().nullable().optional().transform((v) => v ?? null),
  fromTaskId: z.string().nullable().optional().transform((v) => v ?? null),
  fromUserId: z.string().nullable().optional().transform((v) => v ?? null),
  toProjectId: z.string().nullable().optional().transform((v) => v ?? null),
  toChatId: z.string().nullable().optional().transform((v) => v ?? null),
  toTaskId: z.string().nullable().optional().transform((v) => v ?? null),
  subject: z.string().optional().transform((v) => v ?? ""),
  body: z.string(),
  status: z.enum(["open", "replied", "closed"]).catch("open"),
  replies: z.array(mailReplySchema).optional().default([]),
  createdAt: z.string(),
  repliedAt: z.string().nullable().optional().transform((v) => v ?? null),
});
export type AgentMail = z.infer<typeof agentMailSchema>;
