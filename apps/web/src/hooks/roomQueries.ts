import { useEffect } from "react";
import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";
import type {
  ProjectRepo,
  ProjectState,
  ProjectWorkflow,
  ProjectWorkflowInput,
  Room,
  RoomEvent,
  RoomResolveAction,
  TaskMessage,
  TaskStatus,
  Workflow,
  WorkflowDefinition,
} from "@cotask/core";
import { api } from "@/lib/api";
import { getToken } from "@/lib/token";

export const roomKeys = {
  states: (projectId: string) => ["project-states", projectId] as const,
  room: (taskId: string) => ["room", taskId] as const,
  events: (taskId: string) => ["room-events", taskId] as const,
  turn: (jobId: string) => ["room-turn", jobId] as const,
  workflows: ["workflows"] as const,
  projectWorkflows: (projectId: string) => ["project-workflows", projectId] as const,
  projectRepos: (projectId: string) => ["project-repos", projectId] as const,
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
    const es = new EventSource(api.rooms.streamUrl(taskId, getToken()));
    const onChanged = () => {
      void qc.invalidateQueries({ queryKey: roomKeys.room(taskId) });
      void qc.invalidateQueries({ queryKey: roomKeys.events(taskId) });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    };
    es.addEventListener("changed", onChanged);
    return () => {
      es.removeEventListener("changed", onChanged);
      es.close();
    };
  }, [taskId, qc]);
}

function invalidateRoom(qc: ReturnType<typeof useQueryClient>, taskId: string) {
  void qc.invalidateQueries({ queryKey: roomKeys.room(taskId) });
  void qc.invalidateQueries({ queryKey: roomKeys.events(taskId) });
  void qc.invalidateQueries({ queryKey: ["tasks"] });
}

export function usePostRoomMessage(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (text: string) => api.rooms.postMessage(taskId, text),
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
    onSuccess: (repos) => qc.setQueryData(roomKeys.projectRepos(projectId), repos),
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
    mutationFn: ({
      id,
      input,
    }: {
      id: string;
      input: { name?: string; category?: TaskStatus; position?: number };
    }) => api.states.update(id, input),
    onSuccess: () => invalidateStates(qc, projectId),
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
