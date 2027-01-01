import { z } from "zod";
import { openStream, type StreamHandle, type StreamHandlers, type StreamPolicy } from "./stream";
import {
  agentEnvSchema,
  agentJobSchema,
  agentSchema,
  agentUsageSchema,
  attachmentSchema,
  authResponseSchema,
  authStatusSchema,
  googleConfigSchema,
  chatMessageSchema,
  chatSessionSchema,
  labelSchema,
  larkBindingSchema,
  memberSchema,
  joinLinkSchema,
  joinLinkInfoSchema,
  pendingTaskSchema,
  pullRequestSchema,
  projectRepoSchema,
  projectResourceSchema,
  projectSchema,
  projectStateSchema,
  projectWorkflowSchema,
  roomEventSchema,
  channelEventSchema,
  channelRouteResultSchema,
  projectBotSchema,
  botOutputSchema,
  lookAroundSettingsSchema,
  botSuggestionSchema,
  teamBotSchema,
  agentMailSchema,
  type ChannelEvent,
  type ChannelReplyRef,
  type ChannelRouteResult,
  type ProjectBot,
  type BotOutput,
  type LookAroundSettings,
  type BotSuggestion,
  type ProposedTask,
  type TeamBot,
  type AgentMail,
  roomSchema,
  runtimeSchema,
  connectCodeSchema,
  sendChatMessageResponseSchema,
  settingsSchema,
  skillSchema,
  githubConnectionSchema,
  taskMessageSchema,
  taskSchema,
  teamSchema,
  userSchema,
  workflowSchema,
  workflowValidationSchema,
  type Agent,
  type AgentJob,
  type AgentVisibility,
  type AgentUsage,
  type Attachment,
  type AuthResponse,
  type AuthStatus,
  type GoogleConfig,
  type ChatMessage,
  type ChatSession,
  type Label,
  type LarkBinding,
  type Member,
  type JoinLink,
  type JoinLinkInfo,
  type JoinLinkRole,
  type PendingTask,
  type Priority,
  type PRMergePolicy,
  type Project,
  type ProjectRepo,
  type ProjectResource,
  type ProjectResourceKind,
  type ResourceExecutionMode,
  type ProjectState,
  type ProjectWorkflow,
  type PullRequest,
  type Room,
  type RoomEvent,
  type RoomResolveAction,
  type Runtime,
  type ConnectCode,
  type SendChatMessageResponse,
  type Settings,
  type Skill,
  scheduleSchema,
  scheduleRunSchema,
  type Schedule,
  type ScheduleMode,
  type ScheduleRun,
  wakeupSchema,
  type Wakeup,
  type GitHubConnection,
  type Task,
  type Team,
  type TaskMessage,
  type TaskStatus,
  type Theme,
  type User,
  type Workflow,
  type WorkflowDefinition,
  type WorkflowValidation,
  type TeamRole,
  notificationSchema,
  inboxCountSchema,
  type Notification,
  type InboxCount,
  botCharterSchema,
  botMemoryFactSchema,
  botMemoryTopicSchema,
  botMemorySnapshotSchema,
  botSettingsSchema,
  botWorkItemSchema,
  botChatSchema,
  mutedThreadSchema,
  eventWaitSchema,
  type BotCharter,
  type BotMemoryFact,
  type BotMemoryTopic,
  type BotMemorySnapshot,
  type BotSettings,
  type BotWorkItem,
  type BotChat,
  type MutedThread,
  type EventWait,
  type QuestionAnswerInput,
} from "./schemas";

export interface UpdateSettingsInput {
  theme?: Theme;
  language?: string | null;
  timezone?: string | null;
  displayName?: string;
  avatarUrl?: string | null;
  profileDescription?: string;
  preferences?: Record<string, unknown>;
}

export interface CreateLarkBindingInput {
  name?: string;
  appId: string;
  appSecret: string;
  verificationToken: string;
  encryptKey?: string;
  defaultChatId?: string;
  region?: "feishu" | "lark";
  agentId?: string | null;
  projectId?: string | null;
}

export interface UpdateLarkBindingInput {
  name?: string;
  agentId?: string | null;
  projectId?: string | null;
}

const roomReceiptSchema = z.object({
  accepted: z.boolean(),
  event: roomEventSchema.nullable().optional(),
});

const chatReceiptSchema = z.object({
  accepted: z.boolean(),
  messageId: z.string().optional(),
  taskId: z.string().optional(),
  createdAt: z.string().optional(),
});

const channelReceiptSchema = z.object({
  accepted: z.boolean(),
  event: channelEventSchema.nullable().optional(),
});

export class ApiError extends Error {
  readonly status: number;
  readonly body: unknown;

  constructor(status: number, message: string, body?: unknown) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.body = body;
  }
}

/** The header that selects the team of a team-scoped request. */
export const TEAM_HEADER = "X-Cotask-Team";

export interface ApiClientOptions {
  baseUrl: string;
  getToken?: () => string | null;
  /**
   * The id or slug of the team of the requests. Team-scoped routes need it;
   * the routes of the user ignore it.
   */
  getTeam?: () => string | null;
  /** Optional fetch override (for testing). Defaults to global fetch. */
  fetch?: typeof fetch;
  /**
   * Invoked when a request of the current login returns 401 (ADR 0017). A
   * 401 for a token that is no longer current, such as a late answer to a
   * request of an earlier login, is not reported. The handler should clear
   * the token, so further 401s of the same login are not reported either.
   */
  onUnauthorized?: () => void;
  /** The timing of the event streams; tests shorten it. */
  streamPolicy?: Partial<StreamPolicy>;
}

export interface CreateProjectInput {
  key?: string;
  name: string;
  description?: string;
  color?: string;
  icon?: string;
  /** owner/name on GitHub, an https or an ssh URL of a git repository. */
  repoUrl?: string;
  repoBranch?: string;
  prMergePolicy?: PRMergePolicy;
}

export interface UpdateProjectInput {
  name?: string;
  description?: string;
  color?: string;
  icon?: string;
  status?: "active" | "archived";
  /** An empty string removes the owner. */
  ownerAgentId?: string;
  ownerMayMerge?: boolean;
  /** An empty string removes the bot. Only an owner or an admin sets it. */
  botAgentId?: string;
  /** An empty string removes the repository. */
  repoUrl?: string;
  repoBranch?: string;
  prMergePolicy?: PRMergePolicy;
}

export interface CreateProjectResourceInput {
  kind: ProjectResourceKind;
  name: string;
  repoUrl?: string;
  baseBranch?: string;
  sparsePaths?: string[];
  daemonId?: string;
  localPath?: string;
  executionMode?: ResourceExecutionMode;
  isPrimary?: boolean;
  position?: number;
}

export interface UpdateProjectResourceInput {
  name?: string;
  repoUrl?: string;
  baseBranch?: string;
  sparsePaths?: string[];
  daemonId?: string;
  localPath?: string;
  executionMode?: ResourceExecutionMode;
  isPrimary?: boolean;
  position?: number;
}

export interface CreateTaskInput {
  title: string;
  description?: string;
  doneMeans?: string;
  waitingNote?: string;
  status?: TaskStatus;
  /** A state of the project. It wins over status. */
  stateId?: string;
  priority?: Priority;
  projectId?: string | null;
  /** The parent task; the new task is a sub-task of it. */
  parentId?: string | null;
  assigneeId?: string | null;
  assigneeAgentId?: string | null;
  closeOnMerge?: boolean | null;
  estimate?: number | null;
  dueDate?: string | null;
  labelIds?: string[];
}

