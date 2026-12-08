import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";
import type {
  ChatMessage,
  ChatSession,
  PendingTask,
  SendChatMessageResponse,
  TaskMessage,
} from "@cotask/core";
import { api } from "@/lib/api";

export const chatKeys = {
  sessions: ["chat-sessions"] as const,
  session: (id: string) => ["chat-session", id] as const,
  messages: (sessionId: string) => ["chat-messages", sessionId] as const,
  pending: (sessionId: string) => ["pending-task", sessionId] as const,
  taskMessages: (taskId: string) => ["task-messages", taskId] as const,
};

export function useChatSessions(): UseQueryResult<ChatSession[]> {
  return useQuery({
    queryKey: chatKeys.sessions,
    queryFn: () => api.chat.listSessions(),
  });
}

export function useChatMessages(
  sessionId: string | undefined,
): UseQueryResult<ChatMessage[]> {
  return useQuery({
    queryKey: chatKeys.messages(sessionId ?? "none"),
    queryFn: () => api.chat.listMessages(sessionId as string),
    enabled: !!sessionId,
  });
}

export function usePendingTask(
  sessionId: string | undefined,
): UseQueryResult<PendingTask> {
  return useQuery({
    queryKey: chatKeys.pending(sessionId ?? "none"),
    queryFn: () => api.chat.pendingTask(sessionId as string),
    enabled: !!sessionId,
  });
}

export function useTaskMessages(
  taskId: string | undefined,
): UseQueryResult<TaskMessage[]> {
  return useQuery({
    queryKey: chatKeys.taskMessages(taskId ?? "none"),
    queryFn: () => api.chat.taskMessages(taskId as string),
    enabled: !!taskId,
    // Live updates arrive via the SSE stream; this is only the initial backfill.
    staleTime: 60_000,
  });
}

export function useCreateSession() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: { agentId: string; title?: string }) =>
      api.chat.createSession(input),
    onSuccess: () => qc.invalidateQueries({ queryKey: chatKeys.sessions }),
  });
}

/** The title of a new chat: the first line of its first message, cut short. */
export function chatTitleFor(message: string): string {
  const line = (message.split(/\r?\n/).find((l) => l.trim()) ?? message).trim();
  return line.length > 60 ? `${line.slice(0, 60)}…` : line;
}

/**
 * Starts a chat with an agent: makes the session, titled by the first
 * message, and sends that message. Resolves to the new session.
 */
export function useStartChat() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (input: { agentId: string; content: string }) => {
      const session = await api.chat.createSession({
        agentId: input.agentId,
        title: chatTitleFor(input.content),
      });
      const res = await api.chat.sendMessage(session.id, input.content);
      qc.setQueryData<PendingTask>(chatKeys.pending(session.id), {
        taskId: res.taskId,
        status: "running",
        createdAt: res.createdAt,
      });
      return session;
    },
    onSettled: () => qc.invalidateQueries({ queryKey: chatKeys.sessions }),
  });
}

export function useUpdateSession() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, title }: { id: string; title: string }) =>
      api.chat.updateSession(id, { title }),
    onSuccess: (session) => {
      qc.setQueryData(chatKeys.session(session.id), session);
      void qc.invalidateQueries({ queryKey: chatKeys.sessions });
    },
  });
}

export function useDeleteSession() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.chat.deleteSession(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: chatKeys.sessions }),
  });
}

export function useCancelTask(sessionId: string | undefined) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (taskId: string) => api.chat.cancelTask(taskId),
    onSuccess: () => {
      if (sessionId) {
        qc.setQueryData<PendingTask>(chatKeys.pending(sessionId), {
          taskId: null,
          status: null,
          createdAt: null,
        });
        void qc.invalidateQueries({ queryKey: chatKeys.messages(sessionId) });
      }
    },
  });
}

/**
 * Optimistically appends the user bubble, fires the send, then reconciles the
 * optimistic id with the server message id and marks the task pending so the
 * live timeline can attach.
 */
export function useSendMessage(sessionId: string) {
  const qc = useQueryClient();
  return useMutation<
    SendChatMessageResponse,
    Error,
    string,
    { previous: ChatMessage[] | undefined; optimisticId: string }
  >({
    mutationFn: (content: string) => api.chat.sendMessage(sessionId, content),
    onMutate: async (content) => {
      await qc.cancelQueries({ queryKey: chatKeys.messages(sessionId) });
      const previous = qc.getQueryData<ChatMessage[]>(chatKeys.messages(sessionId));
      const optimisticId = `optimistic-${Date.now()}`;
      const optimistic: ChatMessage = {
        id: optimisticId,
        chatSessionId: sessionId,
        role: "user",
        content,
        taskId: null,
        createdAt: new Date().toISOString(),
      };
      qc.setQueryData<ChatMessage[]>(chatKeys.messages(sessionId), (old) => [
        ...(old ?? []),
        optimistic,
      ]);
      return { previous, optimisticId };
    },
    onError: (_e, _content, ctx) => {
      if (ctx?.previous) {
        qc.setQueryData(chatKeys.messages(sessionId), ctx.previous);
      }
    },
    onSuccess: (res, _content, ctx) => {
      qc.setQueryData<ChatMessage[]>(chatKeys.messages(sessionId), (old) =>
        (old ?? []).map((m) =>
          m.id === ctx.optimisticId
            ? { ...m, id: res.messageId, createdAt: res.createdAt }
            : m,
        ),
      );
      qc.setQueryData<PendingTask>(chatKeys.pending(sessionId), {
        taskId: res.taskId,
        status: "running",
        createdAt: res.createdAt,
      });
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: chatKeys.sessions });
    },
  });
}
