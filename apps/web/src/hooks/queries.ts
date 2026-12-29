import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";
import type {
  Agent,
  AgentInput,
  AgentJob,
  AgentUsage,
  CreateLabelInput,
  CreateLarkBindingInput,
  UpdateLarkBindingInput,
  CreateProjectInput,
  CreateTaskInput,
  Label,
  LarkBinding,
  Project,
  Runtime,
  Settings,
  Task,
  TaskFilter,
  UpdateProjectInput,
  UpdateSettingsInput,
  UpdateTaskInput,
  User,
} from "@cotask/core";
import { api } from "@/lib/api";

export const queryKeys = {
  tasks: (filter: TaskFilter) => ["tasks", filter] as const,
  task: (id: string) => ["task", id] as const,
  projects: ["projects"] as const,
  labels: ["labels"] as const,
  users: ["users"] as const,
  settings: ["settings"] as const,
  agents: ["agents"] as const,
  runtimes: ["runtimes"] as const,
  larkBindings: ["lark-bindings"] as const,
};

export function useTasks(filter: TaskFilter): UseQueryResult<Task[]> {
  return useQuery({
    queryKey: queryKeys.tasks(filter),
    queryFn: () => api.tasks.list(filter),
  });
}

export function useProjects(): UseQueryResult<Project[]> {
  return useQuery({
    queryKey: queryKeys.projects,
    queryFn: () => api.projects.list(true),
  });
}

export function useLabels(): UseQueryResult<Label[]> {
  return useQuery({
    queryKey: queryKeys.labels,
    queryFn: () => api.labels.list(),
  });
}

export function useUsers(): UseQueryResult<User[]> {
  return useQuery({
    queryKey: queryKeys.users,
    queryFn: () => api.users.list(),
  });
}

function invalidateTasks(qc: ReturnType<typeof useQueryClient>) {
  void qc.invalidateQueries({ queryKey: ["tasks"] });
}

export function useCreateTask() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateTaskInput) => api.tasks.create(input),
    onSuccess: () => invalidateTasks(qc),
  });
}

export function useUpdateTask() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateTaskInput }) =>
      api.tasks.update(id, input),
    onSuccess: (task) => {
      invalidateTasks(qc);
      qc.setQueryData(queryKeys.task(task.id), task);
    },
  });
}

export function useDeleteTask() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.tasks.delete(id),
    onSuccess: () => invalidateTasks(qc),
  });
}

export function useCreateProject() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateProjectInput) => api.projects.create(input),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.projects }),
  });
}

export function useUpdateProject() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateProjectInput }) =>
      api.projects.update(id, input),
    // Show the change at once, so that a selection or a checkbox does not
    // go back to its old value while the request runs.
    onMutate: async ({ id, input }) => {
      await qc.cancelQueries({ queryKey: queryKeys.projects });
      const previous = qc.getQueryData<Project[]>(queryKeys.projects);
      const { ownerAgentId, botAgentId, ...rest } = input;
      qc.setQueryData<Project[]>(queryKeys.projects, (list) =>
        list?.map((p) =>
          p.id === id
            ? {
                ...p,
                ...rest,
                ...(ownerAgentId === undefined ? {} : { ownerAgentId: ownerAgentId || null }),
                ...(botAgentId === undefined ? {} : { botAgentId: botAgentId || null }),
              }
            : p,
        ),
      );
      return { previous };
    },
    onError: (_e, _input, ctx) => {
      if (ctx?.previous) qc.setQueryData(queryKeys.projects, ctx.previous);
    },
    onSuccess: (_p, { id }) => {
      void qc.invalidateQueries({ queryKey: queryKeys.projects });
      void qc.invalidateQueries({ queryKey: ["project-bot", id] });
      invalidateTasks(qc);
    },
  });
}

export function useDeleteProject() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.projects.delete(id),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.projects });
      invalidateTasks(qc);
    },
  });
}

export function useCreateLabel() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateLabelInput) => api.labels.create(input),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.labels }),
  });
}

export function useDeleteLabel() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.labels.delete(id),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.labels });
      invalidateTasks(qc);
    },
  });
}

// ── Settings ────────────────────────────────────────────────────────────────
export function useSettings(): UseQueryResult<Settings> {
  return useQuery({
    queryKey: queryKeys.settings,
    queryFn: () => api.settings.get(),
    staleTime: 60_000,
  });
}

export function useUpdateSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: UpdateSettingsInput) => api.settings.update(input),
    // Optimistically reflect the change so the in-flight initial GET can't
    // clobber a just-applied preference, then settle on the server response.
    onMutate: async (input) => {
      await qc.cancelQueries({ queryKey: queryKeys.settings });
      const previous = qc.getQueryData<Settings>(queryKeys.settings);
      if (previous) {
        qc.setQueryData<Settings>(queryKeys.settings, { ...previous, ...input } as Settings);
      }
      return { previous };
    },
    onError: (_e, _input, ctx) => {
      if (ctx?.previous) qc.setQueryData(queryKeys.settings, ctx.previous);
    },
    onSuccess: (settings) => qc.setQueryData(queryKeys.settings, settings),
  });
}

