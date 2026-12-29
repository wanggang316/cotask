import { useMemo } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { ChatMessage, PendingTask, SendChatMessageResponse } from "@cotask/core";
import { api } from "@/lib/api";
import { chatKeys } from "./chatQueries";
import { useOutbox } from "./useOutbox";

/**
 * The outbox of the signed-in person in a chat session (ADR 0017). A
 * message keeps its client id as its id on the server.
 */
export function useChatOutbox(sessionId: string | undefined, messages: readonly ChatMessage[] | undefined) {
  const qc = useQueryClient();
  const sent = useMemo(() => messages?.map((m) => m.id), [messages]);
  return useOutbox<SendChatMessageResponse>("chat", sessionId, sent, () => ({
    api: {
      send: (s, id, text) => api.chat.sendMessageOnce(s, id, text),
      receipt: (s, id) => api.chat.receipt(s, id),
    },
    verify: (res, item) => res.messageId === item.id,
    onAccepted: (res) => {
      if (!sessionId) return;
      void qc.cancelQueries({ queryKey: chatKeys.pending(sessionId) });
      qc.setQueryData<PendingTask>(chatKeys.pending(sessionId), {
        taskId: res.taskId,
        status: "running",
        createdAt: res.createdAt,
      });
      void qc.invalidateQueries({ queryKey: chatKeys.messages(sessionId) });
      void qc.invalidateQueries({ queryKey: chatKeys.sessions });
    },
  }));
}
