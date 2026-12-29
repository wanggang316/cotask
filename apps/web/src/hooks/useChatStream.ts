import { useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { ChatMessage, PendingTask, TaskMessage } from "@cotask/core";
import { api } from "@/lib/api";
import { followStream } from "@/lib/stream";
import { chatKeys } from "./chatQueries";

function safeParse<T>(raw: string | null | undefined): T | null {
  if (!raw) return null;
  try {
    return JSON.parse(raw) as T;
  } catch {
    return null;
  }
}

function mergeTaskMessage(
  old: TaskMessage[] | undefined,
  msg: TaskMessage,
): TaskMessage[] {
  const list = old ? [...old] : [];
  const idx = list.findIndex((m) => m.seq === msg.seq);
  if (idx >= 0) list[idx] = msg;
  else list.push(msg);
  list.sort((a, b) => a.seq - b.seq);
  return list;
}

function upsertMessage(
  old: ChatMessage[] | undefined,
  msg: ChatMessage,
): ChatMessage[] {
  const list = old ? [...old] : [];
  const idx = list.findIndex((m) => m.id === msg.id);
  if (idx >= 0) list[idx] = msg;
  else list.push(msg);
  return list;
}

/**
 * Subscribes to a session's server-sent event stream and folds the events into
 * the TanStack caches the UI already reads from:
 *  - `task_message` → merges into ['task-messages', taskId]
 *  - `status`       → updates the session's pending-task record
 *  - `done`         → inserts the assistant message and clears pending
 *  - `error`        → marks the pending task failed (a failure bubble renders)
 */
export function useChatStream(sessionId: string | undefined): void {
  const qc = useQueryClient();

  useEffect(() => {
    if (!sessionId) return;

    const onTaskMessage = (ev: { data: string }) => {
      const msg = safeParse<TaskMessage>(ev.data);
      if (!msg || !msg.taskId) return;
      qc.setQueryData<TaskMessage[]>(chatKeys.taskMessages(msg.taskId), (old) =>
        mergeTaskMessage(old, msg),
      );
    };

    const setPending = (next: PendingTask) => {
      // Cancel any in-flight GET /pending-task (e.g. from mount or resyncOnFirstOpen)
      // so a stale pre-completion response cannot overwrite an authoritative SSE update.
      void qc.cancelQueries({ queryKey: chatKeys.pending(sessionId) });
      qc.setQueryData<PendingTask>(chatKeys.pending(sessionId), next);
    };

    const onStatus = (ev: { data: string }) => {
      const data = safeParse<PendingTask>(ev.data);
      if (!data) return;
      setPending(data);
    };

    const onDone = (ev: { data: string }) => {
      const data = safeParse<ChatMessage | { message?: ChatMessage }>(ev.data);
      const message: ChatMessage | undefined =
        data && typeof data === "object" && "role" in data
          ? (data as ChatMessage)
          : (data as { message?: ChatMessage } | null)?.message;
      if (message) {
        qc.setQueryData<ChatMessage[]>(chatKeys.messages(sessionId), (old) =>
          upsertMessage(old, message),
        );
      }
      setPending({
        taskId: null,
        status: null,
        createdAt: null,
      });
      void qc.invalidateQueries({ queryKey: chatKeys.messages(sessionId) });
      void qc.invalidateQueries({ queryKey: chatKeys.sessions });
    };

    const onStreamError = (ev: { data: string }) => {
      // Only act on server-sent `event: error` frames that include a payload.
      if (!ev.data) return;
      const data = safeParse<{ taskId?: string | null; reason?: string }>(ev.data);
      setPending({
        taskId: data?.taskId ?? null,
        status: "failed",
        createdAt: null,
      });
      void qc.invalidateQueries({ queryKey: chatKeys.messages(sessionId) });
    };

    const handlers: Record<string, (ev: { data: string }) => void> = {
      task_message: onTaskMessage,
      status: onStatus,
      done: onDone,
      error: onStreamError,
    };
    return followStream(
      api.chat.stream(sessionId, {
        onEvent: (event, data) => handlers[event]?.({ data }),
        // Reconcile pending and message state on initial open as well as reconnects,
        // so a turn that ends before the stream subscribes cannot leave the composer stuck.
        resyncOnFirstOpen: true,
        resync: () => {
          void qc.invalidateQueries({ queryKey: chatKeys.messages(sessionId) });
          void qc.invalidateQueries({ queryKey: chatKeys.pending(sessionId) });
        },
      }),
    );
  }, [sessionId, qc]);
}
