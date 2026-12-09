import { useCallback, useEffect, useRef, useState } from "react";
import { AlarmClock, AlertTriangle, ArrowRight, ChevronRight, Download, FolderGit2, GitPullRequest, Terminal } from "lucide-react";
import type { Attachment, Room, RoomAuthor, RoomEvent, Task } from "@cotask/core";
import { useAuth } from "@/auth/AuthContext";
import { UserAvatar } from "@/components/Avatar";
import { Markdown } from "@/components/chat/Markdown";
import { formatRelative, formatTime } from "@/lib/format";
import { useUsers } from "@/hooks/queries";
import { cn } from "@/lib/cn";
import { ImageViewer } from "@/components/ui/ImageViewer";
import { ScrollToEndButton } from "@/components/ui/ScrollToEndButton";
import { FileKindIcon, fileKind, fileUrl, formatSize } from "./RoomFiles";
import { OWNER_ROLE, roleColor, roleInfo, type RoleInfo } from "./roles";

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function num(v: unknown): number {
  return typeof v === "number" ? v : 0;
}

/**
 * The scroll area of an issue: its fields (the header), then its activity.
 * The activity lists what a person must know: comments of people and agents,
 * deliveries, state changes and attention. A turn is one row; its tool calls
 * are in the detail of the turn.
 *
 * The issue opens at its top. When the person reads the end of the activity,
 * a new entry keeps it in view; a comment of the person scrolls to it.
 */
