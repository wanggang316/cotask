import { useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { ChatMessage, PendingTask, TaskMessage } from "@cotask/core";
import { api } from "@/lib/api";
import { getToken } from "@/lib/token";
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
    const url = api.chat.streamUrl(sessionId, getToken());
    const es = new EventSource(url);

    const onTaskMessage = (ev: MessageEvent) => {
      const msg = safeParse<TaskMessage>(ev.data);
      if (!msg || !msg.taskId) return;
      qc.setQueryData<TaskMessage[]>(chatKeys.taskMessages(msg.taskId), (old) =>
        mergeTaskMessage(old, msg),
      );
    };

    const onStatus = (ev: MessageEvent) => {
      const data = safeParse<PendingTask>(ev.data);
      if (!data) return;
      qc.setQueryData<PendingTask>(chatKeys.pending(sessionId), data);
    };

    const onDone = (ev: MessageEvent) => {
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
      qc.setQueryData<PendingTask>(chatKeys.pending(sessionId), {
        taskId: null,
        status: null,
        createdAt: null,
      });
      void qc.invalidateQueries({ queryKey: chatKeys.messages(sessionId) });
      void qc.invalidateQueries({ queryKey: chatKeys.sessions });
    };

    const onStreamError = (ev: MessageEvent) => {
      // The native EventSource 'error' (connection drop) carries no data; only
      // act on server-sent `event: error` frames that include a payload.
      if (!ev.data) return;
      const data = safeParse<{ taskId?: string | null; reason?: string }>(ev.data);
      qc.setQueryData<PendingTask>(chatKeys.pending(sessionId), {
        taskId: data?.taskId ?? null,
        status: "failed",
        createdAt: null,
      });
      void qc.invalidateQueries({ queryKey: chatKeys.messages(sessionId) });
    };

    es.addEventListener("task_message", onTaskMessage as EventListener);
    es.addEventListener("status", onStatus as EventListener);
    es.addEventListener("done", onDone as EventListener);
    es.addEventListener("error", onStreamError as EventListener);

    return () => {
      es.removeEventListener("task_message", onTaskMessage as EventListener);
      es.removeEventListener("status", onStatus as EventListener);
      es.removeEventListener("done", onDone as EventListener);
      es.removeEventListener("error", onStreamError as EventListener);
      es.close();
    };
  }, [sessionId, qc]);
}
