import { useEffect, useRef } from "react";
import { AlertTriangle, ArrowRight, ChevronRight, FolderGit2, Terminal } from "lucide-react";
import type { Room, RoomEvent, Task } from "@cotask/core";
import { Markdown } from "@/components/chat/Markdown";
import { formatTime } from "@/lib/format";
import { cn } from "@/lib/cn";
import { roleColor } from "./roles";

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function num(v: unknown): number {
  return typeof v === "number" ? v : 0;
}

/**
 * The timeline of a room. It shows what a person must know: messages,
 * deliveries, state changes and attention. A turn is one row; its tool calls
 * are in the detail of the turn.
 */
export function RoomTimeline({
  events,
  loading,
  room,
  task,
  onOpenTurn,
}: {
  events: RoomEvent[];
  loading: boolean;
  room: Room | undefined;
  task: Task | undefined;
  onOpenTurn: (jobId: string) => void;
}) {
  const endRef = useRef<HTMLDivElement>(null);
  const count = events.length;
  useEffect(() => {
    endRef.current?.scrollIntoView({ block: "end" });
  }, [count]);

  const agentOf = new Map((room?.roles ?? []).map((r) => [r.role, r.agentName]));
  const liveJobId = room?.run?.waitKind === "turn" ? room.run.jobId : "";

  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-4 py-4">
      {loading ? (
        <div className="text-[12.5px] text-[var(--color-faint)]">Loading the room…</div>
      ) : count === 0 ? (
        <div className="text-[12.5px] leading-relaxed text-[var(--color-faint)]">
          Nothing happened in this room yet.
          {task?.description ? "" : " Write what you need to start."}
        </div>
      ) : (
        <ol className="flex flex-col gap-3">
          {events.map((ev) => (
            <li key={ev.seq}>
              <TimelineEvent
                ev={ev}
                agentOf={agentOf}
                live={str(ev.payload.jobId) === liveJobId && liveJobId !== ""}
                onOpenTurn={onOpenTurn}
              />
            </li>
          ))}
        </ol>
      )}
      <div ref={endRef} />
    </div>
  );
}

function TimelineEvent({
  ev,
  agentOf,
  live,
  onOpenTurn,
}: {
  ev: RoomEvent;
  agentOf: Map<string, string>;
  live: boolean;
  onOpenTurn: (jobId: string) => void;
}) {
  const p = ev.payload;
  switch (ev.type) {
    case "message":
      return (
        <div className="flex justify-end">
          <div className="max-w-[82%]">
            <div className="rounded-[var(--radius-lg)] rounded-tr-[4px] bg-[color-mix(in_srgb,var(--color-accent)_18%,var(--color-elevated))] px-3.5 py-2.5 text-[13px] leading-relaxed text-[var(--color-fg-strong)] [overflow-wrap:anywhere]">
              <span className="whitespace-pre-wrap">{str(p.text)}</span>
            </div>
            <div className="mt-1 pr-1 text-right text-[10.5px] text-[var(--color-faint)]">
              {formatTime(ev.createdAt)}
            </div>
          </div>
        </div>
      );

    case "run_started":
      return <Divider>{str(p.name) || str(p.workflow)} started</Divider>;

    case "run_finished": {
      const status = str(p.status);
      if (status === "completed") return null;
      return (
        <Line tone={status === "failed" ? "danger" : "muted"} time={ev.createdAt}>
          {str(p.workflow)} {status}
          {str(p.detail) ? `: ${str(p.detail)}` : ""}
        </Line>
      );
    }

    case "state_changed": {
      const from = str(p.from);
      const to = str(p.to);
      return (
        <div className="flex flex-col gap-1">
          {to && (
            <Line time={ev.createdAt}>
              {str(p.by) === "user" ? "You moved the issue" : "Moved"}
              {from ? ` from ${from}` : ""}
              <ArrowRight size={11} className="mx-1 inline text-[var(--color-faint)]" />
              <span className="font-medium text-[var(--color-fg)]">{to}</span>
            </Line>
          )}
          {str(p.comment) && (
            <div className="rounded-[var(--radius-md)] border border-[var(--color-hairline)] bg-[var(--color-bg)]/40 px-3 py-2 text-[12.5px] text-[var(--color-muted)]">
              {str(p.comment)}
            </div>
          )}
        </div>
      );
    }

    case "workspace":
      return (
        <Line time={ev.createdAt} icon={<FolderGit2 size={12} />}>
          Workspace ready
          {str(p.branch) && (
            <span className="ml-1.5 font-mono text-[11px] text-[var(--color-fg)]">{str(p.branch)}</span>
          )}
        </Line>
      );

    case "turn_started": {
      const role = str(p.role);
      const attempt = num(p.attempt);
      return (
        <button
          onClick={() => onOpenTurn(str(p.jobId))}
          className="group flex w-full items-center gap-2 rounded-[var(--radius-md)] border border-dashed border-[var(--color-border)] px-3 py-2 text-left text-[12.5px] transition-colors hover:border-[var(--color-line-strong)] hover:bg-[var(--color-elevated)]/50 focus-ring"
        >
          <span className="h-1.5 w-1.5 shrink-0 rounded-full" style={{ backgroundColor: roleColor(role) }} />
          <span className="font-medium text-[var(--color-fg)]">{role}</span>
          <span className="truncate text-[var(--color-faint)]">
            {agentOf.get(role) || "agent"}
            {attempt > 1 ? `, turn ${attempt}` : ""}
          </span>
          {live && (
            <span className="inline-flex items-center gap-1 text-[11px] text-[var(--color-accent)]">
              <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-current" />
              Working
            </span>
          )}
          <span className="ml-auto text-[10.5px] text-[var(--color-faint)]">{formatTime(ev.createdAt)}</span>
          <ChevronRight
            size={13}
            className="text-[var(--color-faint)] transition-transform group-hover:translate-x-0.5"
          />
        </button>
      );
    }

    case "turn_finished": {
      const status = str(p.status);
      if (status === "completed") return null;
      return (
        <Line tone="danger" time={ev.createdAt}>
          The turn of {str(p.role)} ended: {status}
          {str(p.reason) && ` — ${str(p.reason)}`}
        </Line>
      );
    }

    case "delivery":
      return <Delivery ev={ev} agentName={agentOf.get(str(p.role)) ?? ""} />;

    case "attention":
      return (
        <div className="flex items-start gap-2 rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-warm)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-warm)_8%,transparent)] px-3 py-2 text-[12.5px] text-[var(--color-fg)]">
          <AlertTriangle size={13} className="mt-0.5 shrink-0 text-[var(--color-warm)]" />
          <span className="[overflow-wrap:anywhere]">{str(p.reason)}</span>
        </div>
      );

    case "resolved":
      return <Line time={ev.createdAt}>You chose: {str(p.action)}</Line>;

    case "input_requested":
      if (!str(p.text)) return null;
      return (
        <div className="rounded-[var(--radius-md)] border border-[var(--color-hairline)] bg-[var(--color-bg)]/40 px-3 py-2 text-[12.5px] text-[var(--color-muted)]">
          {str(p.text)}
        </div>
      );

    case "exec":
      return (
        <Line
          time={ev.createdAt}
          icon={<Terminal size={12} />}
          tone={str(p.outcome) === "failure" ? "danger" : "muted"}
        >
          Step <span className="font-mono text-[11px] text-[var(--color-fg)]">{str(p.stepId)}</span>:{" "}
          {str(p.outcome)}
          {str(p.detail) ? `, ${str(p.detail)}` : ""}
        </Line>
      );

    default:
      return null;
  }
}

