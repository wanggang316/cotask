import { useCallback, useEffect, useRef, useState } from "react";
import {
  AlarmClock,
  AlertTriangle,
  Bot,
  Boxes,
  Calendar,
  CheckCircle2,
  ChevronRight,
  CirclePlay,
  Download,
  FolderGit2,
  Gauge,
  GitMerge,
  Layers,
  Paperclip,
  Pencil,
  Sparkle,
  Tag,
  Terminal,
  UserRound,
} from "lucide-react";
import { GITHUB_FG, GitHubIcon, GitHubStateIcon, GitHubStatePill, githubState, type GitHubIconName, type GitHubState } from "@/components/ui/GitHub";
import { PRIORITY_META, STATUS_META, type Attachment, type Priority, type ProjectState, type PullRequest, type Room, type RoomAuthor, type RoomEvent, type Task, type TaskStatus } from "@cotask/core";
import { PriorityIcon } from "@/components/PriorityIcon";
import { StatusIcon } from "@/components/StatusIcon";
import { useProjectStates } from "@/hooks/roomQueries";
import { AgentIcon, hasAgentMark } from "@/components/agents/AgentIcon";
import { useAuth } from "@/auth/AuthContext";
import { UserAvatar } from "@/components/Avatar";
import { Markdown } from "@/components/chat/Markdown";
import { formatRelative } from "@/lib/format";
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
  const states = useProjectStates(task?.projectId).data ?? [];
  const liveJobId = room?.run?.waitKind === "turn" ? room.run.jobId : "";
  const ownerJobId = room?.owner?.working ? room.owner.jobId : "";

  return (
    <div
      ref={scrollRef}
      data-testid="timeline-scroll"
      onScroll={(e) => {
        const el = e.currentTarget;
        atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
      }}
      className="min-h-[40%] flex-1 overflow-y-auto px-4 py-4 md:min-h-0"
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
                  states={states}
                  pullRequests={task?.pullRequests}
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
  states,
  pullRequests,
  fileGone,
  live,
  onOpenTurn,
}: {
  ev: RoomEvent;
  /** The id of the current user. */
  me: string | undefined;
  roles: Map<string, RoleInfo>;
  /** The states of the project, for the icon of a move. */
  states: ProjectState[];
  /** The pull requests of the task as they are now, for the state of a card. */
  pullRequests: Task["pullRequests"] | undefined;
  /** The file of an attachment event was deleted. */
  fileGone: boolean;
  live: boolean;
  onOpenTurn: (jobId: string) => void;
}) {
  const p = ev.payload;
  switch (ev.type) {
    case "message":
      if (str(p.by) === OWNER_ROLE || str(p.by) === "agent" || str(p.by) === "bot") {
        return <AgentComment ev={ev} role={str(p.by)} info={roles.get(str(p.by))} />;
      }
      return <PersonComment ev={ev} author={ev.author} me={me} />;

    case "run_started":
      return (
        <Line time={ev.createdAt} icon={<CirclePlay size={13} />}>
          <Strong>{str(p.name) || str(p.workflow)}</Strong> started
        </Line>
      );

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
            <Line time={ev.createdAt} icon={<StatusIcon status={categoryOf(to, states)} size={13} />}>
              {str(p.by) === "user" ? (
                <>
                  <Who author={ev.author} me={me} /> moved the issue
                </>
              ) : (
                (MOVED_BY[str(p.by)] ?? "Moved")
              )}
              {from ? (
                <>
                  {" "}
                  from <span className="text-[var(--color-fg)]">{from}</span>
                </>
              ) : (
                ""
              )}{" "}
              to <Strong>{to}</Strong>
            </Line>
          )}
          {str(p.comment) && <Quote>{str(p.comment)}</Quote>}
        </div>
      );
    }

    case "field_changed":
      return <FieldChange ev={ev} me={me} roles={roles} />;

    case "workspace":
      return (
        <Line time={ev.createdAt} icon={<FolderGit2 size={13} />}>
          Workspace ready
          {str(p.branch) && (
            <span className="ml-1.5 font-mono text-[11px] text-[var(--color-fg)]">{str(p.branch)}</span>
          )}
        </Line>
      );

    case "turn_started": {
      const role = str(p.role);
      const attempt = num(p.attempt);
      const info = roles.get(role);
      return (
        <button
          onClick={() => onOpenTurn(str(p.jobId))}
          className="group -mx-1.5 flex w-[calc(100%+0.75rem)] items-center gap-2 rounded-[var(--radius-md)] px-1.5 py-1 text-left text-[12.5px] text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)]/60 focus-ring"
        >
          <AgentMark role={role} provider={info?.agentProvider} size={18} />
          <span className="min-w-0 truncate">
            <Strong>{titleCase(info?.name ?? role)}</Strong>
            {live ? (
              <span className="text-[var(--color-accent)]"> is working</span>
            ) : attempt > 1 ? (
              ` took turn ${attempt}`
            ) : (
              " took a turn"
            )}
          </span>
          {live && <span className="h-1.5 w-1.5 shrink-0 animate-pulse rounded-full bg-[var(--color-accent)]" />}
          <Time time={ev.createdAt} />
          <ChevronRight
            size={13}
            className="shrink-0 text-[var(--color-faint)] transition-transform group-hover:translate-x-0.5"
          />
        </button>
      );
    }

    case "turn_finished": {
      const status = str(p.status);
      if (status === "completed") return null;
      return (
        <Line tone="danger" time={ev.createdAt} icon={<AgentMark role={str(p.role)} provider={roles.get(str(p.role))?.agentProvider} size={18} />}>
          The turn of {titleCase(roles.get(str(p.role))?.name ?? str(p.role))} ended: {status}
          {str(p.reason) && ` — ${str(p.reason)}`}
        </Line>
      );
    }

    case "delivery":
      return <Delivery ev={ev} role={roles.get(str(p.role))} />;

    case "attachment":
      return <AttachmentEvent ev={ev} me={me} gone={fileGone} />;

    case "pull_request": {
      // The first event of a pull request is a card; what follows is a line.
      const action = str(p.action);
      if (action === "linked" || action === "opened") {
        const current = pullRequests?.find((pr) => pr.url === str(p.url) || (pr.number === num(p.number) && pr.repo === str(p.repo)));
        return <PullRequestEvent ev={ev} current={current} />;
      }
      const failed = names(p.failedChecks);
      const [icon, color]: [GitHubIconName, string] =
        action === "merged"
          ? ["merge", GITHUB_FG.merged]
          : action === "closed"
            ? ["closed", GITHUB_FG.closed]
            : action === "checks_failed"
              ? ["checkFailed", GITHUB_FG.closed]
              : action === "checks_passed"
                ? ["checkPassed", GITHUB_FG.open]
                : ["pull", GITHUB_FG.neutral];
      const ref = (
        <a
          href={str(p.url)}
          target="_blank"
          rel="noreferrer"
          title={str(p.title) || str(p.repo)}
          className="font-medium text-[var(--color-fg)] underline-offset-2 hover:underline focus-ring"
        >
          #{num(p.number)}
        </a>
      );
      return (
        <Line time={ev.createdAt} icon={<GitHubIcon name={icon} size={14} style={{ color }} />}>
          {action === "checks_failed" ? (
            <>
              Checks failed on {ref}
              {failed.length > 0 && <span className="text-[var(--color-danger-fg)]">: {failed.join(", ")}</span>}
            </>
          ) : action === "checks_passed" ? (
            <>Checks passed on {ref}</>
          ) : action === "merged" ? (
            <>Pull request {ref} merged</>
          ) : action === "closed" ? (
            <>Pull request {ref} closed without a merge</>
          ) : (
            <>
              Pull request {ref} {action.replace(/_/g, " ")}
            </>
          )}
        </Line>
      );
    }

    case "mail_status": {
      const subject = str(p.subject);
      const body = str(p.body);
      return (
        <div className="flex flex-col gap-1">
          <Line time={ev.createdAt} icon={<AlarmClock size={13} />}>
            Status note{subject ? `: ${subject}` : ""}
          </Line>
          {body && <Quote>{body}</Quote>}
        </div>
      );
    }

    case "external_escalation": {
      const text = str(p.text);
      return (
        <div className="flex flex-col gap-1">
          <Line time={ev.createdAt} icon={<AlarmClock size={13} />} tone="danger">
            Human review required
          </Line>
          {text && <Quote>{text}</Quote>}
        </div>
      );
    }

    case "wakeup": {
      const by = str(p.by);
      return (
        <Line time={ev.createdAt} icon={<AlarmClock size={13} />}>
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
        <Line time={ev.createdAt} icon={<Layers size={13} />}>
          Sub-task <Strong>{str(p.identifier)}</Strong>{" "}
          {p.created === true ? (
            "created"
          ) : (
            <>
              is <Strong>{str(p.state)}</Strong>
            </>
          )}
        </Line>
      );

    case "attention":
      return (
        <div className="flex items-start gap-2 rounded-[var(--radius-lg)] bg-[color-mix(in_srgb,var(--color-warm)_10%,transparent)] px-3.5 py-2.5 text-[12.5px] text-[var(--color-fg)]">
          <AlertTriangle size={13} className="mt-0.5 shrink-0 text-[var(--color-warm)]" />
          <div className="min-w-0 flex-1 [overflow-wrap:anywhere]">
            <Markdown content={str(p.reason)} />
          </div>
        </div>
      );

    case "resolved":
      return (
        <Line time={ev.createdAt} icon={<CheckCircle2 size={13} />}>
          {str(p.by) === "user" ? <Who author={ev.author} me={me} /> : (ADDED_BY[str(p.by)] ?? "A person")} chose:{" "}
          <Strong>{str(p.action)}</Strong>
        </Line>
      );

    case "input_requested":
      if (!str(p.text)) return null;
      return <Quote>{str(p.text)}</Quote>;

    case "exec":
      return (
        <Line
          time={ev.createdAt}
          icon={<Terminal size={13} />}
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
    <div className="flex flex-col gap-1.5 [&>*:not(:first-child)]:ml-[26px]">
      <Line time={ev.createdAt} icon={<Paperclip size={13} />}>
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

/** "owner" → "Owner". */
function titleCase(s: string): string {
  return s ? s[0].toUpperCase() + s.slice(1) : s;
}

/** The category of a state, by its name, for its icon. */
function categoryOf(name: string, states: ProjectState[]): TaskStatus {
  const lower = name.toLowerCase();
  const state = states.find((s) => s.name.toLowerCase() === lower);
  if (state) return state.category as TaskStatus;
  const known = (Object.keys(STATUS_META) as TaskStatus[]).find((k) => STATUS_META[k].label.toLowerCase() === lower);
  return known ?? "in_progress";
}

/** The first line of the activity: who created the issue, and when. */
function CreatedLine({ task, me }: { task: Task; me: string | undefined }) {
  const users = useUsers();
  const creator = task.createdBy ? users.data?.find((u) => u.id === task.createdBy) : undefined;
  const who = task.createdBy && task.createdBy === me ? "You" : creator?.name;
  return (
    <Line
      time={task.createdAt}
      icon={creator ? <UserAvatar name={creator.name} id={creator.id} size={18} /> : undefined}
    >
      {who ? (
        <>
          <Strong>{who}</Strong> created the issue
        </>
      ) : (
        "The issue was created"
      )}
    </Line>
  );
}

/**
 * An agent: the brand mark of its provider (Claude, Codex…) in a circle, or,
 * for a provider without one, a sparkle in the color of its role.
 */
export function AgentMark({ role, provider, size = 20 }: { role: string; provider?: string; size?: number }) {
  if (hasAgentMark(provider)) {
    return (
      <span
        aria-hidden
        className="flex shrink-0 items-center justify-center rounded-full bg-[var(--color-elevated)] text-[var(--color-fg-strong)]"
        style={{ width: size, height: size }}
      >
        <AgentIcon provider={provider} size={Math.round(size * 0.6)} />
      </span>
    );
  }
  const color = roleColor(role || "agent");
  return (
    <span
      aria-hidden
      className="flex shrink-0 items-center justify-center rounded-full"
      style={{ width: size, height: size, backgroundColor: `color-mix(in srgb, ${color} 16%, transparent)`, color }}
    >
      <Sparkle size={Math.round(size * 0.55)} strokeWidth={2.4} />
    </span>
  );
}

/** The name of an agent in a head: its role. Its mark says which agent it is. */
function AgentName({ role, info }: { role: string; info: RoleInfo | undefined }) {
  const name = titleCase(info?.name ?? (role === "bot" ? "Bot" : role === OWNER_ROLE ? "Owner" : "Agent"));
  return (
    <span className="font-semibold text-[var(--color-fg-strong)]" title={info?.agentName || undefined}>
      {name}
    </span>
  );
}

/**
 * A comment of the owner, of an agent or of the bot, as a card: the mark and
 * name of its role, its agent and the time since, then the text in Markdown.
 */
function AgentComment({ ev, role, info }: { ev: RoomEvent; role: string; info: RoleInfo | undefined }) {
  const ask = ASK_LABEL[str(ev.payload.status)];
  return (
    <ActivityCard
      time={ev.createdAt}
      head={
        <>
          <AgentMark role={role === "agent" ? "" : role} provider={role === "agent" ? undefined : info?.agentProvider} />
          <AgentName role={role} info={role === "agent" ? undefined : info} />
          {ask && <span className="font-medium text-[var(--color-warm)]">{ask}</span>}
        </>
      }
    >
      <Markdown content={str(ev.payload.text)} />
    </ActivityCard>
  );
}

/** A comment of a person, the current user included: avatar, name, time since, text. */
function PersonComment({ ev, author, me }: { ev: RoomEvent; author: RoomAuthor | null; me: string | undefined }) {
  const name = author ? (author.id === me ? "You" : author.name) : "A person";
  return (
    <ActivityCard
      time={ev.createdAt}
      head={
        <>
          <UserAvatar name={author?.name ?? "?"} id={author?.id ?? ""} size={20} />
          <span className="font-semibold text-[var(--color-fg-strong)]">{name}</span>
        </>
      }
    >
      <Markdown content={str(ev.payload.text)} />
    </ActivityCard>
  );
}

/**
 * A card of the activity, for what someone wrote: a comment or a delivery.
 * Every card has the same fill, corners and head: avatar or agent mark, name,
 * what it is, and the time since on the right.
 */
export function ActivityCard({ head, time, children }: { head: React.ReactNode; time: string; children: React.ReactNode }) {
  return (
    <article className="rounded-[var(--radius-lg)] bg-[var(--color-elevated)]/60 px-3.5 py-3 [overflow-wrap:anywhere]">
      <div className="flex min-w-0 items-center gap-2 text-[12.5px]">
        {head}
        <Time time={time} />
      </div>
      <div className="mt-2 text-[13px]">{children}</div>
    </article>
  );
}

export function Strong({ children }: { children: React.ReactNode }) {
  return <span className="font-medium text-[var(--color-fg)]">{children}</span>;
}

/** The time since a moment, with the full date on hover. */
export function Time({ time }: { time: string }) {
  return (
    <time
      dateTime={time}
      title={new Date(time).toLocaleString()}
      className="ml-auto shrink-0 pl-2 text-[11.5px] text-[var(--color-faint)]"
    >
      {formatRelative(time)}
    </time>
  );
}

/** Words that belong to the line above, indented under its sentence. */
export function Quote({ children }: { children: React.ReactNode }) {
  return (
    <div className="ml-[26px] border-l-2 border-[var(--color-hairline)] pl-3 text-[12.5px] text-[var(--color-muted)] [overflow-wrap:anywhere]">
      {children}
    </div>
  );
}

/**
 * A line of the activity, for what happened: an icon in a column of its
 * own, one sentence, and the time since.
 */
export function Line({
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
        "flex items-center gap-2 text-[12.5px]",
        tone === "danger" ? "text-[var(--color-danger-fg)]" : "text-[var(--color-muted)]",
      )}
    >
      <span className="flex w-[18px] shrink-0 items-center justify-center text-[var(--color-faint)]">
        {icon ?? <span className="h-1.5 w-1.5 rounded-full bg-[var(--color-border)]" />}
      </span>
      <span className="min-w-0 [overflow-wrap:anywhere]">{children}</span>
      {time && <Time time={time} />}
    </div>
  );
}

