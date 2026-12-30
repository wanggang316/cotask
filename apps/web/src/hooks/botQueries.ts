import { useEffect } from "react";
import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import {
  botOutputSchema,
  botStatusSchema,
  type BotCharter,
  type BotChat,
  type BotMemorySnapshot,
  type BotMemoryTopic,
  type BotOutput,
  type BotSettings,
  type BotSuggestion,
  type BotWorkItem,
  type ChannelEvent,
  type LookAroundSettings,
  type Project,
  type ProjectBot,
  type QuestionAnswerInput,
  type TeamBot,
  type AgentMail,
} from "@cotask/core";
import { api } from "@/lib/api";
import { followStream } from "@/lib/stream";
import { queryKeys } from "./queries";

export const botKeys = {
  bot: (projectId: string, chatId?: string | null) => ["project-bot", projectId, chatId ?? "home"] as const,
  channel: (projectId: string, chatId?: string | null) => ["project-channel", projectId, chatId ?? "home"] as const,
  output: (projectId: string, chatId?: string | null) => ["project-bot-output", projectId, chatId ?? "home"] as const,
  charter: (projectId: string) => ["project-bot-charter", projectId] as const,
  memory: (projectId: string, q = "") => ["project-bot-memory", projectId, q] as const,
  topic: (projectId: string, slug: string) => ["project-bot-topic", projectId, slug] as const,
  settings: (projectId: string) => ["project-bot-settings", projectId] as const,
  work: (projectId: string, all = false) => ["project-bot-work", projectId, all] as const,
  chats: (projectId: string, includeClosed = false) => ["project-bot-chats", projectId, includeClosed] as const,
  lookAround: (projectId: string) => ["project-bot-look-around", projectId] as const,
  suggestions: (projectId: string, status = "open") => ["project-bot-suggestions", projectId, status] as const,
  teamBots: ["team-bots"] as const,
  mail: (projectId?: string) => ["agent-mail", projectId ?? "all"] as const,
};

/** Who the bot of a project is, and whether it works, pauses or asks. */
export function useProjectBot(projectId: string | null, chatId?: string | null): UseQueryResult<ProjectBot> {
  return useQuery({
    queryKey: botKeys.bot(projectId ?? "none", chatId),
    queryFn: () => api.channel.bot(projectId as string, chatId || undefined),
    enabled: !!projectId,
  });
}

/** The newest events of the channel of a project, oldest first. */
export function useChannel(projectId: string | null, chatId?: string | null): UseQueryResult<ChannelEvent[]> {
  return useQuery({
    queryKey: botKeys.channel(projectId ?? "none", chatId),
    queryFn: () => api.channel.events(projectId as string, 0, chatId || undefined),
    enabled: !!projectId,
  });
}

/**
 * The output of the running turn of the bot so far, for the loading bubble.
 * The stream adds to it; it is read only while the bot works.
 */
export function useBotOutput(projectId: string | null, working: boolean, chatId?: string | null): UseQueryResult<BotOutput> {
  return useQuery({
    queryKey: botKeys.output(projectId ?? "none", chatId),
    queryFn: () => api.channel.output(projectId as string, chatId || undefined),
    enabled: !!projectId && working,
    // A new turn reads its output again at once.
    staleTime: 0,
  });
}

/**
 * Adds new lines of a turn to the output. Lines of another turn replace the
 * output; a line with a known seq replaces the earlier one. Frames for a
 * different chat scope are ignored.
 */
export function mergeBotOutput(old: BotOutput | undefined, next: BotOutput): BotOutput {
  if (old && (old.chatId ?? "") !== (next.chatId ?? "")) {
    return old;
  }
  if (!old || old.jobId !== next.jobId) {
    return {
      jobId: next.jobId,
      chatId: next.chatId ?? undefined,
      lines: [...next.lines].sort((a, b) => a.seq - b.seq),
    };
  }
  const bySeq = new Map(old.lines.map((l) => [l.seq, l]));
  for (const l of next.lines) bySeq.set(l.seq, l);
  return {
    jobId: next.jobId,
    chatId: next.chatId ?? old.chatId ?? undefined,
    lines: [...bySeq.values()].sort((a, b) => a.seq - b.seq),
  };
}

/**
 * Subscribes to the changes of a channel. The server says only that the
 * channel or the bot changed; both are read again, and the task lists too,
 * because the bot creates and moves tasks. The output of a running turn
 * comes with the events; a reconnect reads all again, because events can be
 * lost while the stream is down.
 */
export function useChannelStream(projectId: string | null, chatId?: string | null): void {
  const qc = useQueryClient();
  useEffect(() => {
    if (!projectId) return;
    const onChanged = () => {
      void qc.invalidateQueries({ queryKey: ["project-bot", projectId] });
      void qc.invalidateQueries({ queryKey: ["project-channel", projectId] });
      void qc.invalidateQueries({ queryKey: ["project-bot-chats", projectId] });
      void qc.invalidateQueries({ queryKey: ["project-bot-work", projectId] });
      void qc.invalidateQueries({ queryKey: ["project-bot-suggestions", projectId] });
      void qc.invalidateQueries({ queryKey: botKeys.lookAround(projectId) });
      void qc.invalidateQueries({ queryKey: botKeys.settings(projectId) });
      void qc.invalidateQueries({ queryKey: botKeys.charter(projectId) });
      void qc.invalidateQueries({ queryKey: ["project-bot-memory", projectId] });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    };
    const activeChatId = chatId ?? "";
    const onOutput = (data: string) => {
      let next: BotOutput;
      try {
        next = botOutputSchema.parse(JSON.parse(data));
      } catch {
        return;
      }
      if ((next.chatId ?? "") !== activeChatId) return;
      qc.setQueryData<BotOutput>(botKeys.output(projectId, chatId), (old) => mergeBotOutput(old, next));
    };
    return followStream(
      api.channel.stream(projectId, {
        onEvent: (event, data) => {
          if (event === "changed") onChanged();
          else if (event === "bot_output") onOutput(data);
        },
        resync: () => {
          onChanged();
          void qc.invalidateQueries({ queryKey: ["project-bot-output", projectId] });
        },
      }),
    );
  }, [projectId, chatId, qc]);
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
  void qc.invalidateQueries({ queryKey: ["project-bot", projectId] });
  void qc.invalidateQueries({ queryKey: ["project-channel", projectId] });
  void qc.invalidateQueries({ queryKey: ["project-bot-chats", projectId] });
}

