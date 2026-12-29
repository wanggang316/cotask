import { useEffect } from "react";
import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import {
  botOutputSchema,
  botStatusSchema,
  type BotCharter,
  type BotMemorySnapshot,
  type BotMemoryTopic,
  type BotOutput,
  type ChannelEvent,
  type Project,
  type ProjectBot,
  type QuestionAnswerInput,
} from "@cotask/core";
import { api } from "@/lib/api";
import { followStream } from "@/lib/stream";
import { queryKeys } from "./queries";

export const botKeys = {
  bot: (projectId: string) => ["project-bot", projectId] as const,
  channel: (projectId: string) => ["project-channel", projectId] as const,
  output: (projectId: string) => ["project-bot-output", projectId] as const,
  charter: (projectId: string) => ["project-bot-charter", projectId] as const,
  memory: (projectId: string, q = "") => ["project-bot-memory", projectId, q] as const,
  topic: (projectId: string, slug: string) => ["project-bot-topic", projectId, slug] as const,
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
    const onChanged = () => {
      void qc.invalidateQueries({ queryKey: botKeys.bot(projectId) });
      void qc.invalidateQueries({ queryKey: botKeys.channel(projectId) });
      void qc.invalidateQueries({ queryKey: botKeys.charter(projectId) });
      void qc.invalidateQueries({ queryKey: ["project-bot-memory", projectId] });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    };
    const onOutput = (data: string) => {
      let next: BotOutput;
      try {
        next = botOutputSchema.parse(JSON.parse(data));
      } catch {
        return;
      }
      qc.setQueryData<BotOutput>(botKeys.output(projectId), (old) => mergeBotOutput(old, next));
    };
    return followStream(
      api.channel.stream(projectId, {
        onEvent: (event, data) => {
          if (event === "changed") onChanged();
          else if (event === "bot_output") onOutput(data);
        },
        resync: () => {
          onChanged();
          void qc.invalidateQueries({ queryKey: botKeys.output(projectId) });
        },
      }),
    );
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
    const onStatus = (raw: string) => {
      let data: { projectId?: string; botStatus?: string };
      try {
        data = JSON.parse(raw);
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
    return followStream(
      api.projects.stream({
        onEvent: (event, data) => {
          if (event === "bot_status") onStatus(data);
        },
        resync: () => void qc.invalidateQueries({ queryKey: queryKeys.projects }),
      }),
    );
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

export function useAnswerBotAsk(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (answers: QuestionAnswerInput[]) => api.channel.answer(projectId, answers),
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
        void qc.invalidateQueries({ queryKey: botKeys.charter(projectId) });
      }
    },
  });
}

export function useBotCharter(projectId: string | null): UseQueryResult<BotCharter> {
  return useQuery({
    queryKey: botKeys.charter(projectId ?? "none"),
    queryFn: () => api.channel.charter(projectId as string),
    enabled: !!projectId,
  });
}

export function useUpdateBotCharter(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: { purpose?: string; howIWork?: string; neverRules?: string }) =>
      api.channel.updateCharter(projectId, input),
    onSuccess: (ch) => {
      qc.setQueryData(botKeys.charter(projectId), ch);
    },
  });
}

export function useBotMemory(projectId: string | null, query = ""): UseQueryResult<BotMemorySnapshot> {
  return useQuery({
    queryKey: botKeys.memory(projectId ?? "none", query),
    queryFn: () => api.channel.memory(projectId as string, query || undefined),
    enabled: !!projectId,
  });
}

export function useAddBotMemoryFact(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (content: string) => api.channel.addMemoryFact(projectId, content),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["project-bot-memory", projectId] }),
  });
}

export function useForgetBotMemoryFact(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ factId, replaceWith }: { factId: string; replaceWith?: string }) =>
      api.channel.forgetMemoryFact(projectId, factId, replaceWith),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["project-bot-memory", projectId] }),
  });
}

export function useBotMemoryTopic(projectId: string | null, slug: string | null): UseQueryResult<BotMemoryTopic> {
  return useQuery({
    queryKey: botKeys.topic(projectId ?? "none", slug ?? ""),
    queryFn: () => api.channel.getMemoryTopic(projectId as string, slug as string),
    enabled: !!projectId && !!slug,
  });
}

export function useUpsertBotMemoryTopic(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ slug, title, content }: { slug: string; title?: string; content: string }) =>
      api.channel.upsertMemoryTopic(projectId, slug, { title, content }),
    onSuccess: (topic) => {
      qc.setQueryData(botKeys.topic(projectId, topic.slug), topic);
      void qc.invalidateQueries({ queryKey: ["project-bot-memory", projectId] });
    },
  });
}

export function useDeleteBotMemoryTopic(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (slug: string) => api.channel.deleteMemoryTopic(projectId, slug),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["project-bot-memory", projectId] }),
  });
}