/** Who made an event that is not a move: a person, or a role. */
function Actor({ ev, me, roles }: { ev: RoomEvent; me: string | undefined; roles: Map<string, RoleInfo> }) {
  const by = str(ev.payload.by);
  if (ev.author || by === "user") return <Who author={ev.author} me={me} />;
  if (by === OWNER_ROLE) return <Strong>{titleCase(roles.get(OWNER_ROLE)?.name ?? "Owner")}</Strong>;
  return <Strong>{ADDED_BY[by] ?? (titleCase(roles.get(by)?.name ?? by) || "Someone")}</Strong>;
}

function text(v: unknown): string {
  return typeof v === "number" ? String(v) : str(v);
}

function names(v: unknown): string[] {
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
}

/**
 * A change of one field: priority, assignee, labels, project, due date,
 * estimate, title, or the status of an issue without a project.
 */
function FieldChange({ ev, me, roles }: { ev: RoomEvent; me: string | undefined; roles: Map<string, RoleInfo> }) {
  const p = ev.payload;
  const from = text(p.from);
  const to = text(p.to);
  const who = <Actor ev={ev} me={me} roles={roles} />;
  switch (str(p.field)) {
    case "priority": {
      const old = (num(p.from) as Priority) ?? 0;
      const next = (num(p.to) as Priority) ?? 0;
      return (
        <Line time={ev.createdAt} icon={<PriorityIcon priority={next} size={14} />}>
          {who}{" "}
          {next === 0 ? (
            "removed the priority"
          ) : old === 0 ? (
            <>
              set the priority to <Strong>{PRIORITY_META[next].label}</Strong>
            </>
          ) : (
            <>
              changed the priority from <span className="text-[var(--color-fg)]">{PRIORITY_META[old].label}</span> to{" "}
              <Strong>{PRIORITY_META[next].label}</Strong>
            </>
          )}
        </Line>
      );
    }
    case "assignee":
      return (
        <Line time={ev.createdAt} icon={to ? <UserAvatar name={to} id={to} size={18} /> : <UserRound size={13} />}>
          {who}{" "}
          {!to ? (
            <>
              unassigned <Strong>{from || "the issue"}</Strong>
            </>
          ) : ev.author && ev.author.name === to ? (
            "self-assigned the issue"
          ) : (
            <>
              assigned the issue to <Strong>{to}</Strong>
            </>
          )}
        </Line>
      );
    case "assigneeAgentId":
      return (
        <Line time={ev.createdAt} icon={<Bot size={13} />}>
          {who}{" "}
          {!to ? (
            <>
              unassigned agent <Strong>{from || "from the issue"}</Strong>
            </>
          ) : (
            <>
              assigned agent <Strong>{to}</Strong>
            </>
          )}
        </Line>
      );
    case "closeOnMerge": {
      const label = p.to === true ? "Auto-close" : p.to === false ? "Keep open" : "Inherit";
      return (
        <Line time={ev.createdAt} icon={<GitMerge size={13} />}>
          {who} set PR merge behavior to <Strong>{label}</Strong>
        </Line>
      );
    }
    case "labels": {
      const added = names(p.added);
      const removed = names(p.removed);
      return (
        <Line time={ev.createdAt} icon={<Tag size={13} />}>
          {who}
          {added.length > 0 && (
            <>
              {added.length === 1 ? " added the label " : " added the labels "}
              <Strong>{added.join(", ")}</Strong>
            </>
          )}
          {added.length > 0 && removed.length > 0 && " and"}
          {removed.length > 0 && (
            <>
              {removed.length === 1 ? " removed the label " : " removed the labels "}
              <Strong>{removed.join(", ")}</Strong>
            </>
          )}
        </Line>
      );
    }
    case "project":
      return (
        <Line time={ev.createdAt} icon={<Boxes size={13} />}>
          {who}{" "}
          {to ? (
            <>
              moved the issue to <Strong>{to}</Strong>
            </>
          ) : (
            <>
              removed the issue from <Strong>{from}</Strong>
            </>
          )}
        </Line>
      );
    case "dueDate":
      return (
        <Line time={ev.createdAt} icon={<Calendar size={13} />}>
          {who}{" "}
          {to ? (
            <>
              set the due date to <Strong>{new Date(to).toLocaleDateString(undefined, { dateStyle: "medium" })}</Strong>
            </>
          ) : (
            "removed the due date"
          )}
        </Line>
      );
    case "estimate":
      return (
        <Line time={ev.createdAt} icon={<Gauge size={13} />}>
          {who}{" "}
          {to ? (
            <>
              set the estimate to <Strong>{to}</Strong>
            </>
          ) : (
            "removed the estimate"
          )}
        </Line>
      );
    case "title":
      return (
        <Line time={ev.createdAt} icon={<Pencil size={13} />}>
          {who} renamed the issue to <Strong>{to}</Strong>
        </Line>
      );
    case "status": {
      const next = (to in STATUS_META ? to : "backlog") as TaskStatus;
      return (
        <Line time={ev.createdAt} icon={<StatusIcon status={next} size={13} />}>
          {who} changed the status from{" "}
          <span className="text-[var(--color-fg)]">{STATUS_META[from as TaskStatus]?.label ?? from}</span> to{" "}
          <Strong>{STATUS_META[next].label}</Strong>
        </Line>
      );
    }
    default:
      return null;
  }
}

