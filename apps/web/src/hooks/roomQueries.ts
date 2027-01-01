import { useEffect } from "react";
import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";
import type {
  Attachment,
  CreateProjectResourceInput,
  EventWait,
  GitHubConnection,
  ProjectRepo,
  ProjectResource,
  ProjectState,
  ProjectWorkflow,
  ProjectWorkflowInput,
  QuestionAnswerInput,
  Room,
  RoomEvent,
  RoomResolveAction,
  Skill,
  SkillInput,
  TaskMessage,
  TaskStatus,
  UpdateProjectResourceInput,
  UpdateStateInput,
  Workflow,
  WorkflowDefinition,
} from "@cotask/core";
import { api } from "@/lib/api";
import { followStream } from "@/lib/stream";

export const roomKeys = {
  states: (projectId: string) => ["project-states", projectId] as const,
  room: (taskId: string) => ["room", taskId] as const,
  events: (taskId: string) => ["room-events", taskId] as const,
  turn: (jobId: string) => ["room-turn", jobId] as const,
  workflows: ["workflows"] as const,
  projectWorkflows: (projectId: string) => ["project-workflows", projectId] as const,
  projectRepos: (projectId: string) => ["project-repos", projectId] as const,
  projectResources: (projectId: string) => ["project-resources", projectId] as const,
  skills: ["skills"] as const,
  github: ["github"] as const,
  attachments: (taskId: string) => ["attachments", taskId] as const,
};

// ── States ──────────────────────────────────────────────────────────────────
export function useProjectStates(
  projectId: string | null | undefined,
): UseQueryResult<ProjectState[]> {
  return useQuery({
    queryKey: roomKeys.states(projectId ?? "none"),
    queryFn: () => api.projects.states(projectId as string),
    enabled: !!projectId,
    staleTime: 30_000,
  });
}

// ── Room ────────────────────────────────────────────────────────────────────
export function useRoom(taskId: string | null): UseQueryResult<Room> {
  return useQuery({
    queryKey: roomKeys.room(taskId ?? "none"),
    queryFn: () => api.rooms.get(taskId as string),
    enabled: !!taskId,
  });
}

export function useRoomEvents(taskId: string | null): UseQueryResult<RoomEvent[]> {
  return useQuery({
    queryKey: roomKeys.events(taskId ?? "none"),
    queryFn: () => api.rooms.events(taskId as string),
    enabled: !!taskId,
  });
}

/**
 * Subscribes to the change notifications of a room. The server says only
 * that the room changed; the room, its timeline and the task lists are read
 * again, because a workflow can have moved the task.
 */
export function useRoomStream(taskId: string | null): void {
  const qc = useQueryClient();
  useEffect(() => {
    if (!taskId) return;
    const onChanged = () => {
      void qc.invalidateQueries({ queryKey: roomKeys.room(taskId) });
      void qc.invalidateQueries({ queryKey: roomKeys.events(taskId) });
      void qc.invalidateQueries({ queryKey: roomKeys.attachments(taskId) });
      void qc.invalidateQueries({ queryKey: ["wakeups", taskId] });
      void qc.invalidateQueries({ queryKey: ["task-waits", taskId] });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    };
    return followStream(
      api.rooms.stream(taskId, {
        onEvent: (event) => {
          if (event === "changed") onChanged();
        },
        resync: onChanged,
      }),
    );
  }, [taskId, qc]);
}

function invalidateRoom(qc: ReturnType<typeof useQueryClient>, taskId: string) {
  void qc.invalidateQueries({ queryKey: roomKeys.room(taskId) });
  void qc.invalidateQueries({ queryKey: roomKeys.events(taskId) });
  void qc.invalidateQueries({ queryKey: roomKeys.attachments(taskId) });
  void qc.invalidateQueries({ queryKey: ["task-waits", taskId] });
  void qc.invalidateQueries({ queryKey: ["task", taskId] });
  void qc.invalidateQueries({ queryKey: ["tasks"] });
}