export interface UpdateTaskInput {
  title?: string;
  description?: string;
  doneMeans?: string;
  waitingNote?: string;
  expectedVersion?: number;
  force?: boolean;
  checkBlockers?: boolean;
  closeReason?: string;
  status?: TaskStatus;
  /** A state of the task's project. It wins over status. */
  stateId?: string;
  priority?: Priority;
  /** null clears the project. */
  projectId?: string | null;
  /** null clears the assignee. */
  assigneeId?: string | null;
  /** null clears the directly assigned agent. */
  assigneeAgentId?: string | null;
  /** null inherits the project PR merge policy. */
  closeOnMerge?: boolean | null;
  /** null clears the estimate. */
  estimate?: number | null;
  /** null clears the due date. */
  dueDate?: string | null;
  position?: number;
  labelIds?: string[];
}

export type TaskSortBy = "position" | "created" | "updated" | "priority" | "title";
export type SortDir = "asc" | "desc";

export interface TaskFilter {
  status?: TaskStatus[];
  priority?: Priority[];
  projectId?: string;
  noProject?: boolean;
  assigneeId?: string;
  assigneeAgentId?: string;
  /** Only the sub-tasks of this task. */
  parentId?: string;
  /** Label IDs (ANY match). */
  label?: string[];
  search?: string;
  sortBy?: TaskSortBy;
  sortDir?: SortDir;
  limit?: number;
  offset?: number;
}

/**
 * The fields of a state that a person sets. Absent fields stay unchanged; an
 * empty string clears a field of the state table line.
 */
export interface UpdateStateInput {
  name?: string;
  category?: TaskStatus;
  position?: number;
  handler?: string;
  agentId?: string;
  skillId?: string;
  nextStateId?: string;
  backStateId?: string;
}

export interface ScheduleTriggerInput {
  cron: string;
  timezone: string;
  enabled?: boolean;
}

export interface ScheduleInput {
  name?: string;
  instructions?: string;
  initialStateId?: string | null;
  titleTemplate?: string;
  agentId?: string | null;
  precheckCmd?: string;
  precheckTimeoutSec?: number;
  runsIn?: string;
  resultsTo?: string;
  /** Replaces all the triggers. */
  triggers?: ScheduleTriggerInput[];
  status?: "active" | "paused";
}

export interface CreateScheduleInput extends ScheduleInput {
  projectId: string;
  name: string;
  /** create_task (default) or run_only, which wakes the bot of the project. */
  mode?: ScheduleMode;
  triggers: ScheduleTriggerInput[];
}

/** A new wakeup: at for once, or cron with until (and a time zone). */
export interface WakeupInput {
  instruction?: string;
  at?: string;
  cron?: string;
  timezone?: string;
  until?: string;
}

export interface SkillInput {
  name?: string;
  description?: string;
  content?: string;
}

/** A workflow as YAML with its prompt files, or as the canonical definition. */
export interface SaveWorkflowInput {
  slug?: string;
  yaml?: string;
  prompts?: Record<string, string>;
  definition?: WorkflowDefinition;
}

export interface ProjectWorkflowInput {
  roleAgents?: Record<string, string>;
  inputs?: Record<string, unknown>;
}

/** The fields of an agent that a person sets. Absent fields stay unchanged. */
export interface AgentInput {
  name?: string;
  description?: string;
  instructions?: string;
  runtimeId?: string;
  model?: string;
  thinkingLevel?: string;
  customArgs?: string[];
  maxConcurrentTasks?: number;
  visibility?: AgentVisibility;
}

export interface CreateLabelInput {
  name: string;
  color?: string;
}

export interface ChannelReplyInput {
  projectId?: string;
  seq: number;
  part?: number;
}

export interface ChooseChannelRouteInput {
  sourceSeq: number;
  part?: number;
  target: string;
}

function serializeChannelReplyTo(
  projectId: string,
  replyTo: ChannelReplyInput | null | undefined,
  chatId?: string,
): ChannelReplyRef | undefined {
  // Quoted replies are scoped to the Home Channel; topic chats ignore replyTo.
  if (!replyTo || chatId) return undefined;
  return {
    projectId: replyTo.projectId ?? projectId,
    seq: replyTo.seq,
    ...(replyTo.part != null && replyTo.part > 0 ? { part: replyTo.part } : {}),
  };
}

/**
 * Validate a JSON value against a schema, falling back to the raw value (cast)
 * on drift rather than crashing the app. Logs a warning when validation fails.
 */
function parseOrWarn<S extends z.ZodTypeAny>(
  schema: S,
  value: unknown,
  context: string,
): z.output<S> {
  const result = schema.safeParse(value);
  if (result.success) return result.data;
  // eslint-disable-next-line no-console
  console.warn(`[@cotask/core] response validation drift in ${context}:`, result.error.issues);
  return value as z.output<S>;
}

export class ApiClient {
  private readonly baseUrl: string;
  private readonly getToken: () => string | null;
  private readonly getTeam: () => string | null;
  private readonly fetchImpl: typeof fetch;
  private readonly onUnauthorized?: () => void;
  private readonly streamPolicy?: Partial<StreamPolicy>;

  constructor(opts: ApiClientOptions) {
    this.baseUrl = opts.baseUrl.replace(/\/+$/, "");
    this.getToken = opts.getToken ?? (() => null);
    this.getTeam = opts.getTeam ?? (() => null);
    this.fetchImpl = opts.fetch ?? globalThis.fetch.bind(globalThis);
    this.onUnauthorized = opts.onUnauthorized;
    this.streamPolicy = opts.streamPolicy;
  }

  /** Reports a 401 only when the token that got it is still the current one. */
  private unauthorized(token: string | null): void {
    if (token && this.getToken() === token) this.onUnauthorized?.();
  }

  private headers(): Record<string, string> {
    const headers: Record<string, string> = {};
    const token = this.getToken();
    if (token) headers["Authorization"] = `Bearer ${token}`;
    const team = this.getTeam();
    if (team) headers[TEAM_HEADER] = team;
    return headers;
  }

  /** Follows a server-sent events stream of the API (ADR 0017). */
  private stream(path: string, handlers: StreamHandlers): StreamHandle {
    const url = new URL(`${this.baseUrl}${path}`, globalThis.location?.origin ?? "http://localhost").toString();
    return openStream(
      {
        url,
        headers: () => this.headers(),
        fetch: this.fetchImpl,
        onUnauthorized: (token) => this.unauthorized(token),
        policy: this.streamPolicy,
      },
      handlers,
    );
  }

  private async request<T>(
    method: string,
    path: string,
    schema: z.ZodType<T, z.ZodTypeDef, unknown> | null,
    body?: unknown,
  ): Promise<T> {
    const headers = this.headers();
    const token = this.getToken();

    let payload: BodyInit | undefined;
    if (typeof FormData !== "undefined" && body instanceof FormData) {
      // The browser sets the content type with the boundary of the form.
      payload = body;
    } else if (body !== undefined) {
      headers["Content-Type"] = "application/json";
      payload = JSON.stringify(body);
    }

    const res = await this.fetchImpl(`${this.baseUrl}${path}`, {
      method,
      headers,
      body: payload,
    });

    if (res.status === 401) {
      this.unauthorized(token);
    }

    if (res.status === 204) {
      return undefined as T;
    }

    let json: unknown = null;
    const text = await res.text();
    if (text) {
      try {
        json = JSON.parse(text);
      } catch {
        json = text;
      }
    }

    if (!res.ok) {
      const message =
        json && typeof json === "object" && "error" in json && typeof (json as { error: unknown }).error === "string"
          ? (json as { error: string }).error
          : res.statusText || `Request failed with status ${res.status}`;
      throw new ApiError(res.status, message, json);
    }

    if (schema === null) {
      return undefined as T;
    }

    return parseOrWarn(schema, json, `${method} ${path}`);
  }

