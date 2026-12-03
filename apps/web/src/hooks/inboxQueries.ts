import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import type { InboxCount, Notification } from "@cotask/core";
import { api } from "@/lib/api";

export const inboxKeys = {
  all: ["inbox"] as const,
  list: (snoozed: boolean) => ["inbox", "list", snoozed] as const,
  count: ["inbox", "count"] as const,
};

/** The inbox. It is read again every 30 seconds, for new activity. */
export function useInbox(snoozed: boolean): UseQueryResult<Notification[]> {
  return useQuery({
    queryKey: inboxKeys.list(snoozed),
    queryFn: () => api.inbox.list(snoozed),
    refetchInterval: 30_000,
  });
}

/** The badge of the inbox: the unread rows. */
export function useInboxCount(): UseQueryResult<InboxCount> {
  return useQuery({
    queryKey: inboxKeys.count,
    queryFn: () => api.inbox.count(),
    refetchInterval: 30_000,
  });
}

type Patch = (n: Notification) => Notification | null;

/**
 * A change of the inbox. The lists change at once (null drops a row), and
 * the server's answer replaces them.
 */
function useInboxMutation<T>(fn: (input: T) => Promise<unknown>, patch: (input: T) => Patch) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onMutate: async (input: T) => {
      await qc.cancelQueries({ queryKey: inboxKeys.all });
      const p = patch(input);
      for (const snoozed of [false, true]) {
        qc.setQueryData<Notification[]>(inboxKeys.list(snoozed), (list) =>
          list?.map(p).filter((n): n is Notification => n !== null),
        );
      }
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: inboxKeys.all });
    },
  });
}

const nowIso = () => new Date().toISOString();

export function useMarkRead() {
  return useInboxMutation(
    ({ id, read }: { id: string; read: boolean }) => (read ? api.inbox.read(id) : api.inbox.unread(id)),
    ({ id, read }) =>
      (n) => (n.id === id ? { ...n, readAt: read ? (n.readAt ?? nowIso()) : null } : n),
  );
}

export function useArchiveNotification() {
  return useInboxMutation(
    (id: string) => api.inbox.archive(id),
    (id) => (n) => (n.id === id ? null : n),
  );
}

export function useSnoozeNotification() {
  return useInboxMutation(
    ({ id, until }: { id: string; until: string | null }) => api.inbox.snooze(id, until),
    ({ id, until }) =>
      (n) => (n.id === id ? { ...n, snoozedUntil: until, readAt: null } : n),
  );
}

export function useReadAll() {
  return useInboxMutation(
    (_: void) => api.inbox.readAll(),
    () => (n) => (n.snoozedUntil ? n : { ...n, readAt: n.readAt ?? nowIso() }),
  );
}

export function useArchiveRead() {
  return useInboxMutation(
    (_: void) => api.inbox.archiveRead(),
    () => (n) => (n.readAt && !n.snoozedUntil ? null : n),
  );
}

/** Stops following a task: its row leaves the inbox. */
export function useUnsubscribe() {
  return useInboxMutation(
    (taskId: string) => api.inbox.setSubscribed(taskId, false),
    (taskId) => (n) => (n.taskId === taskId ? null : n),
  );
}

/** The times a row can be snoozed to, as Linear offers them. */
export function snoozeOptions(now = new Date()): { label: string; until: Date }[] {
  const at9 = (d: Date) => {
    const x = new Date(d);
    x.setHours(9, 0, 0, 0);
    return x;
  };
  const tomorrow = at9(new Date(now.getTime() + 86_400_000));
  const monday = at9(now);
  monday.setDate(monday.getDate() + (((8 - monday.getDay()) % 7) || 7));
  const month = new Date(now);
  month.setMonth(month.getMonth() + 1);
  return [
    { label: "In an hour", until: new Date(now.getTime() + 3_600_000) },
    { label: "Tomorrow", until: tomorrow },
    { label: "Next week", until: monday },
    { label: "In a month", until: month },
  ];
}
