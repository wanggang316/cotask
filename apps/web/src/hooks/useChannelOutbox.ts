import { useMemo } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ChannelOutbox, sentClientIds, type ChannelEvent } from "@cotask/core";
import { api } from "@/lib/api";
import { useAuth } from "@/auth/AuthContext";
import { botKeys } from "./botQueries";
import { useOutbox } from "./useOutbox";

/** The outbox of the signed-in person in the channel (or topic chat) of a project (ADR 0017). */
export function useChannelOutbox(
  projectId: string,
  events: readonly ChannelEvent[] | undefined,
  chatId?: string | null,
) {
  const qc = useQueryClient();
  const me = useAuth().user?.id;
  const sent = useMemo(() => (events && me ? sentClientIds(events, me) : undefined), [events, me]);
  const scopeTarget = chatId ? `${projectId}:${chatId}` : projectId;
  return useOutbox<ChannelEvent>("channel", scopeTarget, sent, () => ({
    api: {
      upload: (_p, blob, name) => api.channel.uploadFile(projectId, blob, name),
      send: (_p, id, text, fileIds, replyTo) =>
        api.channel.send(
          projectId,
          id,
          text,
          fileIds,
          chatId || undefined,
          !chatId && replyTo ? { projectId, seq: replyTo.seq, part: replyTo.part } : undefined,
        ),
      receipt: (_p, id) => api.channel.receipt(projectId, id, chatId || undefined),
    },
    make: (opts) => new ChannelOutbox(opts),
    onAccepted: (event) => {
      qc.setQueryData<ChannelEvent[]>(botKeys.channel(projectId, chatId), (old) =>
        old && !old.some((e) => e.seq === event.seq) ? [...old, event].sort((a, b) => a.seq - b.seq) : old,
      );
      void qc.invalidateQueries({ queryKey: ["project-channel", projectId] });
      void qc.invalidateQueries({ queryKey: ["project-bot", projectId] });
      void qc.invalidateQueries({ queryKey: ["project-bot-chats", projectId] });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    },
  }));
}
