import { useEffect, useSyncExternalStore } from "react";
import { Outbox, type OutboxApi, type OutboxItem, type OutboxKind, type OutboxOptions } from "@cotask/core";
import { getCurrentTeam } from "@/lib/team";
import { getToken } from "@/lib/token";
import { outboxStorage } from "@/lib/outboxStorage";
import { useAuth } from "@/auth/AuthContext";

// A send goes on when the person leaves the conversation and comes back.
const outboxes = new Map<string, Outbox<unknown>>();

const empty: readonly OutboxItem[] = [];
const noop = () => () => {};

export interface OutboxSetup<E> {
  api: OutboxApi<E>;
  onAccepted: (accepted: E) => void;
  verify?: OutboxOptions<E>["verify"];
  make?: (opts: OutboxOptions<E>) => Outbox<E>;
}

/**
 * The outbox of the signed-in person in one conversation (ADR 0017):
 * messages show at once and survive a reload until the server has them.
 * `sentIds` are the client ids that the conversation already shows. The
 * box is null until the person and the team are known.
 */
export function useOutbox<E>(
  kind: OutboxKind,
  target: string | null | undefined,
  sentIds: readonly string[] | undefined,
  setup: () => OutboxSetup<E>,
): { box: Outbox<E> | null; items: readonly OutboxItem[] } {
  const userId = useAuth().user?.id;
  const teamId = getCurrentTeam();
  let box: Outbox<E> | null = null;
  if (userId && teamId && target) {
    const key = `${kind}/${userId}/${teamId}/${target}`;
    box = (outboxes.get(key) as Outbox<E> | undefined) ?? null;
    if (!box) {
      const s = setup();
      const opts: OutboxOptions<E> = {
        api: s.api,
        storage: outboxStorage(),
        kind,
        projectId: target,
        userId,
        teamId,
        scope: () => `${getToken() ?? ""}/${getCurrentTeam() ?? ""}`,
        onAccepted: s.onAccepted,
        ...(s.verify ? { verify: s.verify } : {}),
      };
      box = s.make ? s.make(opts) : new Outbox<E>(opts);
      outboxes.set(key, box as Outbox<unknown>);
      void box.restore();
    }
  }
  const items = useSyncExternalStore(box?.subscribe ?? noop, box?.getSnapshot ?? (() => empty));
  const idsKey = sentIds?.join(",");
  useEffect(() => {
    if (box && sentIds) box.reconcile(sentIds);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [box, idsKey, items]);
  return { box, items };
}
