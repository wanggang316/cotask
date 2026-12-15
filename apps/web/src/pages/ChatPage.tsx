import { useEffect, useRef, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { ChevronDown, ChevronLeft, History } from "lucide-react";
import { AgentIconTile } from "@/components/agents/AgentIcon";
import { useAgents, useSettings } from "@/hooks/queries";
import {
  chatKeys,
  useCancelTask,
  useChatMessages,
  useChatSessions,
  usePendingTask,
  useStartChat,
} from "@/hooks/chatQueries";
import { useChatStream } from "@/hooks/useChatStream";
import { useChatOutbox } from "@/hooks/useChatOutbox";
import { PendingMessage } from "@/components/chat/PendingMessage";
import { useChatStore } from "@/store/useChatStore";
import { api } from "@/lib/api";
import { SessionList } from "@/components/chat/SessionList";
import { MessageList } from "@/components/chat/MessageList";
import { Composer } from "@/components/chat/Composer";
import { AgentMark } from "@/components/room/RoomTimeline";
import { Button } from "@/components/ui/Button";
import { ScrollToEndButton } from "@/components/ui/ScrollToEndButton";
import { Dropdown, DropdownItem } from "@/components/ui/Dropdown";
import { useSettingsLink } from "@/components/settings/SettingsSection";
import { useAuth } from "@/auth/AuthContext";
import { ownAgents } from "@/lib/agents";
import { cn } from "@/lib/cn";
import { useTeamPath } from "@/team/TeamScope";

function Conversation({ sessionId }: { sessionId: string }) {
  const path = useTeamPath();
  const qc = useQueryClient();
  const sessions = useChatSessions();
  const agents = useAgents();
  const messages = useChatMessages(sessionId);
  const pending = usePendingTask(sessionId);
  const outbox = useChatOutbox(sessionId, messages.data);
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
  const messagesRef = useRef<HTMLDivElement>(null);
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
          to={path("/chat?history=1")}
          className="-ml-2 rounded-[var(--radius-md)] p-1.5 text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring md:hidden"
          aria-label="History"
        >
          <ChevronLeft size={18} />
        </Link>
        <AgentIconTile provider={agent?.provider} size={15} className="h-7 w-7" />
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
              {running ? (
                <span className="text-[var(--color-accent)]">{agent.name} is working</span>
              ) : agent.runtimeStatus === "online" ? (
                agent.name
              ) : (
                `${agent.name} · offline`
              )}
            </div>
          )}
        </div>
      </div>

      {/* Messages */}
      <div ref={messagesRef} className="min-h-0 flex-1 overflow-y-auto px-4 py-5">
        {messages.isLoading ? (
          <div className="flex h-full items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
            <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
            Loading messages…
          </div>
        ) : messageCount === 0 && !running && outbox.items.length === 0 ? (
          <div className="flex h-full flex-col items-center justify-center gap-2 text-center text-[var(--color-faint)]">
            <AgentMark role="agent" provider={agent?.provider} size={40} />
            <div className="text-[13px]">Send a message to get started.</div>
          </div>
        ) : (
          <div className="mx-auto max-w-3xl">
            <MessageList
              messages={messages.data ?? []}
              pending={pending.data}
              showTimeline={showTimeline}
              agent={{ name: agent?.name ?? "Agent", provider: agent?.provider }}
            />
            {outbox.items.length > 0 && (
              <ol aria-label="Unsent messages" className="mt-4 flex flex-col gap-4">
                {outbox.items.map((item) => (
                  <li key={item.id}>
                    <PendingMessage item={item} outbox={outbox.box} />
                  </li>
                ))}
              </ol>
            )}
          </div>
        )}
        <ScrollToEndButton scrollRef={messagesRef} />
      </div>

      {/* Composer */}
      <Composer
        sessionId={sessionId}
        busy={running || outbox.items.some((i) => i.status === "sending") || !outbox.box}
        onSend={(content) => void outbox.box?.send(content)}
        onCancel={
          pendingTaskId ? () => cancel.mutate(pendingTaskId) : undefined
        }
      />
    </div>
  );
}