// ── Agents / runtimes ───────────────────────────────────────────────────────
/** The agents that can take work. */
export function useAgents(): UseQueryResult<Agent[]> {
  return useQuery({
    queryKey: queryKeys.agents,
    queryFn: () => api.agents.list(),
  });
}

/** Every agent, the archived ones included, with a status that stays fresh. */
export function useAllAgents(): UseQueryResult<Agent[]> {
  return useQuery({
    queryKey: [...queryKeys.agents, "all"] as const,
    queryFn: () => api.agents.list(true),
    refetchInterval: 10_000,
  });
}

function invalidateAgents(qc: ReturnType<typeof useQueryClient>) {
  void qc.invalidateQueries({ queryKey: queryKeys.agents });
}

export function useCreateAgent() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: AgentInput & { name: string; runtimeId: string }) =>
      api.agents.create(input),
    onSuccess: () => invalidateAgents(qc),
  });
}

export function useUpdateAgent() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: AgentInput }) =>
      api.agents.update(id, input),
    onSuccess: () => invalidateAgents(qc),
  });
}

/** Archive or restore an agent. An archive also cancels its jobs. */
export function useSetAgentArchived() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, archived }: { id: string; archived: boolean }) =>
      archived ? api.agents.archive(id) : api.agents.restore(id),
    onSuccess: () => {
      invalidateAgents(qc);
      invalidateTasks(qc);
    },
  });
}

export function useAgentEnv(id: string | null): UseQueryResult<Record<string, string>> {
  return useQuery({
    queryKey: ["agent-env", id ?? "none"] as const,
    queryFn: () => api.agents.getEnv(id as string),
    enabled: !!id,
    // Secrets: do not keep them after the editor closes.
    gcTime: 0,
    staleTime: 0,
  });
}

export function useSetAgentEnv(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (env: Record<string, string>) => api.agents.setEnv(id, env),
    onSuccess: () => {
      invalidateAgents(qc);
      void qc.invalidateQueries({ queryKey: ["agent-env", id] });
    },
  });
}

export function useAgentJobs(id: string | null): UseQueryResult<AgentJob[]> {
  return useQuery({
    queryKey: ["agent-jobs", id ?? "none"] as const,
    queryFn: () => api.agents.jobs(id as string),
    enabled: !!id,
    refetchInterval: 5_000,
  });
}

export function useAgentUsage(id: string | null): UseQueryResult<AgentUsage> {
  return useQuery({
    queryKey: ["agent-usage", id ?? "none"] as const,
    queryFn: () => api.agents.usage(id as string),
    enabled: !!id,
  });
}

export function useCancelAgentJobs(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api.agents.cancelJobs(id),
    onSuccess: () => {
      invalidateAgents(qc);
      invalidateTasks(qc);
      void qc.invalidateQueries({ queryKey: ["agent-jobs", id] });
    },
  });
}

export function useRuntimes(): UseQueryResult<Runtime[]> {
  return useQuery({
    queryKey: queryKeys.runtimes,
    queryFn: () => api.runtimes.list(),
    // Liveness changes off heartbeats; poll so the online/offline dot stays fresh.
    refetchInterval: 15_000,
  });
}

/** Makes the code for the connect command of one machine. */
export function useConnectCode() {
  return useMutation({ mutationFn: () => api.machines.connectCode() });
}

export function useDisconnectMachine() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (daemonId: string) => api.machines.disconnect(daemonId),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.runtimes });
      qc.invalidateQueries({ queryKey: ["agents"] });
    },
  });
}

/** Gives a machine a name; an empty name goes back to its device name. */
export function useRenameMachine() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ daemonId, name }: { daemonId: string; name: string }) =>
      api.machines.rename(daemonId, name),
    onSuccess: (runtimes) => {
      qc.setQueryData(queryKeys.runtimes, runtimes);
      qc.invalidateQueries({ queryKey: ["agents"] });
    },
  });
}

// ── Lark / Feishu ───────────────────────────────────────────────────────────
export function useLarkBindings(): UseQueryResult<LarkBinding[]> {
  return useQuery({
    queryKey: queryKeys.larkBindings,
    queryFn: () => api.lark.list(),
  });
}

export function useCreateLarkBinding() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateLarkBindingInput) => api.lark.create(input),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.larkBindings }),
  });
}

export function useUpdateLarkBinding() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateLarkBindingInput }) =>
      api.lark.update(id, input),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.larkBindings }),
  });
}

export function useDeleteLarkBinding() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.lark.delete(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: queryKeys.larkBindings }),
  });
}
