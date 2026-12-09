import { useEffect, useRef, useState } from "react";
import { AlertCircle, ChevronRight, Clock } from "lucide-react";
import type { ChatMessage, PendingTask } from "@cotask/core";
import { Markdown } from "./Markdown";
import { TaskTimeline } from "./TaskTimeline";
import { UserAvatar } from "@/components/Avatar";
import { ActivityCard, AgentMark } from "@/components/room/RoomTimeline";
import { useAuth } from "@/auth/AuthContext";
import { formatElapsed } from "@/lib/format";
import { cn } from "@/lib/cn";

/** The agent of a chat, as its messages show it. */
export type ChatAgent = { name: string; provider: string | undefined };

/**
 * The messages of a chat use the cards of the activity of an issue: the
 * avatar or the mark of the agent, the name and the time since in the head,
 * then the text. A reply of the agent ends with how long it took; a click
 * shows the work behind it.
 */
function UserMessage({ message }: { message: ChatMessage }) {
  const { user } = useAuth();
  return (
    <ActivityCard
      time={message.createdAt}
      head={
        <>
          <UserAvatar name={user?.name || user?.email || "You"} id={user?.id ?? ""} size={20} />
          <span className="font-semibold text-[var(--color-fg-strong)]">You</span>
        </>
      }
    >
      <p className="whitespace-pre-wrap leading-relaxed text-[var(--color-fg-strong)]">{message.content}</p>
    </ActivityCard>
  );
}

function AgentMessage({ message, agent }: { message: ChatMessage; agent: ChatAgent }) {
  const [open, setOpen] = useState(false);
  const failed = !!message.failureReason && !message.content;
  const elapsed = message.elapsedMs != null && message.elapsedMs > 0 ? formatElapsed(message.elapsedMs) : "";
  return (
    <ActivityCard
      time={message.createdAt}
      head={
        <>
          <AgentMark role="agent" provider={agent.provider} />
          <span className="font-semibold text-[var(--color-fg-strong)]">{agent.name}</span>
        </>
      }
    >
      {failed ? (
        <div className="flex items-start gap-1.5 text-[var(--color-danger-fg)]">
          <AlertCircle size={14} className="mt-0.5 shrink-0" />
          <span className="whitespace-pre-wrap">{message.failureReason}</span>
        </div>
      ) : (
        <Markdown content={message.content} />
      )}
      {(elapsed || message.taskId) && (
        <button
          type="button"
          onClick={() => setOpen((o) => !o)}
          disabled={!message.taskId}
          aria-expanded={open}
          className="mt-2 flex items-center gap-1 rounded-[var(--radius-sm)] text-[12px] text-[var(--color-faint)] transition-colors hover:text-[var(--color-fg)] focus-ring disabled:pointer-events-none"
        >
          <Clock size={12} />
          {elapsed ? `Worked ${elapsed}` : "Show work"}
          {message.taskId && <ChevronRight size={12} className={cn("transition-transform", open && "rotate-90")} />}
        </button>
      )}
      {open && message.taskId && (
        <div className="mt-2 border-l-2 border-[var(--color-hairline)] pl-3">
          <TaskTimeline taskId={message.taskId} />
        </div>
      )}
    </ActivityCard>
  );
}

/** The reply to come while the agent works: its mark and name, then its steps when the timeline is on. */
function WorkingCard({
  agent,
  taskId,
  queued,
  showTimeline,
}: {
  agent: ChatAgent;
  taskId: string;
  queued: boolean;
  showTimeline: boolean;
}) {
  return (
    <article
      role="status"
      aria-label={`${agent.name} is working`}
      className="rounded-[var(--radius-lg)] bg-[var(--color-elevated)]/60 px-3.5 py-3 [overflow-wrap:anywhere]"
    >
      <div className="flex min-w-0 items-center gap-2 text-[12.5px]">
        <AgentMark role="agent" provider={agent.provider} />
        <span className="font-semibold text-[var(--color-fg-strong)]">{agent.name}</span>
        <span className="text-[var(--color-accent)]">{queued ? "is waiting for its machine" : "is working"}</span>
        <span aria-hidden className="ml-auto flex h-4 items-center gap-1">
          {[0, 150, 300].map((d) => (
            <span
              key={d}
              className="h-1.5 w-1.5 animate-bounce rounded-full bg-[var(--color-faint)]"
              style={{ animationDelay: `${d}ms` }}
            />
          ))}
        </span>
      </div>
      {showTimeline && (
        <div className="mt-2 text-[13px]">
          <TaskTimeline taskId={taskId} />
        </div>
      )}
    </article>
  );
}

export function MessageList({
  messages,
  pending,
  showTimeline,
  agent,
}: {
  messages: ChatMessage[];
  pending: PendingTask | undefined;
  showTimeline: boolean;
  agent: ChatAgent;
}) {
  const bottomRef = useRef<HTMLDivElement>(null);

  const pendingTaskId = pending?.taskId ?? null;
  const pendingStatus = pending?.status ?? null;
  const running = !!pendingTaskId && pendingStatus !== "failed" && pendingStatus !== "done";
  const failed = pendingStatus === "failed";

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ block: "end" });
  }, [messages.length, pendingTaskId, pendingStatus]);

  return (
    <div role="log" aria-label="Messages" className="flex flex-col gap-3">
      {messages.map((m) =>
        m.role === "user" ? <UserMessage key={m.id} message={m} /> : <AgentMessage key={m.id} message={m} agent={agent} />,
      )}

      {running && pendingTaskId && (
        <WorkingCard agent={agent} taskId={pendingTaskId} queued={pendingStatus === "queued"} showTimeline={showTimeline} />
      )}

      {failed && (
        <div className="flex items-center gap-2 text-[12.5px] text-[var(--color-danger-fg)]">
          <span className="flex w-[18px] shrink-0 justify-center">
            <AlertCircle size={13} />
          </span>
          The agent could not answer. Try again.
        </div>
      )}

      <div ref={bottomRef} />
    </div>
  );
}