/**
 * A pull request that was linked or opened, as a card that opens it, as on
 * GitHub: the icon of its state, its title, the repository and number, and
 * the state pill. The state is the pull request's state now, when it is known.
 */
function PullRequestEvent({ ev, current }: { ev: RoomEvent; current: PullRequest | undefined }) {
  const p = ev.payload;
  const number = num(p.number);
  const state: GitHubState = current?.live ? githubState(current) : "open";
  const repo = str(p.repo).split("/").pop() ?? "";
  return (
    <a
      href={str(p.url)}
      target="_blank"
      rel="noreferrer"
      aria-label={`Pull request #${number} ${str(p.action)}`}
      className="flex items-center gap-2.5 rounded-[var(--radius-lg)] bg-[var(--color-elevated)]/60 px-3.5 py-3 text-[12.5px] transition-colors hover:bg-[var(--color-elevated)] focus-ring"
    >
      <GitHubStateIcon state={state} size={16} />
      <span className="min-w-0 flex-1">
        <span className="block truncate font-medium text-[var(--color-fg-strong)]">
          {str(p.title) || `Pull request #${number}`}
        </span>
        <span className="mt-0.5 block text-[var(--color-muted)]">
          {repo && <>{repo}</>}#{number} {str(p.action)}
          <span className="text-[var(--color-faint)]">
            {" · "}
            <time dateTime={ev.createdAt} title={new Date(ev.createdAt).toLocaleString()}>
              {formatRelative(ev.createdAt)}
            </time>
          </span>
        </span>
      </span>
      <GitHubStatePill state={state} />
    </a>
  );
}