  /** A browser load (an image, an event stream) cannot set a header. */
  private setTeamParam(u: URL): void {
    const team = this.getTeam();
    if (team) u.searchParams.set("team", team);
  }

  // ---- health ----
  health(): Promise<{ status: string }> {
    return this.request("GET", "/health", z.object({ status: z.string() }));
  }

  // ---- auth ----
  readonly auth = {
    status: (): Promise<AuthStatus> =>
      this.request("GET", "/auth/status", authStatusSchema),
    /** A valid joinCode signs up when the policy does not, and joins its team. */
    register: (input: {
      email: string;
      password: string;
      name: string;
      joinCode?: string;
    }): Promise<AuthResponse> =>
      this.request("POST", "/auth/register", authResponseSchema, input),
    login: (input: { email: string; password: string }): Promise<AuthResponse> =>
      this.request("POST", "/auth/login", authResponseSchema, input),
    me: (): Promise<User> => this.request("GET", "/auth/me", userSchema),
    /** Null when Google sign-in is off on the server. */
    googleConfig: async (): Promise<GoogleConfig | null> => {
      try {
        return await this.request("GET", "/auth/google/config", googleConfigSchema);
      } catch (err) {
        if (err instanceof ApiError && err.status === 404) return null;
        throw err;
      }
    },
    /**
     * Signs in with a Google ID token. A new person signs up under the
     * policy, or with a valid joinCode, as for register.
     */
    google: (input: { idToken: string; joinCode?: string }): Promise<AuthResponse> =>
      this.request("POST", "/auth/google", authResponseSchema, input),
  };

  // ---- teams ----
  readonly teams = {
    list: (): Promise<Team[]> => this.request("GET", "/teams", z.array(teamSchema)),
    create: (input: { name: string; slug?: string }): Promise<Team> =>
      this.request("POST", "/teams", teamSchema, input),
    get: (idOrSlug: string): Promise<Team> =>
      this.request("GET", `/teams/${encodeURIComponent(idOrSlug)}`, teamSchema),
    update: (id: string, input: { name?: string; slug?: string }): Promise<Team> =>
      this.request("PATCH", `/teams/${encodeURIComponent(id)}`, teamSchema, input),
    delete: (id: string): Promise<void> =>
      this.request("DELETE", `/teams/${encodeURIComponent(id)}`, null),
    members: (idOrSlug: string): Promise<Member[]> =>
      this.request("GET", `/teams/${encodeURIComponent(idOrSlug)}/members`, z.array(memberSchema)),
    setRole: (id: string, userId: string, role: TeamRole): Promise<Member> =>
      this.request(
        "PATCH",
        `/teams/${encodeURIComponent(id)}/members/${encodeURIComponent(userId)}`,
        memberSchema,
        { role },
      ),
    removeMember: (id: string, userId: string): Promise<void> =>
      this.request("DELETE", `/teams/${encodeURIComponent(id)}/members/${encodeURIComponent(userId)}`, null),
    leave: (id: string): Promise<void> =>
      this.request("POST", `/teams/${encodeURIComponent(id)}/leave`, null),
    joinLinks: (id: string): Promise<JoinLink[]> =>
      this.request("GET", `/teams/${encodeURIComponent(id)}/join-links`, z.array(joinLinkSchema)),
    createJoinLink: (
      id: string,
      input: { role: JoinLinkRole; expiresAt?: string; maxUses?: number },
    ): Promise<JoinLink> =>
      this.request("POST", `/teams/${encodeURIComponent(id)}/join-links`, joinLinkSchema, input),
    disableJoinLink: (id: string, linkId: string): Promise<JoinLink> =>
      this.request(
        "POST",
        `/teams/${encodeURIComponent(id)}/join-links/${encodeURIComponent(linkId)}/disable`,
        joinLinkSchema,
      ),
  };

  // ---- join links ----
  readonly join = {
    /** Public: the team and the role of a valid link. */
    get: (code: string): Promise<JoinLinkInfo> =>
      this.request("GET", `/join/${encodeURIComponent(code)}`, joinLinkInfoSchema),
    /** Makes the caller a member of the team of the link; returns the team. */
    accept: (code: string): Promise<Team> =>
      this.request("POST", `/join/${encodeURIComponent(code)}`, teamSchema),
  };

  // ---- users ----
  readonly users = {
    list: (): Promise<User[]> =>
      this.request("GET", "/users", z.array(userSchema)),
  };

