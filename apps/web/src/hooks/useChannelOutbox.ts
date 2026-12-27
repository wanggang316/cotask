import { useMemo } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ChannelOutbox, sentClientIds, type ChannelEvent } from "@cotask/core";
import { api } from "@/lib/api";
import { useAuth } from "@/auth/AuthContext";
import { botKeys } from "./botQueries";
import { useOutbox } from "./useOutbox";

/** The outbox of the signed-in person in the channel of a project (ADR 0017). */
export function useChannelOutbox(projectId: string, events: readonly ChannelEvent[] | undefined) {
  const qc = useQueryClient();
  const me = useAuth().user?.id;
  const sent = useMemo(() => (events && me ? sentClientIds(events, me) : undefined), [events, me]);
  return useOutbox<ChannelEvent>("channel", projectId, sent, () => ({
    api: {
      upload: (p, blob, name) => api.channel.uploadFile(p, blob, name),
      send: (p, id, text, fileIds) => api.channel.send(p, id, text, fileIds),
      receipt: (p, id) => api.channel.receipt(p, id),
    },
    make: (opts) => new ChannelOutbox(opts),
    onAccepted: (event) => {
      qc.setQueryData<ChannelEvent[]>(botKeys.channel(projectId), (old) =>
        old && !old.some((e) => e.seq === event.seq) ? [...old, event].sort((a, b) => a.seq - b.seq) : old,
      );
      void qc.invalidateQueries({ queryKey: botKeys.channel(projectId) });
      void qc.invalidateQueries({ queryKey: botKeys.bot(projectId) });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    },
  }));
}
