import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";
import type {
  CreateLabelInput,
  CreateProjectInput,
  CreateTaskInput,
  Label,
  Project,
  Task,
  TaskFilter,
  UpdateProjectInput,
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
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.projects });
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
