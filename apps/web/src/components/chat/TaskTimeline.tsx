import { useState } from "react";
import {
  AlertCircle,
  Brain,
  ChevronRight,
  Terminal,
  Wrench,
} from "lucide-react";
import type { TaskMessage } from "@cotask/core";
import { useTaskMessages } from "@/hooks/chatQueries";
import { Markdown } from "./Markdown";
import { cn } from "@/lib/cn";

function stringifyInput(input: unknown): string {
  if (input == null) return "";
  if (typeof input === "string") return input;
  try {
    return JSON.stringify(input, null, 2);
  } catch {
    return String(input);
  }
}

function Collapsible({
  icon,
  label,
  body,
  tone = "default",
}: {
  icon: React.ReactNode;
  label: React.ReactNode;
  body: string;
  tone?: "default" | "danger";
}) {
  const [open, setOpen] = useState(false);
  if (!body.trim()) {
    return (
      <div className="flex items-center gap-1.5 text-[12px] text-[var(--color-muted)]">
        <span className="text-[var(--color-faint)]">{icon}</span>
        {label}
      </div>
    );
  }
  return (
    <div>
      <button
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-1.5 text-left text-[12px] text-[var(--color-muted)] transition-colors hover:text-[var(--color-fg)] focus-ring"
      >
        <ChevronRight
          size={12}
          className={cn("shrink-0 transition-transform", open && "rotate-90")}
        />
        <span className="text-[var(--color-faint)]">{icon}</span>
        {label}
      </button>
      {open && (
        <pre
          className={cn(
            "mt-1.5 ml-[18px] overflow-x-auto rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/60 p-2.5 font-mono text-[11.5px] leading-relaxed",
            tone === "danger" ? "text-[var(--color-danger-fg)]" : "text-[var(--color-muted)]",
          )}
        >
          {body}
        </pre>
      )}
    </div>
  );
}

export function TimelineItem({ msg }: { msg: TaskMessage }) {
  switch (msg.type) {
    case "thinking":
      return (
        <div className="flex items-start gap-1.5 text-[12.5px] italic text-[var(--color-faint)]">
          <Brain size={13} className="mt-0.5 shrink-0" />
          <span className="whitespace-pre-wrap [overflow-wrap:anywhere]">
            {msg.content}
          </span>
        </div>
      );
    case "tool_use":
      return (
        <Collapsible
          icon={<Wrench size={12} />}
          label={
            <span>
              Using tool{" "}
              <span className="font-mono text-[11.5px] text-[var(--color-fg)]">
                {msg.tool || "tool"}
              </span>
            </span>
          }
          body={stringifyInput(msg.input)}
        />
      );
    case "tool_result":
      return (
        <Collapsible
          icon={<Terminal size={12} />}
          label={<span>Result</span>}
          body={msg.output || msg.content}
        />
      );
    case "error":
      return (
        <div className="flex items-start gap-1.5 text-[12.5px] text-[var(--color-danger-fg)]">
          <AlertCircle size={13} className="mt-0.5 shrink-0" />
          <span className="whitespace-pre-wrap [overflow-wrap:anywhere]">
            {msg.content || msg.output}
          </span>
        </div>
      );
    case "text":
    default:
      return <Markdown content={msg.content} />;
  }
}

/**
 * Live, in-flight view of a running task: thinking, tool calls and partial
 * output streamed in via SSE into the ['task-messages', taskId] cache.
 */
export function TaskTimeline({ taskId, bare = false }: { taskId: string; bare?: boolean }) {
  const messages = useTaskMessages(taskId);
  const list = messages.data ?? [];

  // Bare: the steps alone, in the flow of a conversation.
  if (bare) {
    return (
      <div className="space-y-2.5">
        {list.map((m) => (
          <TimelineItem key={`${m.taskId}-${m.seq}`} msg={m} />
        ))}
      </div>
    );
  }

  return (
    <div className="space-y-2.5 rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-surface)]/40 p-3.5">
      <div className="flex items-center gap-2 text-[11px] font-medium uppercase tracking-[0.06em] text-[var(--color-faint)]">
        <span className="h-2 w-2 animate-pulse rounded-full bg-[var(--color-accent)]" />
        Working
      </div>
      {list.length === 0 ? (
        <div className="text-[12.5px] text-[var(--color-faint)]">
          Waiting for the agent…
        </div>
      ) : (
        <div className="space-y-2.5">
          {list.map((m) => (
            <TimelineItem key={`${m.taskId}-${m.seq}`} msg={m} />
          ))}
        </div>
      )}
    </div>
  );
}
