import { useEffect } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { ChannelEvent, ChooseChannelRouteInput, ProjectBot } from "@cotask/core";
import { api } from "@/lib/api";
import { botKeys } from "./botQueries";

/** Chooses a destination issue (or `"new"`) for a pending channel message part. */
export function useChooseChannelRoute(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: ChooseChannelRouteInput) => api.channel.chooseRoute(projectId, input),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ["project-channel", projectId] });
      void qc.invalidateQueries({ queryKey: ["project-bot", projectId] });
      void qc.invalidateQueries({ queryKey: ["project-bot-chats", projectId] });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    },
  });
}

/**
 * Refreshes live ownerWork badges while Home Channel has active handoffs or
 * routed parts. Task claims and room turns do not emit channel stream events.
 */
export function useWatchOwnerWork(
  projectId: string | null,
  chatId: string | null,
  events: readonly ChannelEvent[] | undefined,
  bot: ProjectBot | undefined,
): void {
  const qc = useQueryClient();
  const hasOwnerWork = Object.keys(bot?.ownerWork ?? {}).length > 0;
  const hasRoutedEvents =
    events?.some((e) => e.payload.action === "handoff" || e.parts.length > 0) ?? false;
  const active = Boolean(projectId && !chatId && (hasOwnerWork || hasRoutedEvents));

  useEffect(() => {
    if (!active || !projectId) return;
    const timer = window.setInterval(() => {
      void qc.invalidateQueries({ queryKey: botKeys.bot(projectId, null) });
    }, 4000);
    return () => window.clearInterval(timer);
  }, [active, projectId, qc]);
}
