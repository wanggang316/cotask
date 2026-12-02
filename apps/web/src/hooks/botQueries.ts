import { useEffect } from "react";
import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import type { ChannelEvent, ProjectBot } from "@cotask/core";
import { api } from "@/lib/api";
import { getToken } from "@/lib/token";

export const botKeys = {
  bot: (projectId: string) => ["project-bot", projectId] as const,
  channel: (projectId: string) => ["project-channel", projectId] as const,
};

/** Who the bot of a project is, and whether it works, pauses or asks. */
export function useProjectBot(projectId: string | null): UseQueryResult<ProjectBot> {
  return useQuery({
    queryKey: botKeys.bot(projectId ?? "none"),
    queryFn: () => api.channel.bot(projectId as string),
    enabled: !!projectId,
  });
}

/** The newest events of the channel of a project, oldest first. */
export function useChannel(projectId: string | null): UseQueryResult<ChannelEvent[]> {
  return useQuery({
    queryKey: botKeys.channel(projectId ?? "none"),
    queryFn: () => api.channel.events(projectId as string),
    enabled: !!projectId,
  });
}

/**
 * Subscribes to the changes of a channel. The server says only that the
 * channel or the bot changed; both are read again, and the task lists too,
 * because the bot creates and moves tasks.
 */
export function useChannelStream(projectId: string | null): void {
  const qc = useQueryClient();
  useEffect(() => {
    if (!projectId) return;
    const es = new EventSource(api.channel.streamUrl(projectId, getToken()));
    const onChanged = () => {
      void qc.invalidateQueries({ queryKey: botKeys.bot(projectId) });
      void qc.invalidateQueries({ queryKey: botKeys.channel(projectId) });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    };
    es.addEventListener("changed", onChanged);
    return () => {
      es.removeEventListener("changed", onChanged);
      es.close();
    };
  }, [projectId, qc]);
}

function invalidateChannel(qc: ReturnType<typeof useQueryClient>, projectId: string) {
  void qc.invalidateQueries({ queryKey: botKeys.bot(projectId) });
  void qc.invalidateQueries({ queryKey: botKeys.channel(projectId) });
}

export function usePostChannelMessage(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (text: string) => api.channel.post(projectId, text),
    onSettled: () => invalidateChannel(qc, projectId),
  });
}

/**
 * Writes a message with files. The files go up one after another first;
 * `onUploaded` gives the id of each one that is up, so that a retry after a
 * failure does not upload it again.
 */
export function usePostChannelMessageWithFiles(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (v: {
      text: string;
      files: { file: File; id?: string }[];
      onUploaded: (file: File, id: string) => void;
    }) => {
      const ids: string[] = [];
      for (const f of v.files) {
        if (f.id) {
          ids.push(f.id);
          continue;
        }
        const att = await api.channel.uploadFile(projectId, f.file);
        v.onUploaded(f.file, att.id);
        ids.push(att.id);
      }
      await api.channel.post(projectId, v.text, ids);
    },
    onSettled: () => invalidateChannel(qc, projectId),
  });
}

/** Applies or dismisses a proposal of the bot. An applied change can touch the states and the settings. */
export function useDecideProposal(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ seq, apply }: { seq: number; apply: boolean }) =>
      apply ? api.channel.apply(projectId, seq) : api.channel.dismiss(projectId, seq),
    onSettled: (_d, _e, { apply }) => {
      invalidateChannel(qc, projectId);
      if (apply) {
        void qc.invalidateQueries({ queryKey: ["projects"] });
        void qc.invalidateQueries({ queryKey: ["project-states", projectId] });
        void qc.invalidateQueries({ queryKey: ["project-repos", projectId] });
      }
    },
  });
}