const VERDICT_GOOD = new Set(["done", "clean", "merged", "spec", "success"]);
const VERDICT_BAD = new Set(["blocked", "incomplete"]);

/** A verdict of the state table that reads better in other words. */
const VERDICT_TEXT: Record<string, string> = {
  changes: "Sent back",
};

function verdictColor(verdict: string): string {
  if (VERDICT_GOOD.has(verdict)) return "var(--color-status-done)";
  if (VERDICT_BAD.has(verdict)) return "var(--color-danger-fg)";
  return "var(--color-status-in_progress)";
}

/** What a role handed over, as a card like a comment, with its verdict. */
function Delivery({ ev, role: info }: { ev: RoomEvent; role: RoleInfo | undefined }) {
  const p = ev.payload;
  const role = str(p.role);
  const verdict = str(p.verdict);
  const problems = names(p.problems);
  return (
    <ActivityCard
      time={ev.createdAt}
      head={
        <>
          <AgentMark role={role} provider={info?.agentProvider} />
          <AgentName role={role} info={info ?? { name: role, agentName: "" }} />
          {verdict && (
            <span
              className="rounded-full px-2 py-px text-[11px] font-medium"
              style={{
                color: verdictColor(verdict),
                backgroundColor: `color-mix(in srgb, ${verdictColor(verdict)} 14%, transparent)`,
              }}
            >
              {VERDICT_TEXT[verdict] ?? titleCase(verdict)}
            </span>
          )}
        </>
      }
    >
      <Markdown content={str(p.body)} />
      {problems.length > 0 && (
        <div className="mt-2 flex items-start gap-1.5 text-[12px] text-[var(--color-warm)]">
          <AlertTriangle size={12} className="mt-0.5 shrink-0" />
          Incomplete: {problems.join("; ")}
        </div>
      )}
    </ActivityCard>
  );
}