export function usePostChannelMessage(projectId: string, chatId?: string | null) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (text: string) => api.channel.post(projectId, text, [], chatId || undefined),
    onSettled: () => invalidateChannel(qc, projectId),
  });
}

export function useAnswerBotAsk(projectId: string, chatId?: string | null) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (answers: QuestionAnswerInput[]) => api.channel.answer(projectId, answers, chatId || undefined),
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

export function useBotSettings(projectId: string | null): UseQueryResult<BotSettings> {
  return useQuery({
    queryKey: botKeys.settings(projectId ?? "none"),
    queryFn: () => api.channel.settings(projectId as string),
    enabled: !!projectId,
  });
}

export function useUpdateBotSettings(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: {
      codeWorkMode?: "delegate" | "direct";
      askMode?: "structured" | "chat";
      defaultModel?: string;
      defaultThinkingLevel?: string;
    }) => api.channel.updateSettings(projectId, input),
    onSuccess: (s) => {
      qc.setQueryData(botKeys.settings(projectId), s);
    },
  });
}

export function useBotWork(projectId: string | null, all = false): UseQueryResult<BotWorkItem[]> {
  return useQuery({
    queryKey: botKeys.work(projectId ?? "none", all),
    queryFn: () => api.channel.work(projectId as string, all),
    enabled: !!projectId,
  });
}

export function useForgetBotWork(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (chatId?: string | null) => api.channel.forgetWork(projectId, chatId || undefined),
    onSettled: () => {
      invalidateChannel(qc, projectId);
      void qc.invalidateQueries({ queryKey: ["project-bot-work", projectId] });
    },
  });
}

export function useBotChats(projectId: string | null, includeClosed = false): UseQueryResult<BotChat[]> {
  return useQuery({
    queryKey: botKeys.chats(projectId ?? "none", includeClosed),
    queryFn: () => api.channel.chats(projectId as string, includeClosed ? "all" : "open"),
    enabled: !!projectId,
  });
}

export function useCreateBotChat(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (title: string) => api.channel.createChat(projectId, { title }),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["project-bot-chats", projectId] }),
  });
}

export function useCloseBotChat(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (chatId: string) => api.channel.closeChat(projectId, chatId),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["project-bot-chats", projectId] }),
  });
}

export function useOpenBotChat(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (chatId: string) => api.channel.openChat(projectId, chatId),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["project-bot-chats", projectId] }),
  });
}

export function useNewBotChat(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (chatId?: string | null) => api.channel.newChat(projectId, chatId || undefined),
    onSettled: () => invalidateChannel(qc, projectId),
  });
}

export function useLookAround(projectId: string | null): UseQueryResult<LookAroundSettings> {
  return useQuery({
    queryKey: botKeys.lookAround(projectId ?? "none"),
    queryFn: () => api.channel.lookAround(projectId as string),
    enabled: !!projectId,
  });
}

export function useUpdateLookAround(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: { enabled?: boolean; intervalMin?: number; focus?: string }) =>
      api.channel.updateLookAround(projectId, input),
    onSuccess: (cfg) => qc.setQueryData(botKeys.lookAround(projectId), cfg),
  });
}

export function useRunLookAround(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (focus?: string) => api.channel.runLookAround(projectId, focus),
    onSuccess: () => void qc.invalidateQueries({ queryKey: botKeys.lookAround(projectId) }),
  });
}

export function useBotSuggestions(
  projectId: string | null,
  status: "open" | "accepted" | "dismissed" | "snoozed" | "all" = "open",
): UseQueryResult<BotSuggestion[]> {
  return useQuery({
    queryKey: botKeys.suggestions(projectId ?? "none", status),
    queryFn: () => api.channel.suggestions(projectId as string, status),
    enabled: !!projectId,
  });
}

export function useAcceptBotSuggestion(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (suggestionId: string) => api.channel.acceptSuggestion(projectId, suggestionId),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["project-bot-suggestions", projectId] });
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    },
  });
}

export function useDismissBotSuggestion(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (suggestionId: string) => api.channel.dismissSuggestion(projectId, suggestionId),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["project-bot-suggestions", projectId] }),
  });
}

export function useSnoozeBotSuggestion(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ suggestionId, days = 7 }: { suggestionId: string; days?: number }) =>
      api.channel.snoozeSuggestion(projectId, suggestionId, { days }),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["project-bot-suggestions", projectId] }),
  });
}

export function useTeamBots(): UseQueryResult<TeamBot[]> {
  return useQuery({
    queryKey: botKeys.teamBots,
    queryFn: () => api.bots.list(),
  });
}

export function useAgentMail(projectId?: string): UseQueryResult<AgentMail[]> {
  return useQuery({
    queryKey: botKeys.mail(projectId),
    queryFn: () => api.mail.list(projectId ? { projectId } : {}),
  });
}