// ── Files and pull requests of a task ───────────────────────────────────────
export function useAttachments(taskId: string | null): UseQueryResult<Attachment[]> {
  return useQuery({
    queryKey: roomKeys.attachments(taskId ?? "none"),
    queryFn: () => api.attachments.list(taskId as string),
    enabled: !!taskId,
  });
}

/** Uploads files one after another. It stops at the first file that fails. */
export function useUploadAttachments(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (files: File[]) => {
      for (const file of files) await api.attachments.upload(taskId, file);
    },
    onSettled: () => invalidateRoom(qc, taskId),
  });
}

/**
 * Uploads files to a task that is known only when the upload starts, such
 * as a new task. It stops at the first file that fails; `onUploaded` names
 * each file that the server has, so a retry sends only the rest.
 */
export function useUploadTaskFiles() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (v: { taskId: string; files: File[]; onUploaded: (file: File) => void }) => {
      for (const file of v.files) {
        await api.attachments.upload(v.taskId, file);
        v.onUploaded(file);
      }
    },
    onSettled: (_data, _error, v) => invalidateRoom(qc, v.taskId),
  });
}

export function useDeleteAttachment(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.attachments.delete(id),
    onSuccess: () => invalidateRoom(qc, taskId),
  });
}

export function useLinkPullRequest(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (url: string) => api.pullRequests.link(taskId, url),
    onSuccess: () => invalidateRoom(qc, taskId),
  });
}

export function useUnlinkPullRequest(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.pullRequests.unlink(id),
    onSuccess: () => invalidateRoom(qc, taskId),
  });
}

export function useTaskWaits(taskId: string | null): UseQueryResult<EventWait[]> {
  return useQuery({
    queryKey: ["task-waits", taskId ?? "none"],
    queryFn: () => api.rooms.waits(taskId as string),
    enabled: !!taskId,
  });
}

export function useCancelTaskWait(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (waitId: string) => api.rooms.cancelWait(taskId, waitId),
    onSuccess: () => invalidateRoom(qc, taskId),
  });
}

export function useWatchPR(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: { prNumber?: number; repo?: string; maxAttempts?: number } = {}) =>
      api.rooms.watchPR(taskId, input),
    onSuccess: () => invalidateRoom(qc, taskId),
  });
}

export function useResolveRoom(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ action, verdict }: { action: RoomResolveAction; verdict?: string }) =>
      api.rooms.resolve(taskId, action, verdict),
    onSuccess: () => invalidateRoom(qc, taskId),
  });
}

export function useAnswerOwnerAsk(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (answers: QuestionAnswerInput[]) => api.rooms.answer(taskId, answers),
    onSettled: () => invalidateRoom(qc, taskId),
  });
}

export function useSteerRoom(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: { text: string; interrupt?: boolean; role?: string; reopen?: boolean }) =>
      api.rooms.steer(taskId, input),
    onSettled: () => invalidateRoom(qc, taskId),
  });
}

export function useReplyWorker(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: string | { answer: string; questionId?: string; role?: string }) =>
      typeof input === "string"
        ? api.rooms.replyWorker(taskId, input)
        : api.rooms.replyWorker(taskId, input.answer, {
            questionId: input.questionId,
            role: input.role,
          }),
    onSettled: () => invalidateRoom(qc, taskId),
  });
}

/** The timeline of one turn. It is read again while the turn runs. */
export function useTurnMessages(
  jobId: string | null,
  live: boolean,
): UseQueryResult<TaskMessage[]> {
  return useQuery({
    queryKey: roomKeys.turn(jobId ?? "none"),
    queryFn: () => api.chat.taskMessages(jobId as string),
    enabled: !!jobId,
    refetchInterval: live ? 2_000 : false,
  });
}

export function useCancelTurn(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (jobId: string) => api.chat.cancelTask(jobId),
    onSuccess: () => invalidateRoom(qc, taskId),
  });
}

