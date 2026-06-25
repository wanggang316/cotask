import { useEffect, useRef } from "react";
import { AlertCircle, Sparkles } from "lucide-react";
import type { ChatMessage, PendingTask } from "@cotask/core";
import { Markdown } from "./Markdown";
import { TaskTimeline } from "./TaskTimeline";
import { formatElapsed, formatTime } from "@/lib/format";
import { cn } from "@/lib/cn";

function UserBubble({ message }: { message: ChatMessage }) {
  return (
    <div className="flex justify-end">
      <div className="max-w-[78%]">
        <div className="rounded-[var(--radius-lg)] rounded-tr-[4px] bg-[color-mix(in_srgb,var(--color-accent)_18%,var(--color-elevated))] px-3.5 py-2.5 text-[13px] leading-relaxed text-[var(--color-fg-strong)] [overflow-wrap:anywhere]">
          <span className="whitespace-pre-wrap">{message.content}</span>
        </div>
        <div className="mt-1 pr-1 text-right text-[10.5px] text-[var(--color-faint)]">
          {formatTime(message.createdAt)}
        </div>
      </div>
    </div>
  );
}

function AssistantBubble({ message }: { message: ChatMessage }) {
  const failed = !!message.failureReason;
  return (
    <div className="flex justify-start gap-2.5">
      <div className="mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-[var(--color-border)] bg-[var(--color-elevated)] text-[var(--color-accent)]">
        <Sparkles size={13} />
      </div>
      <div className="min-w-0 max-w-[82%]">
        <div
          className={cn(
            "rounded-[var(--radius-lg)] rounded-tl-[4px] border px-3.5 py-2.5",
            failed
              ? "border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_10%,transparent)]"
              : "border-[var(--color-border)] bg-[var(--color-panel)]",
          )}
        >
          {failed ? (
            <div className="flex items-start gap-1.5 text-[13px] text-[var(--color-danger-fg)]">
              <AlertCircle size={14} className="mt-0.5 shrink-0" />
              <span className="whitespace-pre-wrap [overflow-wrap:anywhere]">
                {message.failureReason}
              </span>
            </div>
          ) : (
            <Markdown content={message.content} />
          )}
        </div>
        <div className="mt-1 flex items-center gap-2 pl-1 text-[10.5px] text-[var(--color-faint)]">
          <span>{formatTime(message.createdAt)}</span>
          {message.elapsedMs != null && message.elapsedMs > 0 && (
            <span>· {formatElapsed(message.elapsedMs)}</span>
          )}
        </div>
      </div>
    </div>
  );
}

function FailureBubble({ reason }: { reason?: string | null }) {
  return (
    <div className="flex justify-start gap-2.5">
      <div className="mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_10%,transparent)] text-[var(--color-danger)]">
        <AlertCircle size={13} />
      </div>
      <div className="max-w-[82%] rounded-[var(--radius-lg)] rounded-tl-[4px] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_10%,transparent)] px-3.5 py-2.5 text-[13px] text-[var(--color-danger-fg)]">
        {reason || "The task failed. Please try again."}
      </div>
    </div>
  );
}

export function MessageList({
  messages,
  pending,
  showTimeline,
}: {
  messages: ChatMessage[];
  pending: PendingTask | undefined;
  showTimeline: boolean;
}) {
  const bottomRef = useRef<HTMLDivElement>(null);

  const pendingTaskId = pending?.taskId ?? null;
  const pendingStatus = pending?.status ?? null;
  const running =
    !!pendingTaskId && pendingStatus !== "failed" && pendingStatus !== "done";
  const failed = pendingStatus === "failed";

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ block: "end" });
  }, [messages.length, pendingTaskId, pendingStatus]);

  return (
    <div className="flex flex-col gap-4">
      {messages.map((m) =>
        m.role === "user" ? (
          <UserBubble key={m.id} message={m} />
        ) : (
          <AssistantBubble key={m.id} message={m} />
        ),
      )}

      {running && showTimeline && pendingTaskId && (
        <div className="flex justify-start gap-2.5">
          <div className="mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-[var(--color-border)] bg-[var(--color-elevated)] text-[var(--color-accent)]">
            <Sparkles size={13} />
          </div>
          <div className="min-w-0 max-w-[82%] flex-1">
            <TaskTimeline taskId={pendingTaskId} />
          </div>
        </div>
      )}

      {running && !showTimeline && (
        <div className="flex items-center gap-2 pl-9 text-[12.5px] text-[var(--color-faint)]">
          <span className="h-3 w-3 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
          The agent is working…
        </div>
      )}

      {failed && <FailureBubble />}

      <div ref={bottomRef} />
    </div>
  );
}
