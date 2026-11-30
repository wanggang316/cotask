import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import type { CreateScheduleInput, Schedule, ScheduleInput, ScheduleRun, Wakeup, WakeupInput } from "@cotask/core";
import { api } from "@/lib/api";

export const scheduleKeys = {
  all: ["schedules"] as const,
  runs: (id: string) => ["schedules", "runs", id] as const,
  preview: (cron: string, timezone: string) => ["schedules", "preview", cron, timezone] as const,
};

export function useSchedules(): UseQueryResult<Schedule[]> {
  return useQuery({
    queryKey: scheduleKeys.all,
    queryFn: () => api.schedules.list(),
    // The next run and the last run change with time.
    refetchInterval: 30_000,
  });
}

export function useScheduleRuns(id: string | null): UseQueryResult<ScheduleRun[]> {
  return useQuery({
    queryKey: scheduleKeys.runs(id ?? "none"),
    queryFn: () => api.schedules.runs(id as string, 10),
    enabled: !!id,
  });
}

/** The next run times of a cron expression. The error says what is wrong with it. */
export function useCronPreview(cron: string, timezone: string): UseQueryResult<string[]> {
  return useQuery({
    queryKey: scheduleKeys.preview(cron, timezone),
    queryFn: () => api.schedules.preview(cron, timezone, 3),
    enabled: cron.trim() !== "" && timezone.trim() !== "",
    retry: false,
    staleTime: 60_000,
  });
}

function useScheduleMutation<T, R>(fn: (input: T) => Promise<R>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: scheduleKeys.all });
      // A run creates a task.
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    },
  });
}

export function useCreateSchedule() {
  return useScheduleMutation((input: CreateScheduleInput) => api.schedules.create(input));
}

export function useUpdateSchedule() {
  return useScheduleMutation(({ id, input }: { id: string; input: ScheduleInput }) => api.schedules.update(id, input));
}

export function useArchiveSchedule() {
  return useScheduleMutation((id: string) => api.schedules.archive(id));
}

export function useRunSchedule() {
  return useScheduleMutation((id: string) => api.schedules.run(id));
}

export const wakeupKeys = {
  list: (taskId: string) => ["wakeups", taskId] as const,
};

/** The active wakeups of a task. */
export function useWakeups(taskId: string | null): UseQueryResult<Wakeup[]> {
  return useQuery({
    queryKey: wakeupKeys.list(taskId ?? "none"),
    queryFn: () => api.wakeups.list(taskId as string),
    enabled: !!taskId,
    refetchInterval: 60_000,
  });
}

export function useCreateWakeup(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: WakeupInput) => api.wakeups.create(taskId, input),
    onSuccess: () => qc.invalidateQueries({ queryKey: wakeupKeys.list(taskId) }),
  });
}

export function useCancelWakeup(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.wakeups.cancel(taskId, id),
    onSuccess: () => qc.invalidateQueries({ queryKey: wakeupKeys.list(taskId) }),
  });
}