/** A new chat: the agent to talk to and the first message. */
function NewChat() {
  const path = useTeamPath();
  const navigate = useNavigate();
  const agents = useAgents();
  const { user } = useAuth();
  const start = useStartChat();
  const setDraft = useChatStore((s) => s.setDraft);
  const settingsLink = useSettingsLink();
  const list = ownAgents(agents.data ?? [], user?.id);
  const [agentId, setAgentId] = useState("");
  const [error, setError] = useState<string | null>(null);

  // The agent to offer first: one whose machine is online.
  useEffect(() => {
    if (agentId && list.some((a) => a.id === agentId)) return;
    setAgentId((list.find((a) => a.runtimeStatus === "online") ?? list[0])?.id ?? "");
  }, [agents.data]);

  const agent = list.find((a) => a.id === agentId);

  async function send(content: string) {
    if (!agentId) return;
    setError(null);
    try {
      const session = await start.mutateAsync({ agentId, content });
      navigate(path(`/chat/${session.id}`));
    } catch (e) {
      setDraft(NEW_CHAT, content);
      setError(e instanceof Error ? e.message : "Could not start the chat");
    }
  }

  return (
    <div className="flex h-full min-w-0 flex-1 flex-col">
      <div className="flex items-center gap-2 border-b border-[var(--color-border)] px-4 py-3 md:hidden">
        <span className="flex-1 text-[14px] font-semibold text-[var(--color-fg-strong)]">
          New chat
        </span>
        <Link
          to={path("/chat?history=1")}
          className="rounded-[var(--radius-md)] p-1.5 text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
          aria-label="History"
          title="History"
        >
          <History size={17} />
        </Link>
      </div>

      <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-3 overflow-y-auto px-6 text-center">
        <AgentMark role="agent" provider={agent?.provider} size={48} />
        <div className="font-display text-[18px] font-semibold text-[var(--color-fg-strong)]">
          Chat with your agent
        </div>
        {list.length === 0 && !agents.isLoading ? (
          <>
            <p className="max-w-sm text-[13px] leading-relaxed text-[var(--color-faint)]">
              You have no agent. Connect a machine and create an agent first.
            </p>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => {
                const to = settingsLink("agents");
                navigate(to.to, { state: to.state });
              }}
            >
              View agents
            </Button>
          </>
        ) : (
          <>
            <p className="max-w-sm text-[13px] leading-relaxed text-[var(--color-faint)]">
              Ask anything. The agent works on the machine of its owner.
            </p>
            {list.length > 0 && (
              <Dropdown
                trigger={(open) => (
                  <button
                    type="button"
                    aria-expanded={open}
                    className="mt-1 flex items-center gap-2 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-panel)] py-1 pl-1.5 pr-2.5 text-[13px] text-[var(--color-fg)] transition-colors hover:bg-[var(--color-elevated)] focus-ring"
                  >
                    <AgentIconTile provider={agent?.provider} size={13} className="h-6 w-6" />
                    <span className="font-medium">{agent?.name ?? "Agent"}</span>
                    <span
                      className={cn(
                        "h-1.5 w-1.5 rounded-full",
                        agent?.runtimeStatus === "online"
                          ? "bg-[var(--color-status-done)]"
                          : "bg-[var(--color-faint)]",
                      )}
                    />
                    <ChevronDown size={14} className="text-[var(--color-faint)]" />
                  </button>
                )}
              >
                {(close) =>
                  list.map((a) => (
                    <DropdownItem
                      key={a.id}
                      selected={a.id === agentId}
                      onClick={() => {
                        setAgentId(a.id);
                        close();
                      }}
                    >
                      {a.name}
                      <span className="ml-1.5 text-[var(--color-faint)]">
                        {a.runtimeStatus === "online" ? a.provider : "offline"}
                      </span>
                    </DropdownItem>
                  ))
                }
              </Dropdown>
            )}
          </>
        )}
        {error && (
          <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
            {error}
          </div>
        )}
      </div>

      <Composer
        sessionId={NEW_CHAT}
        busy={start.isPending || !agentId}
        placeholder={agent ? `Message ${agent.name}…` : undefined}
        autoFocus
        onSend={(content) => void send(content)}
      />
    </div>
  );
}

/** The draft key of the new chat. */
const NEW_CHAT = "new";

export function ChatPage() {
  const { sessionId } = useParams<{ sessionId: string }>();
  const [params] = useSearchParams();
  const historyOpen = !sessionId && params.has("history");

  return (
    <div className="flex h-full">
      <SessionList activeId={sessionId} mobileOpen={historyOpen} />
      {sessionId ? (
        <Conversation key={sessionId} sessionId={sessionId} />
      ) : (
        <div className={cn("min-w-0 flex-1", historyOpen ? "hidden md:flex" : "flex")}>
          <NewChat />
        </div>
      )}
    </div>
  );
}
