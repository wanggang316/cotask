import { useEffect } from "react";
import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import {
  botOutputSchema,
  botStatusSchema,
  type BotOutput,
  type ChannelEvent,
  type Project,
  type ProjectBot,
} from "@cotask/core";
import { api } from "@/lib/api";
import { getToken } from "@/lib/token";
import { queryKeys } from "./queries";

export const botKeys = {
  bot: (projectId: string) => ["project-bot", projectId] as const,
  channel: (projectId: string) => ["project-channel", projectId] as const,
  output: (projectId: string) => ["project-bot-output", projectId] as const,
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
 * The output of the running turn of the bot so far, for the loading bubble.
 * The stream adds to it; it is read only while the bot works.
 */
export function useBotOutput(projectId: string | null, working: boolean): UseQueryResult<BotOutput> {
  return useQuery({
    queryKey: botKeys.output(projectId ?? "none"),
    queryFn: () => api.channel.output(projectId as string),
    enabled: !!projectId && working,
    // A new turn reads its output again at once.
    staleTime: 0,
  });
}

/**
 * Adds new lines of a turn to the output. Lines of another turn replace the
 * output; a line with a known seq replaces the earlier one.
 */
export function mergeBotOutput(old: BotOutput | undefined, next: BotOutput): BotOutput {
  if (!old || old.jobId !== next.jobId) {
    return { jobId: next.jobId, lines: [...next.lines].sort((a, b) => a.seq - b.seq) };
  }
  const bySeq = new Map(old.lines.map((l) => [l.seq, l]));
  for (const l of next.lines) bySeq.set(l.seq, l);
  return { jobId: next.jobId, lines: [...bySeq.values()].sort((a, b) => a.seq - b.seq) };
}

/**
 * Subscribes to the changes of a channel. The server says only that the
 * channel or the bot changed; both are read again, and the task lists too,
 * because the bot creates and moves tasks. The output of a running turn
 * comes with the events; a reconnect reads all again, because events can be
 * lost while the stream is down.
 */
export function useChannelStream(projectId: string | null): void {
  const qc = useQueryClient();
  useEffect(() => {
    if (!projectId) return;
    const es = new EventSource(api.channel.streamUrl(projectId, getToken()));
    let opened = false;
    const onChanged = () => {
      void qc.invalidateQueries({ queryKey: botKeys.bot(projectId) });
      void qc.invalidateQueries({ queryKey: botKeys.channel(projectId) });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    };
    const onOpen = () => {
      if (opened) {
        onChanged();
        void qc.invalidateQueries({ queryKey: botKeys.output(projectId) });
      }
      opened = true;
    };
    const onOutput = (e: MessageEvent<string>) => {
      let next: BotOutput;
      try {
        next = botOutputSchema.parse(JSON.parse(e.data));
      } catch {
        return;
      }
      qc.setQueryData<BotOutput>(botKeys.output(projectId), (old) => mergeBotOutput(old, next));
    };
    es.addEventListener("open", onOpen);
    es.addEventListener("changed", onChanged);
    es.addEventListener("bot_output", onOutput);
    return () => {
      es.removeEventListener("open", onOpen);
      es.removeEventListener("changed", onChanged);
      es.removeEventListener("bot_output", onOutput);
      es.close();
    };
  }, [projectId, qc]);
}

/**
 * Keeps the status of the bot of each project of the team current in the
 * list of the projects. An event names the project and its new status; a
 * reconnect reads the list again, because events can be lost while the
 * stream is down.
 */
export function useProjectsStream(teamId: string): void {
  const qc = useQueryClient();
  useEffect(() => {
    const es = new EventSource(api.projects.streamUrl(getToken()));
    let opened = false;
    const onOpen = () => {
      if (opened) void qc.invalidateQueries({ queryKey: queryKeys.projects });
      opened = true;
    };
    const onStatus = (e: MessageEvent<string>) => {
      let data: { projectId?: string; botStatus?: string };
      try {
        data = JSON.parse(e.data);
      } catch {
        return;
      }
      const { projectId } = data;
      if (!projectId) return;
      const botStatus = data.botStatus ? botStatusSchema.parse(data.botStatus) : null;
      qc.setQueryData<Project[]>(queryKeys.projects, (list) =>
        list?.map((p) => (p.id === projectId ? { ...p, botStatus } : p)),
      );
      void qc.invalidateQueries({ queryKey: botKeys.bot(projectId) });
    };
    es.addEventListener("open", onOpen);
    es.addEventListener("bot_status", onStatus);
    return () => {
      es.removeEventListener("open", onOpen);
      es.removeEventListener("bot_status", onStatus);
      es.close();
    };
  }, [teamId, qc]);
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
