import { useMemo } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { sentClientIds, type RoomEvent } from "@cotask/core";
import { api } from "@/lib/api";
import { useAuth } from "@/auth/AuthContext";
import { roomKeys } from "./roomQueries";
import { useOutbox } from "./useOutbox";

/** The outbox of the signed-in person in the room of a task (ADR 0017). */
export function useRoomOutbox(taskId: string | null, events: readonly RoomEvent[] | undefined) {
  const qc = useQueryClient();
  const me = useAuth().user?.id;
  const sent = useMemo(() => (events && me ? sentClientIds(events, me) : undefined), [events, me]);
  return useOutbox<RoomEvent>("room", taskId, sent, () => ({
    api: {
      send: (t, id, text) => api.rooms.sendMessage(t, id, text),
      receipt: (t, id) => api.rooms.receipt(t, id),
    },
    verify: (e, item) => e.payload?.clientId === item.id,
    onAccepted: (event) => {
      const t = event.taskId;
      qc.setQueryData<RoomEvent[]>(roomKeys.events(t), (old) =>
        old && !old.some((e) => e.seq === event.seq) ? [...old, event].sort((a, b) => a.seq - b.seq) : old,
      );
      void qc.invalidateQueries({ queryKey: roomKeys.room(t) });
      void qc.invalidateQueries({ queryKey: roomKeys.events(t) });
      void qc.invalidateQueries({ queryKey: ["task", t] });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    },
  }));
}