// ── Workflows ───────────────────────────────────────────────────────────────
export function useWorkflows(): UseQueryResult<Workflow[]> {
  return useQuery({
    queryKey: roomKeys.workflows,
    queryFn: () => api.workflows.list(),
  });
}

export function useProjectWorkflows(
  projectId: string | undefined,
): UseQueryResult<ProjectWorkflow[]> {
  return useQuery({
    queryKey: roomKeys.projectWorkflows(projectId ?? "none"),
    queryFn: () => api.projects.workflows(projectId as string),
    enabled: !!projectId,
  });
}

function invalidateProjectWorkflows(qc: ReturnType<typeof useQueryClient>, projectId: string) {
  void qc.invalidateQueries({ queryKey: roomKeys.projectWorkflows(projectId) });
  void qc.invalidateQueries({ queryKey: roomKeys.states(projectId) });
  void qc.invalidateQueries({ queryKey: roomKeys.workflows });
  void qc.invalidateQueries({ queryKey: ["tasks"] });
}

export function useSetProjectWorkflow(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ workflowId, input }: { workflowId: string; input: ProjectWorkflowInput }) =>
      api.projects.setWorkflow(projectId, workflowId, input),
    onSuccess: () => invalidateProjectWorkflows(qc, projectId),
  });
}

export function useRemoveProjectWorkflow(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (workflowId: string) => api.projects.removeWorkflow(projectId, workflowId),
    onSuccess: () => invalidateProjectWorkflows(qc, projectId),
  });
}

export function useInstallTemplates(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (agentId?: string) => api.projects.installTemplates(projectId, agentId),
    onSuccess: () => invalidateProjectWorkflows(qc, projectId),
  });
}

/** Installs the standard state table with one agent for every line. */
export function useInstallTable(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (agentId: string) => api.projects.installTable(projectId, agentId),
    onSuccess: (states) => {
      qc.setQueryData(roomKeys.states(projectId), states);
      invalidateProjectWorkflows(qc, projectId);
      // The install also sets the owner of the project.
      void qc.invalidateQueries({ queryKey: ["projects"] });
    },
  });
}

export function useProjectRepos(projectId: string | undefined): UseQueryResult<ProjectRepo[]> {
  return useQuery({
    queryKey: roomKeys.projectRepos(projectId ?? "none"),
    queryFn: () => api.projects.repos(projectId as string),
    enabled: !!projectId,
  });
}

export function useSetProjectRepo(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: { daemonId: string; root: string; baseBranch?: string }) =>
      api.projects.setRepo(projectId, input),
    onSuccess: (repos) => {
      qc.setQueryData(roomKeys.projectRepos(projectId), repos);
      void qc.invalidateQueries({ queryKey: roomKeys.projectResources(projectId) });
    },
  });
}

function invalidateProjectResources(qc: ReturnType<typeof useQueryClient>, projectId: string) {
  void qc.invalidateQueries({ queryKey: roomKeys.projectResources(projectId) });
  void qc.invalidateQueries({ queryKey: roomKeys.projectRepos(projectId) });
  void qc.invalidateQueries({ queryKey: ["projects"] });
}

export function useProjectResources(projectId: string | undefined): UseQueryResult<ProjectResource[]> {
  return useQuery({
    queryKey: roomKeys.projectResources(projectId ?? "none"),
    queryFn: () => api.projects.resources(projectId as string),
    enabled: !!projectId,
  });
}

export function useCreateProjectResource(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: CreateProjectResourceInput) => api.projects.createResource(projectId, input),
    onSuccess: () => invalidateProjectResources(qc, projectId),
  });
}

export function useUpdateProjectResource(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ resourceId, input }: { resourceId: string; input: UpdateProjectResourceInput }) =>
      api.projects.updateResource(projectId, resourceId, input),
    onSuccess: () => invalidateProjectResources(qc, projectId),
  });
}

export function useDeleteProjectResource(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (resourceId: string) => api.projects.deleteResource(projectId, resourceId),
    onSuccess: () => invalidateProjectResources(qc, projectId),
  });
}