export function RoomTimeline({
  header,
  events,
  loading,
  room,
  task,
  files,
  onOpenTurn,
}: {
  /** The fields of the issue, above the activity. */
  header?: React.ReactNode;
  events: RoomEvent[];
  loading: boolean;
  room: Room | undefined;
  task: Task | undefined;
  /** The files of the task; undefined while they load. */
  files: Attachment[] | undefined;
  onOpenTurn: (jobId: string) => void;
}) {
  const endRef = useRef<HTMLDivElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const me = useAuth().user?.id;
  const count = events.length;
  const lastEvent = events[count - 1];
  // The person reads the end of the activity.
  const atEnd = useRef(false);
  // The number of entries at the last render; null before the first load.
  const seen = useRef<number | null>(null);
  useEffect(() => {
    if (loading) return;
    const before = seen.current;
    seen.current = count;
    if (before === null || count <= before) return;
    const mine = lastEvent?.author?.id === me && lastEvent?.type === "message";
    if (atEnd.current || mine) endRef.current?.scrollIntoView({ block: "end" });
  }, [count, loading, lastEvent, me]);

  // When the area gets smaller, for example when the on-screen keyboard
  // opens, an area that showed the end still shows the end.
  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const observer = new ResizeObserver(() => {
      if (atEnd.current) el.scrollTop = el.scrollHeight;
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const roles = roleInfo(room?.roles ?? []);
  const liveJobId = room?.run?.waitKind === "turn" ? room.run.jobId : "";
  const ownerJobId = room?.owner?.working ? room.owner.jobId : "";

  return (
    <div
      ref={scrollRef}
      onScroll={(e) => {
        const el = e.currentTarget;
        atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
      }}
      className="min-h-0 flex-1 overflow-y-auto px-4 py-4"
    >
      {header}
      <section role="log" aria-label="Activity" className={cn(header ? "mt-5" : undefined)}>
        <h3 className="mb-3 flex items-center gap-3 text-[11px] font-semibold uppercase tracking-[0.07em] text-[var(--color-faint)]">
          Activity
          <span className="h-px flex-1 bg-[var(--color-hairline)]" />
        </h3>
        {task && <CreatedLine task={task} me={me} />}
        {loading ? (
          <div className="mt-3 text-[12.5px] text-[var(--color-faint)]">Loading the activity…</div>
        ) : count === 0 ? null : (
          <ol className="mt-3 flex flex-col gap-3">
            {events.map((ev) => (
              <li key={ev.seq}>
                <TimelineEvent
                  ev={ev}
                  me={me}
                  roles={roles}
                  fileGone={
                    ev.type === "attachment" && !!files && !files.some((f) => f.id === str(ev.payload.id))
                  }
                  live={
                    str(ev.payload.jobId) !== "" &&
                    (str(ev.payload.jobId) === liveJobId || str(ev.payload.jobId) === ownerJobId)
                  }
                  onOpenTurn={onOpenTurn}
                />
              </li>
            ))}
          </ol>
        )}
      </section>
      <div ref={endRef} />
      <ScrollToEndButton scrollRef={scrollRef} />
    </div>
  );
}

function TimelineEvent({
  ev,
  me,
  roles,
  fileGone,
  live,
  onOpenTurn,
}: {
  ev: RoomEvent;
  /** The id of the current user. */
  me: string | undefined;
  roles: Map<string, RoleInfo>;
  /** The file of an attachment event was deleted. */
  fileGone: boolean;
  live: boolean;
  onOpenTurn: (jobId: string) => void;
}) {
  const p = ev.payload;
  switch (ev.type) {
    case "message":
      if (str(p.by) === OWNER_ROLE || str(p.by) === "agent") {
        return <AgentComment ev={ev} owner={str(p.by) === OWNER_ROLE ? roles.get(OWNER_ROLE) : undefined} />;
      }
      return <PersonComment ev={ev} author={ev.author} me={me} />;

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
              {str(p.by) === "user" ? (
                <>
                  <Who author={ev.author} me={me} /> moved the issue
                </>
              ) : (
                (MOVED_BY[str(p.by)] ?? "Moved")
              )}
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
          <span className="font-medium text-[var(--color-fg)]">{roles.get(role)?.name ?? role}</span>
          <span className="truncate text-[var(--color-faint)]">
            {roles.get(role)?.agentName || "agent"}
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
          The turn of {roles.get(str(p.role))?.name ?? str(p.role)} ended: {status}
          {str(p.reason) && ` — ${str(p.reason)}`}
        </Line>
      );
    }

    case "delivery":
      return <Delivery ev={ev} role={roles.get(str(p.role))} />;

    case "attachment":
      return <AttachmentEvent ev={ev} me={me} gone={fileGone} />;

    case "pull_request": {
      const number = (
        <a
          href={str(p.url)}
          target="_blank"
          rel="noreferrer"
          title={str(p.title) || str(p.repo)}
          className="font-mono text-[11px] text-[var(--color-fg)] underline-offset-2 hover:underline focus-ring"
        >
          #{num(p.number)}
        </a>
      );
      const action = str(p.action);
      const failed = Array.isArray(p.failedChecks)
        ? p.failedChecks.filter((x): x is string => typeof x === "string")
        : [];
      return (
        <Line
          time={ev.createdAt}
          icon={<GitPullRequest size={12} />}
          tone={action === "checks_failed" ? "danger" : "muted"}
        >
          {action === "checks_failed" ? (
            <>
              Checks failed on {number}
              {failed.length > 0 ? `: ${failed.join(", ")}` : ""}
            </>
          ) : action === "checks_passed" ? (
            <>Checks passed on {number}</>
          ) : (
            <>
              Pull request {number} {action}
            </>
          )}
        </Line>
      );
    }

    case "wakeup": {
      const by = str(p.by);
      return (
        <Line time={ev.createdAt} icon={<AlarmClock size={12} />}>
          Wakeup
          {by === "user" ? (
            <>
              {" "}
              set by <Who author={ev.author} me={me} />
            </>
          ) : by ? (
            ` set by ${(ADDED_BY[by] ?? by).toLowerCase()}`
          ) : (
            ""
          )}
          {str(p.instruction) ? `: ${str(p.instruction)}` : ""}
        </Line>
      );
    }

    case "subtask":
      return (
        <Line time={ev.createdAt}>
          Sub-task{" "}
          <span className="font-mono text-[11px] text-[var(--color-fg)]">{str(p.identifier)}</span>{" "}
          {p.created === true ? "created" : `is ${str(p.state)}`}
        </Line>
      );

    case "attention":
      return (
        <div className="flex items-start gap-2 rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-warm)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-warm)_8%,transparent)] px-3 py-2 text-[12.5px] text-[var(--color-fg)]">
          <AlertTriangle size={13} className="mt-0.5 shrink-0 text-[var(--color-warm)]" />
          <span className="[overflow-wrap:anywhere]">{str(p.reason)}</span>
        </div>
      );

    case "resolved":
      return (
        <Line time={ev.createdAt}>
          {str(p.by) === "user" ? <Who author={ev.author} me={me} /> : (ADDED_BY[str(p.by)] ?? "A person")} chose:{" "}
          {str(p.action)}
        </Line>
      );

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

/** Who moved the issue, for an actor that is not a person. */
const MOVED_BY: Record<string, string> = {
  owner: "The owner moved the issue",
  agent: "An agent moved the issue",
  workflow: "The workflow moved the issue",
  github: "A merged pull request moved the issue",
};

/** An actor that is not a person, at the start of a line. */
const ADDED_BY: Record<string, string> = {
  owner: "The owner",
  agent: "An agent",
  bot: "The bot",
};

/**
 * The person of an event, with the avatar: "You" for the current user, the
 * name for another member.
 */
function Who({ author, me }: { author: RoomAuthor | null; me: string | undefined }) {
  if (!author) return <>A person</>;
  const self = author.id === me;
  return (
    <span className="inline-flex items-center gap-1 align-middle">
      <UserAvatar name={author.name} id={author.id} size={14} />
      <span className={self ? undefined : "font-medium text-[var(--color-fg)]"}>{self ? "You" : author.name}</span>
    </span>
  );
}

/** A file that was added to the task: the image, the video, or a file row. */
function AttachmentEvent({ ev, me, gone }: { ev: RoomEvent; me: string | undefined; gone: boolean }) {
  const p = ev.payload;
  const name = str(p.name);
  const kind = fileKind(str(p.contentType));
  const url = fileUrl(str(p.id));
  const [enlarged, setEnlarged] = useState(false);
  const close = useCallback(() => setEnlarged(false), []);
  return (
    <div className="flex flex-col gap-1.5">
      <Line time={ev.createdAt}>
        {str(p.by) === "user" ? <Who author={ev.author} me={me} /> : (ADDED_BY[str(p.by)] ?? "An agent")} added a
        file
        {gone && <span className="text-[var(--color-faint)]">: {name} (deleted)</span>}
      </Line>
      {gone ? null : kind === "image" ? (
        <>
          <button
            type="button"
            onClick={() => setEnlarged(true)}
            aria-label={`Enlarge ${name}`}
            title={`Enlarge ${name}`}
            className="self-start cursor-zoom-in overflow-hidden rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-panel)] focus-ring"
          >
            <img src={url} alt={name} loading="lazy" className="block max-h-[220px] max-w-full object-contain" />
          </button>
          {enlarged && <ImageViewer src={url} alt={name} onClose={close} />}
        </>
      ) : kind === "video" ? (
        <video
          src={url}
          controls
          preload="metadata"
          aria-label={name}
          className="max-h-[260px] max-w-full self-start rounded-[var(--radius-md)] border border-[var(--color-border)] bg-black"
        />
      ) : (
        <a
          href={url}
          target="_blank"
          rel="noreferrer"
          download={name}
          className="flex items-center gap-2 self-start rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-panel)] px-3 py-2 text-[12.5px] text-[var(--color-fg)] transition-colors hover:border-[var(--color-line-strong)] focus-ring"
        >
          <FileKindIcon contentType={str(p.contentType)} size={13} />
          <span className="max-w-[280px] truncate">{name}</span>
          <span className="text-[11px] text-[var(--color-faint)]">{formatSize(num(p.size))}</span>
          <Download size={12} className="text-[var(--color-faint)]" />
        </a>
      )}
    </div>
  );
}

const ASK_LABEL: Record<string, string> = {
  waiting: "asks you",
  escalate: "needs you",
};

/** The first line of the activity: who created the issue, and when. */
function CreatedLine({ task, me }: { task: Task; me: string | undefined }) {
  const users = useUsers();
  const creator = task.createdBy ? users.data?.find((u) => u.id === task.createdBy) : undefined;
  const who = task.createdBy && task.createdBy === me ? "You" : creator?.name;
  return (
    <Line time={task.createdAt}>
      {who ? (
        <>
          <span className="font-medium text-[var(--color-fg)]">{who}</span> created the issue
        </>
      ) : (
        "The issue was created"
      )}
    </Line>
  );
}

/**
 * A comment of the owner or of an agent, as a card: the mark of its role, its
 * name and the time since, then the text in Markdown.
 */
function AgentComment({ ev, owner }: { ev: RoomEvent; owner: RoleInfo | undefined }) {
  const p = ev.payload;
  const ask = ASK_LABEL[str(p.status)];
  const color = roleColor(owner ? OWNER_ROLE : "agent");
  return (
    <CommentCard
      time={ev.createdAt}
      head={
        <>
          <span
            aria-hidden
            className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full"
            style={{ backgroundColor: `color-mix(in srgb, ${color} 18%, transparent)` }}
          >
            <span className="h-2 w-2 rounded-full" style={{ backgroundColor: color }} />
          </span>
          <span className="font-medium text-[var(--color-fg-strong)]">
            {owner ? owner.agentName || "Owner" : "Agent"}
          </span>
          {owner?.agentName && <span className="text-[var(--color-faint)]">Owner</span>}
          {ask && <span className="font-medium text-[var(--color-warm)]">{ask}</span>}
        </>
      }
    >
      <Markdown content={str(p.text)} />
    </CommentCard>
  );
}

/** A comment of a person, the current user included: avatar, name, time since, text. */
function PersonComment({ ev, author, me }: { ev: RoomEvent; author: RoomAuthor | null; me: string | undefined }) {
  const name = author ? (author.id === me ? "You" : author.name) : "A person";
  return (
    <CommentCard
      time={ev.createdAt}
      head={
        <>
          <UserAvatar name={author?.name ?? "?"} id={author?.id ?? ""} size={20} />
          <span className="font-medium text-[var(--color-fg-strong)]">{name}</span>
        </>
      }
    >
      <div className="whitespace-pre-wrap text-[13px] leading-relaxed text-[var(--color-fg-strong)]">
        {str(ev.payload.text)}
      </div>
    </CommentCard>
  );
}

function CommentCard({ head, time, children }: { head: React.ReactNode; time: string; children: React.ReactNode }) {
  return (
    <article className="rounded-[var(--radius-lg)] border border-[var(--color-hairline)] bg-[var(--color-elevated)]/40 px-3.5 py-3 [overflow-wrap:anywhere]">
      <div className="flex min-w-0 items-center gap-2 text-[12.5px]">
        {head}
        <span className="shrink-0 text-[11.5px] text-[var(--color-faint)]" title={new Date(time).toLocaleString()}>
          · {formatRelative(time)}
        </span>
      </div>
      <div className="mt-2">{children}</div>
    </article>
  );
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

/** A verdict of the state table that reads better in other words. */
const VERDICT_TEXT: Record<string, string> = {
  changes: "sent back",
};

function verdictColor(verdict: string): string {
  if (VERDICT_GOOD.has(verdict)) return "var(--color-status-done)";
  if (VERDICT_BAD.has(verdict)) return "var(--color-danger-fg)";
  return "var(--color-status-in_progress)";
}

/** What a role handed over: the body of its delivery, with its verdict. */
function Delivery({ ev, role: info }: { ev: RoomEvent; role: RoleInfo | undefined }) {
  const p = ev.payload;
  const role = str(p.role);
  const agentName = info?.agentName ?? "";
  const verdict = str(p.verdict);
  const problems = Array.isArray(p.problems) ? p.problems.filter((x): x is string => typeof x === "string") : [];
  return (
    <article className="rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-panel)] shadow-[inset_0_1px_0_0_#ffffff0a,var(--shadow-sm)]">
      <div className="flex flex-wrap items-center gap-2 border-b border-[var(--color-hairline)] px-3 py-2 text-[12px]">
        <span className="h-1.5 w-1.5 rounded-full" style={{ backgroundColor: roleColor(role) }} />
        <span className="font-medium text-[var(--color-fg)]">{info?.name ?? role}</span>
        {agentName && <span className="text-[var(--color-faint)]">{agentName}</span>}
        <span className="font-mono text-[11px] text-[var(--color-faint)]">{str(p.name)}</span>
        {verdict && (
          <span className="font-medium" style={{ color: verdictColor(verdict) }}>
            {VERDICT_TEXT[verdict] ?? verdict}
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
