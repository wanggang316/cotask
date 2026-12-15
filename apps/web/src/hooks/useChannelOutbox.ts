import { useEffect, useSyncExternalStore } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ChannelOutbox, type ChannelEvent, type OutboxItem } from "@cotask/core";
import { api } from "@/lib/api";
import { getCurrentTeam } from "@/lib/team";
import { getToken } from "@/lib/token";
import { outboxStorage } from "@/lib/outboxStorage";
import { useAuth } from "@/auth/AuthContext";
import { botKeys } from "./botQueries";

// A send goes on when the person leaves the channel and comes back.
const outboxes = new Map<string, ChannelOutbox>();

const empty: readonly OutboxItem[] = [];
const noop = () => () => {};

/**
 * The outbox of the signed-in person in the channel of a project
 * (ADR 0017): messages show at once and survive a reload until the server
 * has them. Null until the person and the team are known.
 */
export function useChannelOutbox(projectId: string, events: readonly ChannelEvent[] | undefined) {
  const qc = useQueryClient();
  const userId = useAuth().user?.id;
  const teamId = getCurrentTeam();
  let box: ChannelOutbox | null = null;
  if (userId && teamId && projectId) {
    const key = `${userId}/${teamId}/${projectId}`;
    box = outboxes.get(key) ?? null;
    if (!box) {
      box = new ChannelOutbox({
        api: {
          upload: (p, blob, name) => api.channel.uploadFile(p, blob, name),
          send: (p, id, text, fileIds) => api.channel.send(p, id, text, fileIds),
          receipt: (p, id) => api.channel.receipt(p, id),
        },
        storage: outboxStorage(),
        projectId,
        userId,
        teamId,
        scope: () => `${getToken() ?? ""}/${getCurrentTeam() ?? ""}`,
        onAccepted: (event) => {
          qc.setQueryData<ChannelEvent[]>(botKeys.channel(projectId), (old) =>
            old && !old.some((e) => e.seq === event.seq) ? [...old, event].sort((a, b) => a.seq - b.seq) : old,
          );
          void qc.invalidateQueries({ queryKey: botKeys.channel(projectId) });
          void qc.invalidateQueries({ queryKey: botKeys.bot(projectId) });
          void qc.invalidateQueries({ queryKey: ["tasks"] });
        },
      });
      outboxes.set(key, box);
      void box.restore();
    }
  }
  const items = useSyncExternalStore(box?.subscribe ?? noop, box?.getSnapshot ?? (() => empty));
  useEffect(() => {
    if (box && events) box.reconcile(events);
  }, [box, events, items]);
  return { box, items };
}