// ── State and definition editing ────────────────────────────────────────────
function invalidateStates(qc: ReturnType<typeof useQueryClient>, projectId: string) {
  void qc.invalidateQueries({ queryKey: roomKeys.states(projectId) });
  void qc.invalidateQueries({ queryKey: ["tasks"] });
}

export function useCreateState(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: { name: string; category: TaskStatus; position?: number }) =>
      api.projects.createState(projectId, input),
    onSuccess: () => invalidateStates(qc, projectId),
  });
}

export function useUpdateState(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateStateInput }) =>
      api.states.update(id, input),
    // Show the changed line at once, so that a selection does not go back
    // to its old value while the request runs. The position is not applied
    // here: the list is read again for the order.
    onMutate: async ({ id, input }) => {
      await qc.cancelQueries({ queryKey: roomKeys.states(projectId) });
      const previous = qc.getQueryData<ProjectState[]>(roomKeys.states(projectId));
      const { position: _position, agentId, skillId, nextStateId, backStateId, ...rest } = input;
      const cleared = (v: string | undefined, key: string) => (v === undefined ? {} : { [key]: v || null });
      qc.setQueryData<ProjectState[]>(roomKeys.states(projectId), (list) =>
        list?.map((s) =>
          s.id === id
            ? {
                ...s,
                ...rest,
                ...cleared(agentId, "agentId"),
                ...cleared(skillId, "skillId"),
                ...cleared(nextStateId, "nextStateId"),
                ...cleared(backStateId, "backStateId"),
              }
            : s,
        ),
      );
      return { previous };
    },
    onError: (_e, _input, ctx) => {
      if (ctx?.previous) qc.setQueryData(roomKeys.states(projectId), ctx.previous);
    },
    onSuccess: (state) => {
      // Show the saved line at once; the list is read again for the order.
      qc.setQueryData<ProjectState[]>(roomKeys.states(projectId), (list) =>
        list?.map((s) => (s.id === state.id ? state : s)),
      );
      invalidateStates(qc, projectId);
    },
  });
}

export function useDeleteState(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.states.delete(id),
    onSuccess: () => invalidateStates(qc, projectId),
  });
}

/** Saves a changed definition as a new version of the workflow. */
export function useSaveDefinition() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, definition }: { id: string; definition: WorkflowDefinition }) =>
      api.workflows.update(id, { definition }),
    onSuccess: () => qc.invalidateQueries({ queryKey: roomKeys.workflows }),
  });
}

// ── Skills ──────────────────────────────────────────────────────────────────
export function useSkills(): UseQueryResult<Skill[]> {
  return useQuery({
    queryKey: roomKeys.skills,
    queryFn: () => api.skills.list(),
  });
}

export function useCreateSkill() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: SkillInput & { name: string }) => api.skills.create(input),
    // Not awaited: the modal closes when the server answers, not after the list is read again.
    onSuccess: () => void qc.invalidateQueries({ queryKey: roomKeys.skills }),
  });
}

export function useUpdateSkill() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: SkillInput }) => api.skills.update(id, input),
    // Not awaited: the modal closes when the server answers, not after the list is read again.
    onSuccess: () => void qc.invalidateQueries({ queryKey: roomKeys.skills }),
  });
}

export function useDeleteSkill() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.skills.delete(id),
    // Not awaited: the modal closes when the server answers, not after the list is read again.
    onSuccess: () => void qc.invalidateQueries({ queryKey: roomKeys.skills }),
  });
}

// ── GitHub ──────────────────────────────────────────────────────────────────
export function useGitHub(): UseQueryResult<GitHubConnection> {
  return useQuery({
    queryKey: roomKeys.github,
    queryFn: () => api.github.get(),
    // The events of GitHub arrive after the browser returns from the
    // installation, so the list is read again when the window gets the focus.
    refetchOnWindowFocus: true,
  });
}