function Divider({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex items-center gap-3 pt-1 text-[10.5px] font-semibold uppercase tracking-[0.07em] text-[var(--color-faint)]">
      <span className="h-px flex-1 bg-[var(--color-hairline)]" />
      {children}
      <span className="h-px flex-1 bg-[var(--color-hairline)]" />
    </div>
  );
}

function Line({
  children,
  time,
  icon,
  tone = "muted",
}: {
  children: React.ReactNode;
  time?: string;
  icon?: React.ReactNode;
  tone?: "muted" | "danger";
}) {
  return (
    <div
      className={cn(
        "flex items-center gap-1.5 text-[12px]",
        tone === "danger" ? "text-[var(--color-danger-fg)]" : "text-[var(--color-muted)]",
      )}
    >
      {icon && <span className="shrink-0 text-[var(--color-faint)]">{icon}</span>}
      <span className="min-w-0 [overflow-wrap:anywhere]">{children}</span>
      {time && (
        <span className="ml-auto shrink-0 pl-2 text-[10.5px] text-[var(--color-faint)]">{formatTime(time)}</span>
      )}
    </div>
  );
}

const VERDICT_GOOD = new Set(["done", "clean", "merged", "spec", "success"]);
const VERDICT_BAD = new Set(["blocked", "incomplete"]);

function verdictColor(verdict: string): string {
  if (VERDICT_GOOD.has(verdict)) return "var(--color-status-done)";
  if (VERDICT_BAD.has(verdict)) return "var(--color-danger-fg)";
  return "var(--color-status-in_progress)";
}

/** What a role handed over: the body of its delivery, with its verdict. */
function Delivery({ ev, agentName }: { ev: RoomEvent; agentName: string }) {
  const p = ev.payload;
  const role = str(p.role);
  const verdict = str(p.verdict);
  const problems = Array.isArray(p.problems) ? p.problems.filter((x): x is string => typeof x === "string") : [];
  return (
    <article className="rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-panel)] shadow-[inset_0_1px_0_0_#ffffff0a,var(--shadow-sm)]">
      <div className="flex flex-wrap items-center gap-2 border-b border-[var(--color-hairline)] px-3 py-2 text-[12px]">
        <span className="h-1.5 w-1.5 rounded-full" style={{ backgroundColor: roleColor(role) }} />
        <span className="font-medium text-[var(--color-fg)]">{role}</span>
        {agentName && <span className="text-[var(--color-faint)]">{agentName}</span>}
        <span className="font-mono text-[11px] text-[var(--color-faint)]">{str(p.name)}</span>
        {verdict && (
          <span className="font-medium" style={{ color: verdictColor(verdict) }}>
            {verdict}
          </span>
        )}
        <span className="ml-auto text-[10.5px] text-[var(--color-faint)]">{formatTime(ev.createdAt)}</span>
      </div>
      <div className="px-3 py-2.5">
        <Markdown content={str(p.body)} />
      </div>
      {problems.length > 0 && (
        <div className="border-t border-[var(--color-hairline)] px-3 py-2 text-[12px] text-[var(--color-warm)]">
          Incomplete: {problems.join("; ")}
        </div>
      )}
    </article>
  );
}
