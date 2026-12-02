import { useEffect } from "react";
import { Link, useParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { Bot, ChevronLeft, MessageSquare } from "lucide-react";
import { useAgents, useSettings } from "@/hooks/queries";
import {
  chatKeys,
  useCancelTask,
  useChatMessages,
  useChatSessions,
  usePendingTask,
  useSendMessage,
} from "@/hooks/chatQueries";
import { useChatStream } from "@/hooks/useChatStream";
import { useChatStore } from "@/store/useChatStore";
import { api } from "@/lib/api";
import { SessionList } from "@/components/chat/SessionList";
import { MessageList } from "@/components/chat/MessageList";
import { Composer } from "@/components/chat/Composer";
import { NewSessionModal } from "@/components/chat/NewSessionModal";
import { cn } from "@/lib/cn";
import { useTeamPath } from "@/team/TeamScope";

function Conversation({ sessionId }: { sessionId: string }) {
  const path = useTeamPath();
  const qc = useQueryClient();
  const sessions = useChatSessions();
  const agents = useAgents();
  const messages = useChatMessages(sessionId);
  const pending = usePendingTask(sessionId);
  const send = useSendMessage(sessionId);
  const cancel = useCancelTask(sessionId);
  const settings = useSettings();

  useChatStream(sessionId);

  const session = (sessions.data ?? []).find((s) => s.id === sessionId);
  const agent = session
    ? (agents.data ?? []).find((a) => a.id === session.agentId)
    : undefined;

  const showTimeline =
    typeof settings.data?.preferences?.chatShowTimeline === "boolean"
      ? (settings.data.preferences.chatShowTimeline as boolean)
      : true;

  const pendingTaskId = pending.data?.taskId ?? null;
  const pendingStatus = pending.data?.status ?? null;
  const running =
    !!pendingTaskId && pendingStatus !== "failed" && pendingStatus !== "done";

  // Mark the session read on open and whenever new messages land.
  const messageCount = messages.data?.length ?? 0;
  useEffect(() => {
    if (!session?.hasUnread) return;
    void api.chat.markRead(sessionId).then(() => {
      void qc.invalidateQueries({ queryKey: chatKeys.sessions });
    });
  }, [sessionId, messageCount, session?.hasUnread, qc]);

  return (
    <div className="flex h-full min-w-0 flex-1 flex-col">
      {/* Header */}
      <div className="flex items-center gap-2.5 border-b border-[var(--color-border)] bg-[var(--color-surface)]/80 px-4 py-3 backdrop-blur-sm">
        <Link
          to={path("/chat")}
          className="-ml-2 rounded-[var(--radius-md)] p-1.5 text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring md:hidden"
          aria-label="All chats"
        >
          <ChevronLeft size={18} />
        </Link>
        <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-elevated)] text-[var(--color-accent)]">
          <Bot size={15} />
        </div>
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-[14px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
            {session?.title || "Untitled chat"}
          </h1>
          {agent && (
            <div className="flex items-center gap-1.5 text-[11.5px] text-[var(--color-faint)]">
              <span
                className={cn(
                  "h-1.5 w-1.5 rounded-full",
                  agent.runtimeStatus === "online"
                    ? "bg-[var(--color-status-done)]"
                    : "bg-[var(--color-faint)]",
                )}
              />
              {agent.name} · {agent.provider}
            </div>
          )}
        </div>
        {running && (
          <span className="flex items-center gap-1.5 text-[11.5px] text-[var(--color-accent)]">
            <span className="h-2 w-2 animate-pulse rounded-full bg-[var(--color-accent)]" />
            Running
          </span>
        )}
      </div>

      {/* Messages */}
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-5">
        {messages.isLoading ? (
          <div className="flex h-full items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
            <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
            Loading messages…
          </div>
        ) : messageCount === 0 && !running ? (
          <div className="flex h-full flex-col items-center justify-center gap-2 text-center text-[var(--color-faint)]">
            <Bot size={26} />
            <div className="text-[13px]">Send a message to get started.</div>
          </div>
        ) : (
          <div className="mx-auto max-w-3xl">
            <MessageList
              messages={messages.data ?? []}
              pending={pending.data}
              showTimeline={showTimeline}
            />
          </div>
        )}
      </div>

      {/* Composer */}
      <Composer
        sessionId={sessionId}
        busy={running}
        onSend={(content) => send.mutate(content)}
        onCancel={
          pendingTaskId ? () => cancel.mutate(pendingTaskId) : undefined
        }
      />
    </div>
  );
}

function EmptyState() {
  const openNewSession = useChatStore((s) => s.openNewSession);
  return (
    <div className="hidden h-full flex-1 flex-col items-center justify-center gap-3 text-center md:flex">
      <div className="flex h-14 w-14 items-center justify-center rounded-[var(--radius-xl)] border border-[var(--color-border)] bg-[var(--color-panel)] text-[var(--color-faint)] shadow-[var(--shadow-md)]">
        <MessageSquare size={24} />
      </div>
      <div className="font-display text-[18px] font-semibold text-[var(--color-fg-strong)]">
        Your conversations
      </div>
      <p className="max-w-xs text-[13px] leading-relaxed text-[var(--color-faint)]">
        Select a conversation, or start a new one with one of your agents.
      </p>
      <button
        onClick={openNewSession}
        className="text-[13px] text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
      >
        New chat
      </button>
    </div>
  );
}

export function ChatPage() {
  const { sessionId } = useParams<{ sessionId: string }>();
  const newSessionOpen = useChatStore((s) => s.newSessionOpen);
  const closeNewSession = useChatStore((s) => s.closeNewSession);

  return (
    <div className="flex h-full">
      <SessionList activeId={sessionId} />
      {sessionId ? <Conversation key={sessionId} sessionId={sessionId} /> : <EmptyState />}
      <NewSessionModal open={newSessionOpen} onClose={closeNewSession} />
    </div>
  );
}
