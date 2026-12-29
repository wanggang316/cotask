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
        void qc.cancelQueries({ queryKey: chatKeys.pending(sessionId) });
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