  // ---- projects ----
  readonly projects = {
    list: (includeArchived = false): Promise<Project[]> =>
      this.request(
        "GET",
        `/projects${includeArchived ? "?includeArchived=true" : ""}`,
        z.array(projectSchema),
      ),
    create: (input: CreateProjectInput): Promise<Project> =>
      this.request("POST", "/projects", projectSchema, input),
    get: (id: string): Promise<Project> =>
      this.request("GET", `/projects/${encodeURIComponent(id)}`, projectSchema),
    update: (id: string, input: UpdateProjectInput): Promise<Project> =>
      this.request("PATCH", `/projects/${encodeURIComponent(id)}`, projectSchema, input),
    delete: (id: string): Promise<void> =>
      this.request("DELETE", `/projects/${encodeURIComponent(id)}`, null),
    /** Follows the changes of the projects of the team (`bot_status`). */
    stream: (handlers: StreamHandlers): StreamHandle => this.stream("/projects/stream", handlers),

    states: (id: string): Promise<ProjectState[]> =>
      this.request("GET", `/projects/${encodeURIComponent(id)}/states`, z.array(projectStateSchema)),
    createState: (
      id: string,
      input: { name: string; category: TaskStatus; position?: number },
    ): Promise<ProjectState> =>
      this.request("POST", `/projects/${encodeURIComponent(id)}/states`, projectStateSchema, input),

    workflows: (id: string): Promise<ProjectWorkflow[]> =>
      this.request("GET", `/projects/${encodeURIComponent(id)}/workflows`, z.array(projectWorkflowSchema)),
    /** Enables a workflow in the project, or updates its bindings. */
    setWorkflow: (id: string, workflowId: string, input: ProjectWorkflowInput): Promise<ProjectWorkflow[]> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(id)}/workflows/${encodeURIComponent(workflowId)}`,
        z.array(projectWorkflowSchema),
        input,
      ),
    removeWorkflow: (id: string, workflowId: string): Promise<void> =>
      this.request(
        "DELETE",
        `/projects/${encodeURIComponent(id)}/workflows/${encodeURIComponent(workflowId)}`,
        null,
      ),
    /** Adds the template workflows and their states to the project. */
    installTemplates: (id: string, agentId?: string): Promise<ProjectWorkflow[]> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(id)}/workflows/install-templates`,
        z.array(projectWorkflowSchema),
        { agentId: agentId ?? "" },
      ),

    /** Installs the standard state table and makes the agent the owner. */
    installTable: (id: string, agentId: string): Promise<ProjectState[]> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(id)}/table/install`,
        z.array(projectStateSchema),
        { agentId },
      ),

    repos: (id: string): Promise<ProjectRepo[]> =>
      this.request("GET", `/projects/${encodeURIComponent(id)}/repos`, z.array(projectRepoSchema)),
    /** Sets the path on the machine of the caller. An empty root removes it. */
    setRepo: (
      id: string,
      input: { daemonId: string; root: string; baseBranch?: string },
    ): Promise<ProjectRepo[]> =>
      this.request("POST", `/projects/${encodeURIComponent(id)}/repos`, z.array(projectRepoSchema), input),

    resources: (id: string): Promise<ProjectResource[]> =>
      this.request("GET", `/projects/${encodeURIComponent(id)}/resources`, z.array(projectResourceSchema)),
    createResource: (
      id: string,
      input: CreateProjectResourceInput,
    ): Promise<ProjectResource> =>
      this.request("POST", `/projects/${encodeURIComponent(id)}/resources`, projectResourceSchema, input),
    updateResource: (
      id: string,
      resourceId: string,
      input: UpdateProjectResourceInput,
    ): Promise<ProjectResource> =>
      this.request(
        "PATCH",
        `/projects/${encodeURIComponent(id)}/resources/${encodeURIComponent(resourceId)}`,
        projectResourceSchema,
        input,
      ),
    deleteResource: (id: string, resourceId: string): Promise<void> =>
      this.request(
        "DELETE",
        `/projects/${encodeURIComponent(id)}/resources/${encodeURIComponent(resourceId)}`,
        null,
      ),
  };

  // ---- states ----
  readonly states = {
    /** Every state of every project, for views that show more than one. */
    list: (): Promise<ProjectState[]> =>
      this.request("GET", "/states", z.array(projectStateSchema)),
    update: (id: string, input: UpdateStateInput): Promise<ProjectState> =>
      this.request("PATCH", `/states/${encodeURIComponent(id)}`, projectStateSchema, input),
    delete: (id: string): Promise<void> =>
      this.request("DELETE", `/states/${encodeURIComponent(id)}`, null),
  };

  // ---- GitHub ----
  readonly github = {
    get: (): Promise<GitHubConnection> =>
      this.request("GET", "/github", githubConnectionSchema),
  };

  // ---- schedules ----
  readonly schedules = {
    list: (opts: { projectId?: string; archived?: boolean } = {}): Promise<Schedule[]> => {
      const q = new URLSearchParams();
      if (opts.projectId) q.set("projectId", opts.projectId);
      if (opts.archived) q.set("archived", "true");
      const qs = q.toString();
      return this.request("GET", `/schedules${qs ? `?${qs}` : ""}`, z.array(scheduleSchema));
    },
    get: (id: string): Promise<Schedule> =>
      this.request("GET", `/schedules/${encodeURIComponent(id)}`, scheduleSchema),
    create: (input: CreateScheduleInput): Promise<Schedule> =>
      this.request("POST", "/schedules", scheduleSchema, input),
    update: (id: string, input: ScheduleInput): Promise<Schedule> =>
      this.request("PATCH", `/schedules/${encodeURIComponent(id)}`, scheduleSchema, input),
    /** Archives the schedule: it stops, and its runs stay. */
    archive: (id: string): Promise<void> =>
      this.request("DELETE", `/schedules/${encodeURIComponent(id)}`, null),
    /** Runs the schedule now; a paused schedule runs too. */
    run: (id: string): Promise<ScheduleRun> =>
      this.request("POST", `/schedules/${encodeURIComponent(id)}/run`, scheduleRunSchema),
    runs: (id: string, limit = 20): Promise<ScheduleRun[]> =>
      this.request("GET", `/schedules/${encodeURIComponent(id)}/runs?limit=${limit}`, z.array(scheduleRunSchema)),
    /** The next run times of a cron expression; a 400 names what is wrong with it. */
    preview: (cron: string, timezone: string, count = 3): Promise<string[]> =>
      this.request(
        "GET",
        `/schedules/preview?${new URLSearchParams({ cron, timezone, count: String(count) })}`,
        z.object({ times: z.array(z.string()) }),
      ).then((r) => r.times),
  };

  // ---- wakeups of tasks ----
  readonly wakeups = {
    /** The active wakeups of a task; with all, also those that fired or were canceled. */
    list: (taskId: string, all = false): Promise<Wakeup[]> =>
      this.request(
        "GET",
        `/tasks/${encodeURIComponent(taskId)}/wakeups${all ? "?all=true" : ""}`,
        z.array(wakeupSchema),
      ),
    create: (taskId: string, input: WakeupInput): Promise<Wakeup> =>
      this.request("POST", `/tasks/${encodeURIComponent(taskId)}/wakeups`, wakeupSchema, input),
    cancel: (taskId: string, id: string): Promise<Wakeup> =>
      this.request(
        "DELETE",
        `/tasks/${encodeURIComponent(taskId)}/wakeups/${encodeURIComponent(id)}`,
        wakeupSchema,
      ),
  };

  // ---- the inbox ----
  readonly inbox = {
    /** The inbox, newest first; with snoozed, also the snoozed rows. */
    list: (snoozed = false): Promise<Notification[]> =>
      this.request("GET", `/notifications${snoozed ? "?snoozed=true" : ""}`, z.array(notificationSchema)),
    count: (): Promise<InboxCount> => this.request("GET", "/notifications/count", inboxCountSchema),
    read: (id: string): Promise<void> =>
      this.request("POST", `/notifications/${encodeURIComponent(id)}/read`, null),
    unread: (id: string): Promise<void> =>
      this.request("POST", `/notifications/${encodeURIComponent(id)}/unread`, null),
    /** Deletes the row; new activity of the task brings it back. */
    archive: (id: string): Promise<void> =>
      this.request("POST", `/notifications/${encodeURIComponent(id)}/archive`, null),
    /** Hides the row until a time; null ends the snooze. */
    snooze: (id: string, until: string | null): Promise<void> =>
      this.request("POST", `/notifications/${encodeURIComponent(id)}/snooze`, null, { until: until ?? "" }),
    readAll: (): Promise<void> => this.request("POST", "/notifications/read-all", null),
    archiveRead: (): Promise<void> => this.request("POST", "/notifications/archive-read", null),
    subscribed: (taskId: string): Promise<boolean> =>
      this.request(
        "GET",
        `/tasks/${encodeURIComponent(taskId)}/subscription`,
        z.object({ subscribed: z.boolean() }),
      ).then((r) => r.subscribed),
    setSubscribed: (taskId: string, subscribed: boolean): Promise<boolean> =>
      this.request(
        "PUT",
        `/tasks/${encodeURIComponent(taskId)}/subscription`,
        z.object({ subscribed: z.boolean() }),
        { subscribed },
      ).then((r) => r.subscribed),
  };

  // ---- skills ----
  readonly skills = {
    list: (): Promise<Skill[]> =>
      this.request("GET", "/skills", z.array(skillSchema)),
    get: (id: string): Promise<Skill> =>
      this.request("GET", `/skills/${encodeURIComponent(id)}`, skillSchema),
    create: (input: SkillInput & { name: string }): Promise<Skill> =>
      this.request("POST", "/skills", skillSchema, input),
    update: (id: string, input: SkillInput): Promise<Skill> =>
      this.request("PATCH", `/skills/${encodeURIComponent(id)}`, skillSchema, input),
    delete: (id: string): Promise<void> =>
      this.request("DELETE", `/skills/${encodeURIComponent(id)}`, null),
  };

  // ---- workflows ----
  readonly workflows = {
    list: (): Promise<Workflow[]> =>
      this.request("GET", "/workflows", z.array(workflowSchema)),
    get: (idOrSlug: string): Promise<Workflow> =>
      this.request("GET", `/workflows/${encodeURIComponent(idOrSlug)}`, workflowSchema),
    validate: (input: SaveWorkflowInput): Promise<WorkflowValidation> =>
      this.request("POST", "/workflows/validate", workflowValidationSchema, input),
    /** Creates a workflow. The server refuses an invalid definition with 422. */
    create: (input: SaveWorkflowInput & { slug: string }): Promise<Workflow> =>
      this.request("POST", "/workflows", workflowSchema, input),
    /** Adds a version to a workflow when the definition changed. */
    update: (id: string, input: SaveWorkflowInput): Promise<Workflow> =>
      this.request("POST", `/workflows/${encodeURIComponent(id)}`, workflowSchema, input),
    delete: (id: string): Promise<void> =>
      this.request("DELETE", `/workflows/${encodeURIComponent(id)}`, null),
  };

  // ---- the bot and the channel of a project ----
  readonly channel = {
    bot: (projectId: string, chatId?: string): Promise<ProjectBot> =>
      this.request(
        "GET",
        `/projects/${encodeURIComponent(projectId)}/bot${chatId ? `?chatId=${encodeURIComponent(chatId)}` : ""}`,
        projectBotSchema,
      ),
    /** The output of the running turn of the bot so far, for the loading bubble. */
    output: (projectId: string, chatId?: string): Promise<BotOutput> =>
      this.request(
        "GET",
        `/projects/${encodeURIComponent(projectId)}/bot/output${chatId ? `?chatId=${encodeURIComponent(chatId)}` : ""}`,
        botOutputSchema,
      ),
    stop: (projectId: string, jobId: string, chatId?: string): Promise<void> =>
      this.request("POST", `/projects/${encodeURIComponent(projectId)}/bot/stop`, null, {
        jobId,
        ...(chatId ? { chatId } : {}),
      }),
    events: (projectId: string, after = 0, chatId?: string): Promise<ChannelEvent[]> => {
      const params = new URLSearchParams();
      params.set("after", String(after));
      if (chatId) params.set("chatId", chatId);
      return this.request(
        "GET",
        `/projects/${encodeURIComponent(projectId)}/channel?${params.toString()}`,
        z.array(channelEventSchema),
      );
    },
    /** Writes a message; fileIds are files uploaded with `uploadFile` for it. */
    post: (
      projectId: string,
      text: string,
      fileIds: string[] = [],
      chatId?: string,
      replyTo?: ChannelReplyInput | null,
    ): Promise<void> => {
      const ref = serializeChannelReplyTo(projectId, replyTo, chatId);
      return this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/channel/messages`,
        null,
        {
          text,
          ...(fileIds.length > 0 ? { fileIds } : {}),
          ...(chatId ? { chatId } : {}),
          ...(ref ? { replyTo: ref } : {}),
        },
      );
    },
    /**
     * Writes a message once (ADR 0015): the first message of the user with
     * this client id wins, and a repeat returns the same event.
     */
    send: async (
      projectId: string,
      clientId: string,
      text: string,
      fileIds: string[] = [],
      chatId?: string,
      replyTo?: ChannelReplyInput | null,
    ): Promise<ChannelEvent> => {
      const ref = serializeChannelReplyTo(projectId, replyTo, chatId);
      const r = await this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/channel/messages/${encodeURIComponent(clientId)}`,
        channelReceiptSchema,
        {
          text,
          ...(fileIds.length > 0 ? { fileIds } : {}),
          ...(chatId ? { chatId } : {}),
          ...(ref ? { replyTo: ref } : {}),
        },
      );
      if (!r.accepted || !r.event) throw new ApiError(500, "The server did not keep the message.");
      return r.event;
    },
    /** Selects a destination issue (or `"new"`) for a pending channel message part. */
    chooseRoute: (projectId: string, input: ChooseChannelRouteInput): Promise<ChannelRouteResult> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/channel/routes`,
        channelRouteResultSchema,
        {
          sourceSeq: input.sourceSeq,
          ...(input.part != null ? { part: input.part } : {}),
          target: input.target,
        },
      ),
    /** The message of the user with this client id, or null when the server has none. */
    receipt: async (projectId: string, clientId: string, chatId?: string): Promise<ChannelEvent | null> => {
      const r = await this.request(
        "GET",
        `/projects/${encodeURIComponent(projectId)}/channel/messages/${encodeURIComponent(clientId)}${chatId ? `?chatId=${encodeURIComponent(chatId)}` : ""}`,
        channelReceiptSchema,
      );
      if (r.accepted !== (r.event != null)) throw new ApiError(500, "The receipt of the message is not consistent.");
      return r.event ?? null;
    },
    /** Uploads a file for a message of the channel. Its content URL is `attachments.contentUrl`. */
    uploadFile: (projectId: string, file: Blob, name?: string): Promise<Attachment> => {
      const form = new FormData();
      const fileName = name ?? (file instanceof File ? file.name : "file");
      form.append("file", file, fileName);
      return this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/channel/files`,
        attachmentSchema,
        form,
      );
    },
    apply: (projectId: string, seq: number): Promise<void> =>
      this.request("POST", `/projects/${encodeURIComponent(projectId)}/channel/proposals/${seq}/apply`, null),
    dismiss: (projectId: string, seq: number): Promise<void> =>
      this.request("POST", `/projects/${encodeURIComponent(projectId)}/channel/proposals/${seq}/dismiss`, null),
    answer: (projectId: string, answers: QuestionAnswerInput[], chatId?: string): Promise<{ allAnswered: boolean }> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/channel/answer`,
        z.object({ allAnswered: z.boolean() }),
        { answers, ...(chatId ? { chatId } : {}) },
      ),
    settings: (projectId: string): Promise<BotSettings> =>
      this.request("GET", `/projects/${encodeURIComponent(projectId)}/bot/settings`, botSettingsSchema),
    updateSettings: (
      projectId: string,
      input: {
        codeWorkMode?: "delegate" | "direct";
        askMode?: "structured" | "chat";
        defaultModel?: string;
        defaultThinkingLevel?: string;
      },
    ): Promise<BotSettings> =>
      this.request("PATCH", `/projects/${encodeURIComponent(projectId)}/bot/settings`, botSettingsSchema, input),
    work: (projectId: string, includeAll = false): Promise<BotWorkItem[]> =>
      this.request(
        "GET",
        `/projects/${encodeURIComponent(projectId)}/bot/work${includeAll ? "?all=true" : ""}`,
        z.array(botWorkItemSchema),
      ),
    forgetWork: (projectId: string, chatId?: string): Promise<void> =>
      this.request("POST", `/projects/${encodeURIComponent(projectId)}/bot/work/forget`, null, {
        ...(chatId ? { chatId } : {}),
      }),
    chats: (projectId: string, status: "open" | "closed" | "all" = "open"): Promise<BotChat[]> =>
      this.request(
        "GET",
        `/projects/${encodeURIComponent(projectId)}/bot/chats?status=${encodeURIComponent(status)}`,
        z.array(botChatSchema),
      ),
    createChat: (projectId: string, input: { title: string; resultsTo?: "none" | "channel" }): Promise<BotChat> =>
      this.request("POST", `/projects/${encodeURIComponent(projectId)}/bot/chats`, botChatSchema, input),
    closeChat: (projectId: string, chatId: string): Promise<BotChat> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/bot/chats/${encodeURIComponent(chatId)}/close`,
        botChatSchema,
      ),
    openChat: (projectId: string, chatId: string): Promise<BotChat> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/bot/chats/${encodeURIComponent(chatId)}/open`,
        botChatSchema,
      ),
    newChat: (projectId: string, chatId?: string): Promise<void> =>
      this.request("POST", `/projects/${encodeURIComponent(projectId)}/bot/new-chat`, null, {
        ...(chatId ? { chatId } : {}),
      }),
    mutedThreads: (projectId: string): Promise<MutedThread[]> =>
      this.request("GET", `/projects/${encodeURIComponent(projectId)}/bot/muted-threads`, z.array(mutedThreadSchema)),
    muteThread: (
      projectId: string,
      input: { source?: string; externalChatId: string; threadId?: string; reason?: string },
    ): Promise<MutedThread> =>
      this.request("POST", `/projects/${encodeURIComponent(projectId)}/bot/muted-threads`, mutedThreadSchema, input),
    unmuteThread: (projectId: string, mutedId: string): Promise<void> =>
      this.request(
        "DELETE",
        `/projects/${encodeURIComponent(projectId)}/bot/muted-threads/${encodeURIComponent(mutedId)}`,
        null,
      ),
    lookAround: (projectId: string): Promise<LookAroundSettings> =>
      this.request("GET", `/projects/${encodeURIComponent(projectId)}/bot/look-around`, lookAroundSettingsSchema),
    updateLookAround: (
      projectId: string,
      input: { enabled?: boolean; intervalMin?: number; focus?: string },
    ): Promise<LookAroundSettings> =>
      this.request("PATCH", `/projects/${encodeURIComponent(projectId)}/bot/look-around`, lookAroundSettingsSchema, input),
    runLookAround: (projectId: string, focus?: string): Promise<{ status: string; jobId: string }> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/bot/look-around/run`,
        z.object({ status: z.string(), jobId: z.string() }),
        focus ? { focus } : {},
      ),
    suggestions: (
      projectId: string,
      status: "open" | "accepted" | "dismissed" | "snoozed" | "all" = "open",
    ): Promise<BotSuggestion[]> =>
      this.request(
        "GET",
        `/projects/${encodeURIComponent(projectId)}/bot/suggestions?status=${encodeURIComponent(status)}`,
        z.array(botSuggestionSchema),
      ),
    addSuggestion: (
      projectId: string,
      input: { dedupeKey?: string; title: string; rationale?: string; proposedTask?: Partial<ProposedTask> },
    ): Promise<{ suggestion?: BotSuggestion; created: boolean; deduped?: boolean; suppressed?: boolean }> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/bot/suggestions`,
        z.object({
          suggestion: botSuggestionSchema.optional(),
          created: z.boolean(),
          deduped: z.boolean().optional(),
          suppressed: z.boolean().optional(),
        }),
        input,
      ),
    acceptSuggestion: (projectId: string, suggestionId: string): Promise<{ suggestion: BotSuggestion; task: Task }> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/bot/suggestions/${encodeURIComponent(suggestionId)}/accept`,
        z.object({ suggestion: botSuggestionSchema, task: taskSchema }),
      ),
    dismissSuggestion: (projectId: string, suggestionId: string): Promise<BotSuggestion> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/bot/suggestions/${encodeURIComponent(suggestionId)}/dismiss`,
        botSuggestionSchema,
      ),
    snoozeSuggestion: (
      projectId: string,
      suggestionId: string,
      input: { days?: number; until?: string } = { days: 7 },
    ): Promise<BotSuggestion> =>
      this.request(
        "POST",
        `/projects/${encodeURIComponent(projectId)}/bot/suggestions/${encodeURIComponent(suggestionId)}/snooze`,
        botSuggestionSchema,
        input,
      ),
    charter: (projectId: string): Promise<BotCharter> =>
      this.request("GET", `/projects/${encodeURIComponent(projectId)}/bot/charter`, botCharterSchema),
    updateCharter: (
      projectId: string,
      input: { purpose?: string; howIWork?: string; neverRules?: string; trustedGithubLogins?: string[] },
    ): Promise<BotCharter> =>
      this.request("PATCH", `/projects/${encodeURIComponent(projectId)}/bot/charter`, botCharterSchema, input),
    listWaits: (projectId: string, includeAll = false): Promise<EventWait[]> =>
      this.request(
        "GET",
        `/projects/${encodeURIComponent(projectId)}/bot/waits${includeAll ? "?all=true" : ""}`,
        z.array(eventWaitSchema),
      ),
    createWait: (
      projectId: string,
      input: {
        eventPattern: string;
        filter?: Record<string, string>;
        instruction?: string;
        deadlineAt?: string;
        taskId?: string;
      },
    ): Promise<EventWait> =>
      this.request("POST", `/projects/${encodeURIComponent(projectId)}/bot/waits`, eventWaitSchema, input),
    cancelWait: (projectId: string, waitId: string): Promise<void> =>
      this.request("DELETE", `/projects/${encodeURIComponent(projectId)}/bot/waits/${encodeURIComponent(waitId)}`, null),
    memory: (projectId: string, query?: string, limit?: number): Promise<BotMemorySnapshot> => {
      const params = new URLSearchParams();
      if (query) params.set("q", query);
      if (limit != null) params.set("limit", String(limit));
      const qs = params.toString();
      return this.request(
        "GET",
        `/projects/${encodeURIComponent(projectId)}/bot/memory${qs ? `?${qs}` : ""}`,
        botMemorySnapshotSchema,
      );
    },
    addMemoryFact: (projectId: string, content: string, sourceRef?: string): Promise<BotMemoryFact> =>
      this.request("POST", `/projects/${encodeURIComponent(projectId)}/bot/memory/facts`, botMemoryFactSchema, {
        content,
        sourceRef,
      }),
    forgetMemoryFact: (projectId: string, factId: string, replaceWith?: string): Promise<void> =>
      this.request(
        "DELETE",
        `/projects/${encodeURIComponent(projectId)}/bot/memory/facts/${encodeURIComponent(factId)}`,
        null,
        replaceWith ? { replaceWith } : undefined,
      ),
    getMemoryTopic: (projectId: string, slug: string): Promise<BotMemoryTopic> =>
      this.request(
        "GET",
        `/projects/${encodeURIComponent(projectId)}/bot/memory/topics/${encodeURIComponent(slug)}`,
        botMemoryTopicSchema,
      ),
    upsertMemoryTopic: (
      projectId: string,
      slug: string,
      input: { title?: string; content: string; sourceRef?: string },
    ): Promise<BotMemoryTopic> =>
      this.request(
        "PUT",
        `/projects/${encodeURIComponent(projectId)}/bot/memory/topics/${encodeURIComponent(slug)}`,
        botMemoryTopicSchema,
        input,
      ),
    deleteMemoryTopic: (projectId: string, slug: string): Promise<void> =>
      this.request(
        "DELETE",
        `/projects/${encodeURIComponent(projectId)}/bot/memory/topics/${encodeURIComponent(slug)}`,
        null,
      ),
    /** Follows the changes of the channel and of the bot. */
    stream: (projectId: string, handlers: StreamHandlers): StreamHandle =>
      this.stream(`/projects/${encodeURIComponent(projectId)}/channel/stream`, handlers),
  };

  // ---- rooms ----
  readonly rooms = {
    get: (taskId: string): Promise<Room> =>
      this.request("GET", `/tasks/${encodeURIComponent(taskId)}/room`, roomSchema),
    events: (taskId: string, after = 0): Promise<RoomEvent[]> =>
      this.request(
        "GET",
        `/tasks/${encodeURIComponent(taskId)}/room/events?after=${after}`,
        z.array(roomEventSchema),
      ),
    postMessage: (taskId: string, text: string): Promise<void> =>
      this.request("POST", `/tasks/${encodeURIComponent(taskId)}/room/messages`, null, { text }),
    /** Writes a message once per client id (ADR 0017); a repeat returns the same event. */
    sendMessage: async (taskId: string, clientId: string, text: string): Promise<RoomEvent> => {
      const r = await this.request(
        "POST",
        `/tasks/${encodeURIComponent(taskId)}/room/messages/${encodeURIComponent(clientId)}`,
        roomReceiptSchema,
        { text },
      );
      if (!r.accepted || !r.event) throw new ApiError(500, "The server did not keep the message.");
      return r.event;
    },
    /** The message of the user with this client id, or null when the room has none. */
    receipt: async (taskId: string, clientId: string): Promise<RoomEvent | null> => {
      const r = await this.request(
        "GET",
        `/tasks/${encodeURIComponent(taskId)}/room/messages/${encodeURIComponent(clientId)}`,
        roomReceiptSchema,
      );
      if (r.accepted !== (r.event != null)) throw new ApiError(500, "The receipt of the message is not consistent.");
      return r.event ?? null;
    },
    resolve: (taskId: string, action: RoomResolveAction, verdict?: string): Promise<void> =>
      this.request("POST", `/tasks/${encodeURIComponent(taskId)}/room/resolve`, null, {
        action,
        verdict: verdict ?? "",
      }),
    answer: (taskId: string, answers: QuestionAnswerInput[]): Promise<{ allAnswered: boolean }> =>
      this.request(
        "POST",
        `/tasks/${encodeURIComponent(taskId)}/room/answer`,
        z.object({ allAnswered: z.boolean() }),
        { answers },
      ),
    waits: (taskId: string, includeAll = false): Promise<EventWait[]> =>
      this.request(
        "GET",
        `/tasks/${encodeURIComponent(taskId)}/waits${includeAll ? "?all=true" : ""}`,
        z.array(eventWaitSchema),
      ),
    cancelWait: (taskId: string, waitId: string): Promise<void> =>
      this.request("DELETE", `/tasks/${encodeURIComponent(taskId)}/waits/${encodeURIComponent(waitId)}`, null),
    watchPR: (
      taskId: string,
      input: { prNumber?: number; repo?: string; maxAttempts?: number; instruction?: string; deadlineAt?: string } = {},
    ): Promise<EventWait> =>
      this.request("POST", `/tasks/${encodeURIComponent(taskId)}/watch-pr`, eventWaitSchema, input),
    steer: (
      taskId: string,
      input: { text: string; role?: string; interrupt?: boolean; reopen?: boolean },
    ): Promise<{ status: string }> =>
      this.request(
        "POST",
        `/tasks/${encodeURIComponent(taskId)}/room/steer`,
        z.object({ status: z.string() }),
        input,
      ),
    replyWorker: (
      taskId: string,
      answer: string,
      opts?: { questionId?: string; role?: string },
    ): Promise<{ status: string }> =>
      this.request(
        "POST",
        `/tasks/${encodeURIComponent(taskId)}/room/reply-worker`,
        z.object({ status: z.string() }),
        {
          answer,
          ...(opts?.questionId ? { questionId: opts.questionId } : {}),
          ...(opts?.role ? { role: opts.role } : {}),
        },
      ),
    /** Follows the changes of a room. */
    stream: (taskId: string, handlers: StreamHandlers): StreamHandle =>
      this.stream(`/tasks/${encodeURIComponent(taskId)}/room/stream`, handlers),
  };

  // ---- tasks ----
  readonly tasks = {
    list: (filter: TaskFilter = {}): Promise<Task[]> =>
      this.request("GET", `/tasks${buildTaskQuery(filter)}`, z.array(taskSchema)),
    create: (input: CreateTaskInput): Promise<Task> =>
      this.request("POST", "/tasks", taskSchema, input),
    get: (id: string): Promise<Task> =>
      this.request("GET", `/tasks/${encodeURIComponent(id)}`, taskSchema),
    update: (id: string, input: UpdateTaskInput): Promise<Task> =>
      this.request("PATCH", `/tasks/${encodeURIComponent(id)}`, taskSchema, input),
    delete: (id: string): Promise<void> =>
      this.request("DELETE", `/tasks/${encodeURIComponent(id)}`, null),
  };

  // ---- files of a task ----
  readonly attachments = {
    list: (taskId: string): Promise<Attachment[]> =>
      this.request("GET", `/tasks/${encodeURIComponent(taskId)}/attachments`, z.array(attachmentSchema)),
    upload: (taskId: string, file: Blob, name?: string): Promise<Attachment> => {
      const form = new FormData();
      const fileName = name ?? (file instanceof File ? file.name : "file");
      form.append("file", file, fileName);
      return this.request("POST", `/tasks/${encodeURIComponent(taskId)}/attachments`, attachmentSchema, form);
    },
    delete: (id: string): Promise<void> =>
      this.request("DELETE", `/attachments/${encodeURIComponent(id)}`, null),
    /** Absolute URL of the content of a file, for an image, a video or a download. */
    contentUrl: (id: string, token: string | null): string => {
      const u = new URL(
        `${this.baseUrl}/attachments/${encodeURIComponent(id)}/content`,
        globalThis.location?.origin ?? "http://localhost",
      );
      if (token) u.searchParams.set("token", token);
      this.setTeamParam(u);
      return u.toString();
    },
  };

  // ---- pull requests of a task ----
  readonly pullRequests = {
    list: (taskId: string): Promise<PullRequest[]> =>
      this.request("GET", `/tasks/${encodeURIComponent(taskId)}/pull-requests`, z.array(pullRequestSchema)),
    /** Links a pull request to the task by its URL. */
    link: (taskId: string, url: string): Promise<PullRequest> =>
      this.request("POST", `/tasks/${encodeURIComponent(taskId)}/pull-requests`, pullRequestSchema, { url }),
    unlink: (id: string): Promise<void> =>
      this.request("DELETE", `/pull-requests/${encodeURIComponent(id)}`, null),
  };

  // ---- labels ----
  readonly labels = {
    list: (): Promise<Label[]> =>
      this.request("GET", "/labels", z.array(labelSchema)),
    create: (input: CreateLabelInput): Promise<Label> =>
      this.request("POST", "/labels", labelSchema, input),
    delete: (id: string): Promise<void> =>
      this.request("DELETE", `/labels/${encodeURIComponent(id)}`, null),
  };

  // ---- settings ----
  readonly settings = {
    get: (): Promise<Settings> =>
      this.request("GET", "/settings", settingsSchema),
    update: (input: UpdateSettingsInput): Promise<Settings> =>
      this.request("PATCH", "/settings", settingsSchema, input),
  };

  // ---- agents / runtimes ----
  readonly agents = {
    /** Archived agents are included only on request. */
    list: (includeArchived = false): Promise<Agent[]> =>
      this.request(
        "GET",
        `/agents${includeArchived ? "?includeArchived=true" : ""}`,
        z.array(agentSchema),
      ),
    get: (id: string): Promise<Agent> =>
      this.request("GET", `/agents/${encodeURIComponent(id)}`, agentSchema),
    create: (input: AgentInput & { name: string; runtimeId: string }): Promise<Agent> =>
      this.request("POST", "/agents", agentSchema, input),
    update: (id: string, input: AgentInput): Promise<Agent> =>
      this.request("PATCH", `/agents/${encodeURIComponent(id)}`, agentSchema, input),
    /** Stops the agent from taking work and cancels its jobs. */
    archive: (id: string): Promise<Agent> =>
      this.request("POST", `/agents/${encodeURIComponent(id)}/archive`, agentSchema),
    restore: (id: string): Promise<Agent> =>
      this.request("POST", `/agents/${encodeURIComponent(id)}/restore`, agentSchema),
    /** The only call that returns the values of the environment variables. */
    getEnv: (id: string): Promise<Record<string, string>> =>
      this.request("GET", `/agents/${encodeURIComponent(id)}/env`, agentEnvSchema).then((r) => r.env),
    setEnv: (id: string, env: Record<string, string>): Promise<Agent> =>
      this.request("PUT", `/agents/${encodeURIComponent(id)}/env`, agentSchema, { env }),
    jobs: (id: string, limit = 50): Promise<AgentJob[]> =>
      this.request("GET", `/agents/${encodeURIComponent(id)}/jobs?limit=${limit}`, z.array(agentJobSchema)),
    cancelJobs: (id: string): Promise<Agent> =>
      this.request("POST", `/agents/${encodeURIComponent(id)}/cancel-jobs`, agentSchema),
    usage: (id: string, days = 30): Promise<AgentUsage> =>
      this.request("GET", `/agents/${encodeURIComponent(id)}/usage?days=${days}`, agentUsageSchema),
  };

  readonly runtimes = {
    list: (): Promise<Runtime[]> =>
      this.request("GET", "/runtimes", z.array(runtimeSchema)),
  };

  // ---- machines ----
  readonly machines = {
    /** The code for the connect command of one machine. */
    connectCode: (): Promise<ConnectCode> =>
      this.request("POST", "/daemon/connect-codes", connectCodeSchema),
    /** Revokes the token of a machine; its daemon stops working. */
    disconnect: (daemonId: string): Promise<void> =>
      this.request("DELETE", `/machines/${encodeURIComponent(daemonId)}`, null),
    /**
     * Gives a machine a name that stays when its daemon registers again. An
     * empty name goes back to the device name. Returns the runtimes of the user.
     */
    rename: (daemonId: string, name: string): Promise<Runtime[]> =>
      this.request("PATCH", `/machines/${encodeURIComponent(daemonId)}`, z.array(runtimeSchema), { name }),
  };

  // ---- chat ----
  readonly chat = {
    listSessions: (): Promise<ChatSession[]> =>
      this.request("GET", "/chat/sessions", z.array(chatSessionSchema)),
    createSession: (input: { agentId: string; title?: string }): Promise<ChatSession> =>
      this.request("POST", "/chat/sessions", chatSessionSchema, input),
    getSession: (id: string): Promise<ChatSession> =>
      this.request("GET", `/chat/sessions/${encodeURIComponent(id)}`, chatSessionSchema),
    updateSession: (id: string, input: { title: string }): Promise<ChatSession> =>
      this.request("PATCH", `/chat/sessions/${encodeURIComponent(id)}`, chatSessionSchema, input),
    deleteSession: (id: string): Promise<void> =>
      this.request("DELETE", `/chat/sessions/${encodeURIComponent(id)}`, null),
    listMessages: (sessionId: string): Promise<ChatMessage[]> =>
      this.request(
        "GET",
        `/chat/sessions/${encodeURIComponent(sessionId)}/messages`,
        z.array(chatMessageSchema),
      ),
    sendMessage: (sessionId: string, content: string): Promise<SendChatMessageResponse> =>
      this.request(
        "POST",
        `/chat/sessions/${encodeURIComponent(sessionId)}/messages`,
        sendChatMessageResponseSchema,
        { content },
      ),
    /** Sends a message once per client id (ADR 0017); a repeat returns the same turn. */
    sendMessageOnce: (sessionId: string, clientId: string, content: string): Promise<SendChatMessageResponse> =>
      this.request(
        "POST",
        `/chat/sessions/${encodeURIComponent(sessionId)}/messages/${encodeURIComponent(clientId)}`,
        sendChatMessageResponseSchema,
        { content },
      ),
    /** The message with this client id, or null when the session has none. */
    receipt: async (sessionId: string, clientId: string): Promise<SendChatMessageResponse | null> => {
      const r = await this.request(
        "GET",
        `/chat/sessions/${encodeURIComponent(sessionId)}/messages/${encodeURIComponent(clientId)}`,
        chatReceiptSchema,
      );
      if (!r.accepted) return null;
      return sendChatMessageResponseSchema.parse(r);
    },
    pendingTask: (sessionId: string): Promise<PendingTask> =>
      this.request(
        "GET",
        `/chat/sessions/${encodeURIComponent(sessionId)}/pending-task`,
        pendingTaskSchema,
      ),
    markRead: (sessionId: string): Promise<void> =>
      this.request("POST", `/chat/sessions/${encodeURIComponent(sessionId)}/read`, null),
    taskMessages: (taskId: string): Promise<TaskMessage[]> =>
      this.request("GET", `/tasks/${encodeURIComponent(taskId)}/messages`, z.array(taskMessageSchema)),
    cancelTask: (taskId: string): Promise<void> =>
      this.request("POST", `/tasks/${encodeURIComponent(taskId)}/cancel`, null),
    /** Follows the live stream of a session; a reconnect resumes after the last event. */
    stream: (sessionId: string, handlers: StreamHandlers): StreamHandle =>
      this.stream(`/chat/sessions/${encodeURIComponent(sessionId)}/stream`, handlers),
  };

  // ---- cross-bot discovery and typed mail ----
  readonly bots = {
    list: (): Promise<TeamBot[]> => this.request("GET", "/bots", z.array(teamBotSchema)),
  };

  readonly mail = {
    list: (filter: { projectId?: string; taskId?: string; kind?: string; status?: string; limit?: number } = {}): Promise<AgentMail[]> => {
      const params = new URLSearchParams();
      if (filter.projectId) params.set("projectId", filter.projectId);
      if (filter.taskId) params.set("taskId", filter.taskId);
      if (filter.kind) params.set("kind", filter.kind);
      if (filter.status) params.set("status", filter.status);
      if (filter.limit != null) params.set("limit", String(filter.limit));
      const qs = params.toString();
      return this.request("GET", `/mail${qs ? `?${qs}` : ""}`, z.array(agentMailSchema));
    },
    send: (input: {
      kind: "handoff" | "question" | "status";
      toProjectId?: string;
      toChatId?: string;
      toTaskId?: string;
      subject?: string;
      body: string;
    }): Promise<AgentMail> => this.request("POST", "/mail", agentMailSchema, input),
    reply: (mailId: string, body: string): Promise<AgentMail> =>
      this.request("POST", `/mail/${encodeURIComponent(mailId)}/reply`, agentMailSchema, { body }),
  };

  // ---- lark / feishu ----
  readonly lark = {
    list: (): Promise<LarkBinding[]> =>
      this.request("GET", "/integrations/lark/bindings", z.array(larkBindingSchema)),
    create: (input: CreateLarkBindingInput): Promise<LarkBinding> =>
      this.request("POST", "/integrations/lark/bindings", larkBindingSchema, input),
    update: (id: string, input: UpdateLarkBindingInput): Promise<LarkBinding> =>
      this.request("PATCH", `/integrations/lark/bindings/${encodeURIComponent(id)}`, larkBindingSchema, input),
    delete: (id: string): Promise<void> =>
      this.request("DELETE", `/integrations/lark/bindings/${encodeURIComponent(id)}`, null),
  };
}

export function buildTaskQuery(filter: TaskFilter): string {
  const params = new URLSearchParams();
  if (filter.status?.length) params.set("status", filter.status.join(","));
  if (filter.priority?.length) params.set("priority", filter.priority.join(","));
  if (filter.projectId) params.set("projectId", filter.projectId);
  if (filter.noProject) params.set("noProject", "true");
  if (filter.assigneeId) params.set("assigneeId", filter.assigneeId);
  if (filter.assigneeAgentId) params.set("assigneeAgentId", filter.assigneeAgentId);
  if (filter.parentId) params.set("parentId", filter.parentId);
  if (filter.label?.length) params.set("label", filter.label.join(","));
  if (filter.search) params.set("search", filter.search);
  if (filter.sortBy) params.set("sortBy", filter.sortBy);
  if (filter.sortDir) params.set("sortDir", filter.sortDir);
  if (filter.limit != null) params.set("limit", String(filter.limit));
  if (filter.offset != null) params.set("offset", String(filter.offset));
  const qs = params.toString();
  return qs ? `?${qs}` : "";
}
