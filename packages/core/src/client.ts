import { z } from "zod";
import {
  authResponseSchema,
  authStatusSchema,
  labelSchema,
  projectSchema,
  taskSchema,
  userSchema,
  type AuthResponse,
  type AuthStatus,
  type Label,
  type Priority,
  type Project,
  type Task,
  type TaskStatus,
  type User,
} from "./schemas";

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

export interface ApiClientOptions {
  baseUrl: string;
  getToken?: () => string | null;
  /** Optional fetch override (for testing). Defaults to global fetch. */
  fetch?: typeof fetch;
  /** Invoked when a request returns 401. Useful for clearing auth state. */
  onUnauthorized?: () => void;
}

export interface CreateProjectInput {
  key?: string;
  name: string;
  description?: string;
  color?: string;
  icon?: string;
}

export interface UpdateProjectInput {
  name?: string;
  description?: string;
  color?: string;
  icon?: string;
  status?: "active" | "archived";
}

export interface CreateTaskInput {
  title: string;
  description?: string;
  status?: TaskStatus;
  priority?: Priority;
  projectId?: string | null;
  assigneeId?: string | null;
  estimate?: number | null;
  dueDate?: string | null;
  labelIds?: string[];
}

export interface UpdateTaskInput {
  title?: string;
  description?: string;
  status?: TaskStatus;
  priority?: Priority;
  /** null clears the project. */
  projectId?: string | null;
  /** null clears the assignee. */
  assigneeId?: string | null;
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
  /** Label IDs (ANY match). */
  label?: string[];
  search?: string;
  sortBy?: TaskSortBy;
  sortDir?: SortDir;
  limit?: number;
  offset?: number;
}

export interface CreateLabelInput {
  name: string;
  color?: string;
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
  private readonly fetchImpl: typeof fetch;
  private readonly onUnauthorized?: () => void;

  constructor(opts: ApiClientOptions) {
    this.baseUrl = opts.baseUrl.replace(/\/+$/, "");
    this.getToken = opts.getToken ?? (() => null);
    this.fetchImpl = opts.fetch ?? globalThis.fetch.bind(globalThis);
    this.onUnauthorized = opts.onUnauthorized;
  }

  private async request<T>(
    method: string,
    path: string,
    schema: z.ZodType<T, z.ZodTypeDef, unknown> | null,
    body?: unknown,
  ): Promise<T> {
    const headers: Record<string, string> = {};
    const token = this.getToken();
    if (token) headers["Authorization"] = `Bearer ${token}`;

    let payload: BodyInit | undefined;
    if (body !== undefined) {
      headers["Content-Type"] = "application/json";
      payload = JSON.stringify(body);
    }

    const res = await this.fetchImpl(`${this.baseUrl}${path}`, {
      method,
      headers,
      body: payload,
    });

    if (res.status === 401) {
      this.onUnauthorized?.();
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

  // ---- health ----
  health(): Promise<{ status: string }> {
    return this.request("GET", "/health", z.object({ status: z.string() }));
  }

  // ---- auth ----
  readonly auth = {
    status: (): Promise<AuthStatus> =>
      this.request("GET", "/auth/status", authStatusSchema),
    register: (input: { email: string; password: string; name: string }): Promise<AuthResponse> =>
      this.request("POST", "/auth/register", authResponseSchema, input),
    login: (input: { email: string; password: string }): Promise<AuthResponse> =>
      this.request("POST", "/auth/login", authResponseSchema, input),
    me: (): Promise<User> => this.request("GET", "/auth/me", userSchema),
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

  // ---- labels ----
  readonly labels = {
    list: (): Promise<Label[]> =>
      this.request("GET", "/labels", z.array(labelSchema)),
    create: (input: CreateLabelInput): Promise<Label> =>
      this.request("POST", "/labels", labelSchema, input),
    delete: (id: string): Promise<void> =>
      this.request("DELETE", `/labels/${encodeURIComponent(id)}`, null),
  };
}

export function buildTaskQuery(filter: TaskFilter): string {
  const params = new URLSearchParams();
  if (filter.status?.length) params.set("status", filter.status.join(","));
  if (filter.priority?.length) params.set("priority", filter.priority.join(","));
  if (filter.projectId) params.set("projectId", filter.projectId);
  if (filter.noProject) params.set("noProject", "true");
  if (filter.assigneeId) params.set("assigneeId", filter.assigneeId);
  if (filter.label?.length) params.set("label", filter.label.join(","));
  if (filter.search) params.set("search", filter.search);
  if (filter.sortBy) params.set("sortBy", filter.sortBy);
  if (filter.sortDir) params.set("sortDir", filter.sortDir);
  if (filter.limit != null) params.set("limit", String(filter.limit));
  if (filter.offset != null) params.set("offset", String(filter.offset));
  const qs = params.toString();
  return qs ? `?${qs}` : "";
}
