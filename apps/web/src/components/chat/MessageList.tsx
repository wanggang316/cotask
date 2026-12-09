import { Fragment, useEffect, useRef, useState } from "react";
import { AlertCircle } from "lucide-react";
import type { ChatMessage, PendingTask } from "@cotask/core";
import { Markdown } from "./Markdown";
import { TaskTimeline } from "./TaskTimeline";
import { ConversationTime, MyBubble, WorkedFooter, WorkingLine, showsTime } from "./Conversation";
import { formatElapsed } from "@/lib/format";

/** The agent of a chat, as its messages show it. */
export type ChatAgent = { name: string; provider: string | undefined };

/** A reply of the agent: its text on the page, then how long it worked; a click shows the work. */
function AgentMessage({ message }: { message: ChatMessage }) {
  const [open, setOpen] = useState(false);
  const failed = !!message.failureReason && !message.content;
  const elapsed = message.elapsedMs != null && message.elapsedMs > 0 ? formatElapsed(message.elapsedMs) : "";
  return (
    <div className="text-[13px]">
      {failed ? (
        <div className="flex items-start gap-1.5 text-[var(--color-danger-fg)]">
          <AlertCircle size={14} className="mt-0.5 shrink-0" />
          <span className="whitespace-pre-wrap">{message.failureReason}</span>
        </div>
      ) : (
        <Markdown content={message.content} />
      )}
      {(elapsed || message.taskId) && (
        <WorkedFooter
          label={elapsed ? `Worked ${elapsed}` : "Show work"}
          open={open}
          onToggle={message.taskId ? () => setOpen((o) => !o) : undefined}
        />
      )}
      {open && message.taskId && (
        <div className="mt-2 border-l-2 border-[var(--color-hairline)] pl-3">
          <TaskTimeline taskId={message.taskId} bare />
        </div>
      )}
    </div>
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
    <div role="log" aria-label="Messages" className="flex flex-col gap-5">
      {messages.map((m, i) => (
        <Fragment key={m.id}>
          {showsTime(m.createdAt, messages[i - 1]?.createdAt) && <ConversationTime time={m.createdAt} />}
          {m.role === "user" ? <MyBubble text={m.content} /> : <AgentMessage message={m} />}
        </Fragment>
      ))}

      {running && pendingTaskId && (
        <div role="status" aria-label={`${agent.name} is working`} className="flex flex-col gap-2.5 text-[13px]">
          {showTimeline && <TaskTimeline taskId={pendingTaskId} bare />}
          <WorkingLine
            text={pendingStatus === "queued" ? `Waiting for the machine of ${agent.name}…` : `${agent.name} is working…`}
          />
        </div>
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
