import { useCallback, useEffect, useRef, useState, type CSSProperties } from "react";
import { useMutation } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { Link, useParams } from "react-router-dom";
import {
  ArrowUp,
  Square,
  Bell,
  Check,
  CircleAlert,
  Settings,
  Clock,
  Download,
  Plus,
  Pause,
  Wrench,
  X,
} from "lucide-react";
import type { BotOutputLine, ChannelEvent, Project, ProjectBot } from "@cotask/core";
import { useAuth } from "@/auth/AuthContext";
import { UserAvatar } from "@/components/Avatar";
import { Markdown } from "@/components/chat/Markdown";
import { Button } from "@/components/ui/Button";
import { ActivityCard, AgentMark, Line, Quote, Strong } from "@/components/room/RoomTimeline";
import { FileKindIcon, fileKind, fileUrl, formatSize } from "@/components/room/RoomFiles";
import { ImageViewer } from "@/components/ui/ImageViewer";
import { useProjects } from "@/hooks/queries";
import { usePermissions } from "@/hooks/teamQueries";
import {
  useBotOutput,
  useChannel,
  useChannelStream,
  useDecideProposal,
  usePostChannelMessage,
  usePostChannelMessageWithFiles,
  useProjectBot,
} from "@/hooks/botQueries";
import { cn } from "@/lib/cn";
import { useTeamPath } from "@/team/TeamScope";
import { useFilterStore } from "@/store/useFilterStore";
import { ProjectTile } from "@/components/ProjectIcon";
import { Toolbar } from "@/components/Toolbar";
import { RoomPanel } from "@/components/room/RoomPanel";
import { ProjectSettingsModal } from "@/components/project/ProjectSettingsModal";
import { ScheduleModal } from "@/components/schedules/ScheduleModal";
import { ScheduleRow } from "@/pages/SchedulesPage";
import { ListView } from "@/views/ListView";
import { BoardView } from "@/views/BoardView";
import { useSchedules } from "@/hooks/scheduleQueries";
import { useUIStore } from "@/store/useUIStore";
import { useResizableWidth } from "@/hooks/useResizableWidth";
import { ResizeHandle } from "@/components/ui/ResizeHandle";
import { ScrollToEndButton } from "@/components/ui/ScrollToEndButton";

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function num(v: unknown): number {
  return typeof v === "number" ? v : 0;
}

type MessageFile = { id: string; name: string; contentType: string; size: number };

/** The files of a message of the channel. */
function messageFiles(payload: Record<string, unknown>): MessageFile[] {
  const list = Array.isArray(payload.files) ? payload.files : [];
  return list.flatMap((f) => {
    if (!f || typeof f !== "object") return [];
    const o = f as Record<string, unknown>;
    const id = str(o.id);
    return id ? [{ id, name: str(o.name) || "file", contentType: str(o.contentType), size: num(o.size) }] : [];
  });
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/**
 * The page of a project. On the left, the channel (ADR 0015): the people of
 * the team talk to the bot of the project, see what it did and what woke it,
 * and apply or dismiss the changes of the settings that it proposes. On the
 * right, the issues and the schedules of the project in two tabs; an issue
 * or a schedule opens in a drawer over the page. The gear opens the settings
 * of the project. A small screen shows one of the three at a time.
 */
export function ChannelPage() {
  const { projectId = "" } = useParams();
  const projects = useProjects();
  const project = (projects.data ?? []).find((p) => p.id === projectId);
  const bot = useProjectBot(projectId);
  const channel = useChannel(projectId);
  useChannelStream(projectId);
  const setScope = useFilterStore((s) => s.setScope);
  const view = useFilterStore((s) => s.view);
  const roomTaskId = useUIStore((s) => s.roomTaskId);
  const closeRoom = useUIStore((s) => s.closeRoom);
  // A small screen shows one pane at a time; a wide one shows the bot on
  // the left and the issues or the schedules on the right.
  const [pane, setPane] = useState<ProjectPane>("bot");
  const [settingsOpen, setSettingsOpen] = useState(false);

  // The issues on the right are those of this project.
  useEffect(() => {
    if (projectId) setScope({ kind: "project", id: projectId });
  }, [projectId, setScope]);

  // A room of another page does not stay open over this one.
  useEffect(() => {
    closeRoom();
  }, [projectId, closeRoom]);

  const sideTab: "issues" | "schedules" = pane === "schedules" ? "schedules" : "issues";
  // The width of the column of the issues and the schedules; the bot takes
  // the rest.
  const side = useResizableWidth({
    storageKey: "cotask.width.project-side",
    initial: 640,
    min: 420,
    max: Math.max(420, Math.round(window.innerWidth * 0.62)),
  });

  return (
    <div className="flex h-full min-h-0 flex-col md:flex-row">
      <section
        aria-label="Bot"
        className={cn("flex min-w-0 flex-col md:flex-1", pane === "bot" ? "min-h-0 flex-1" : "shrink-0")}
      >
        <header className="flex h-14 shrink-0 items-center gap-3 border-b border-[var(--color-hairline)] px-4">
          {project && <ProjectTile project={project} size={28} />}
          <div className="min-w-0">
            <h1 className="truncate text-[14px] font-semibold text-[var(--color-fg-strong)]">
              {project ? project.name : "Channel"}
            </h1>
            <BotStatus bot={bot.data} />
          </div>
          <button
            type="button"
            onClick={() => setSettingsOpen(true)}
            disabled={!project}
            title="Project settings"
            aria-label="Project settings"
            className="ml-auto flex h-8 w-8 shrink-0 items-center justify-center rounded-[var(--radius-md)] text-[var(--color-muted)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring disabled:opacity-50"
          >
            <Settings size={17} />
          </button>
        </header>

        {/* The panes of a small screen. */}
        <div className="shrink-0 border-b border-[var(--color-hairline)] px-4 py-2 md:hidden">
          <PaneTabs
            value={pane}
            onChange={setPane}
            options={[
              { value: "bot", label: "Bot" },
              { value: "issues", label: "Issues", aria: "Issues of the project" },
              { value: "schedules", label: "Schedules", aria: "Schedules of the project" },
            ]}
          />
        </div>

        <div className={cn("min-h-0 flex-1 flex-col", pane === "bot" ? "flex" : "hidden md:flex")}>
          <Timeline
            projectId={projectId}
            events={channel.data ?? []}
            loading={channel.isLoading}
            bot={bot.data}
          />

          <div className="shrink-0 px-4 pb-4">
            {bot.data?.ask && <AskCard projectId={projectId} bot={bot.data} />}
            {bot.data && !bot.data.agentId ? <NoBot project={project} /> : <Composer projectId={projectId} jobId={bot.data?.working ? bot.data.jobId : undefined} />}
          </div>
        </div>
      </section>

      <section
        aria-label={sideTab === "issues" ? "Issues" : "Schedules"}
        className={cn(
          "relative min-h-0 min-w-0 flex-1 flex-col border-[var(--color-hairline)] md:w-[var(--side-w)] md:max-w-[62vw] md:flex-none md:border-l",
          pane === "bot" ? "hidden md:flex" : "flex",
        )}
        style={{ "--side-w": `${side.width}px` } as CSSProperties}
      >
        <ResizeHandle label="Resize the issues" edge="left" resizable={side} />
        <div className="hidden h-14 shrink-0 items-center border-b border-[var(--color-hairline)] px-4 md:flex">
          <PaneTabs
            size="lg"
            value={sideTab}
            onChange={setPane}
            options={[
              { value: "issues", label: "Issues", aria: "Issues of the project" },
              { value: "schedules", label: "Schedules", aria: "Schedules of the project" },
            ]}
          />
        </div>
        {sideTab === "issues" ? (
          <div className="flex min-h-0 flex-1 flex-col">
            <Toolbar embedded />
            <div className="min-h-0 flex-1">{view === "list" ? <ListView /> : <BoardView />}</div>
          </div>
        ) : (
          <ProjectSchedules projectId={projectId} />
        )}
      </section>

      {roomTaskId && <RoomPanel taskId={roomTaskId} floating />}
      {settingsOpen && project && (
        <ProjectSettingsModal project={project} onClose={() => setSettingsOpen(false)} />
      )}
    </div>
  );
}

type ProjectPane = "bot" | "issues" | "schedules";

/** A segmented control of the panes of the page of a project. */
function PaneTabs<T extends ProjectPane>({
  value,
  onChange,
  options,
  size = "md",
}: {
  value: T;
  onChange: (v: T) => void;
  options: { value: T; label: string; aria?: string }[];
  size?: "md" | "lg";
}) {
  return (
    <div
      role="tablist"
      className="flex w-full items-center rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/40 p-0.5 md:w-auto"
    >
      {options.map((o) => {
        const on = o.value === value;
        return (
          <button
            key={o.value}
            type="button"
            role="tab"
            aria-selected={on}
            aria-label={o.aria}
            onClick={() => onChange(o.value)}
            className={cn(
              "flex-1 rounded-[var(--radius-sm)] font-medium transition-colors focus-ring md:flex-none",
              size === "lg" ? "h-8 px-4 text-[13.5px]" : "h-7 px-3 text-[12.5px]",
              on
                ? "bg-[var(--color-elevated)] text-[var(--color-fg-strong)] shadow-sm"
                : "text-[var(--color-muted)] hover:text-[var(--color-fg)]",
            )}
          >
            {o.label}
          </button>
        );
      })}
    </div>
  );
}

/** The schedules of one project; a click opens one in a drawer. */
function ProjectSchedules({ projectId }: { projectId: string }) {
  const schedules = useSchedules();
  const projects = useProjects();
  const project = (projects.data ?? []).find((p) => p.id === projectId);
  // undefined: closed. null: create. An id: that schedule.
  const [editing, setEditing] = useState<string | null | undefined>(undefined);
  const list = (schedules.data ?? []).filter((s) => s.projectId === projectId);
  const editingSchedule = editing ? (list.find((s) => s.id === editing) ?? null) : null;

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <div className="flex flex-col gap-3 px-4 py-4">
        <div className="flex items-center justify-between gap-3">
          <p className="text-[12.5px] text-[var(--color-muted)]">
            Work that starts at set times. Each run creates an issue here, or wakes the bot.
          </p>
          <Button
            variant="primary"
            size="sm"
            disabled={!project || project.status !== "active"}
            onClick={() => setEditing(null)}
          >
            <Plus size={14} />
            New schedule
          </Button>
        </div>
        {schedules.isLoading ? (
          <p className="text-[12.5px] text-[var(--color-faint)]">Loading schedules…</p>
        ) : schedules.error ? (
          <p className="text-[12.5px] text-[var(--color-danger-fg)]">{schedules.error.message}</p>
        ) : list.length === 0 ? (
          <p className="py-8 text-center text-[12.5px] text-[var(--color-faint)]">
            No schedules yet. A schedule can write the weekly report or triage the new issues every morning.
          </p>
        ) : (
          <div className="panel-raised divide-y divide-[var(--color-hairline)] overflow-hidden rounded-[var(--radius-xl)] border border-[var(--color-border)]">
            {list.map((s) => (
              <ScheduleRow key={s.id} schedule={s} project={undefined} onOpen={() => setEditing(s.id)} />
            ))}
          </div>
        )}
      </div>
      {editing !== undefined && (
        <ScheduleModal
          key={editing ?? "new"}
          drawer
          schedule={editingSchedule}
          defaultProjectId={projectId}
          onClose={() => setEditing(undefined)}
        />
      )}
    </div>
  );
}

function BotStatus({ bot }: { bot: ProjectBot | undefined }) {
  if (!bot) return null;
  if (!bot.agentId) return <p className="text-[11.5px] text-[var(--color-faint)]">No bot</p>;
  const name = bot.agentName || "The bot";
  let state: React.ReactNode;
  if (bot.working) {
    state = (
      <span className="inline-flex items-center gap-1 text-[var(--color-accent)]">
        <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-[var(--color-accent)]" />
        working
      </span>
    );
  } else if (bot.status === "error") {
    state = <span className="text-[var(--color-danger)]">error</span>;
  } else if (bot.paused) {
    state = <span className="text-[var(--color-warm)]">paused: {bot.paused}</span>;
  } else if (bot.limited) {
    state = <span className="text-[var(--color-warm)]">reached its limit of turns</span>;
  } else if (bot.ask) {
    state = <span className="text-[var(--color-warm)]">waits for you</span>;
  } else {
    state = <span>idle</span>;
  }
  return (
    <p className="flex items-center gap-1.5 text-[11.5px] text-[var(--color-faint)]">
      <span className="font-medium text-[var(--color-muted)]">{name}</span>
      {state}
    </p>
  );
}

function Timeline({
  projectId,
  events,
  loading,
  bot,
}: {
  projectId: string;
  events: ChannelEvent[];
  loading: boolean;
  bot: ProjectBot | undefined;
}) {
  const endRef = useRef<HTMLDivElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const count = events.length;
  const replied = turnReplied(events);
  const working = !!bot?.working && !replied;
  const output = useBotOutput(projectId, working);
  const lines = working && output.data && output.data.jobId === bot?.jobId ? output.data.lines : [];
  const outputSize = lines.reduce((n, l) => n + l.text.length, 0);
  useEffect(() => {
    endRef.current?.scrollIntoView({ block: "end" });
  }, [count, working, outputSize]);
  const me = useAuth().user?.id;
  const who: BotWho = { name: bot?.agentName || "Bot", provider: bot?.agentProvider };

  return (
    <div ref={scrollRef} role="log" aria-label="Channel" className="min-h-0 flex-1 overflow-y-auto px-4 py-4">
      <div className="mx-auto flex max-w-[760px] flex-col">
        {loading ? (
          <div className="text-[12.5px] text-[var(--color-faint)]">Loading the channel…</div>
        ) : count === 0 ? (
          <div className="text-[12.5px] leading-relaxed text-[var(--color-faint)]">
            Nothing happened in this channel yet. Ask the bot to plan the work, create issues, or report on
            the project.
          </div>
        ) : (
          <ol className="flex flex-col gap-3">
            {events.map((ev) => (
              <li key={ev.seq}>
                <Event projectId={projectId} ev={ev} me={me} bot={who} />
              </li>
            ))}
          </ol>
        )}
        {working && !loading && (
          <div className="mt-3">
            <WorkingCard bot={who} lines={lines} />
          </div>
        )}
        <div ref={endRef} />
      </div>
      <ScrollToEndButton scrollRef={scrollRef} />
    </div>
  );
}

/** The bot as the rows of the channel show it: the name and the brand of its agent. */
type BotWho = { name: string; provider: string | undefined };

function BotMark({ bot, size }: { bot: BotWho; size?: number }) {
  return <AgentMark role="bot" provider={bot.provider} size={size} />;
}

/**
 * Whether the running turn wrote its final record: a reply or "nothing to
 * do" after the last start of a turn. The record then replaces the bubble at
 * once, before the bot reads as idle.
 */
function turnReplied(events: ChannelEvent[]): boolean {
  for (let i = events.length - 1; i >= 0; i--) {
    const ev = events[i];
    if (ev.type === "turn_started") return false;
    if (ev.type === "quiet" || (ev.type === "message" && str(ev.payload.by) === "bot")) return true;
  }
  return false;
}

/**
 * The card of a running turn of the bot: the text that the agent writes and
 * a short line for each of its steps, as they come. The final reply replaces
 * it; the history does not keep it.
 */
function WorkingCard({ bot, lines }: { bot: BotWho; lines: BotOutputLine[] }) {
  return (
    <article
      role="status"
      aria-label={`${bot.name} is working`}
      className="rounded-[var(--radius-lg)] bg-[var(--color-elevated)]/60 px-3.5 py-3 [overflow-wrap:anywhere]"
    >
      <div className="flex min-w-0 items-center gap-2 text-[12.5px]">
        <BotMark bot={bot} />
        <span className="font-semibold text-[var(--color-fg-strong)]">{bot.name}</span>
        <span className="text-[var(--color-accent)]">is working</span>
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
      {lines.length > 0 && (
        <div className="mt-2 flex flex-col gap-1.5 text-[13px]">
          {lines.map((l) =>
            l.kind === "step" ? (
              <div key={l.seq} className="flex items-center gap-1.5 text-[12px] text-[var(--color-muted)]">
                <Wrench size={12} className="shrink-0 text-[var(--color-faint)]" />
                <span className="min-w-0 truncate">{l.text}</span>
              </div>
            ) : (
              <div key={l.seq} className="text-[var(--color-muted)]">
                <Markdown content={l.text} />
              </div>
            ),
          )}
        </div>
      )}
    </article>
  );
}

/**
 * One row of the channel, in the two kinds of rows of the activity of an
 * issue: a line for what happened (a turn, an action of the bot, a notice,
 * a schedule), a card for what someone wrote (a message, a proposal).
 */
function Event({
  projectId,
  ev,
  me,
  bot,
}: {
  projectId: string;
  ev: ChannelEvent;
  me: string | undefined;
  bot: BotWho;
}) {
  const p = ev.payload;
  switch (ev.type) {
    case "message":
      if (str(p.by) === "bot") return <BotMessage ev={ev} bot={bot} />;
      return <PersonMessage ev={ev} me={me} />;
    case "notice":
      return (
        <Line icon={<Bell size={13} />} time={ev.createdAt}>
          {str(p.text)}
        </Line>
      );
    case "schedule":
      return (
        <div className="flex flex-col gap-1.5">
          <Line icon={<Clock size={13} />} time={ev.createdAt}>
            {str(p.scheduleName) ? (
              <>
                The schedule <Strong>{str(p.scheduleName)}</Strong> woke <Strong>{bot.name}</Strong>
              </>
            ) : (
              <>
                A schedule woke <Strong>{bot.name}</Strong>
              </>
            )}
          </Line>
          {str(p.text) && <ClippedQuote text={str(p.text)} />}
        </div>
      );
    case "action":
      return <ActionLine ev={ev} bot={bot} />;
    case "quiet":
      return (
        <div className="flex flex-col gap-1.5">
          <Line icon={<BotMark bot={bot} size={18} />} time={ev.createdAt}>
            <Strong>{bot.name}</Strong> had nothing to do
          </Line>
          {str(p.text) && <ClippedQuote text={str(p.text)} />}
        </div>
      );
    case "turn_started":
      return (
        <Line icon={<BotMark bot={bot} size={18} />} time={ev.createdAt}>
          <Strong>{bot.name}</Strong> {num(p.attempt) > 1 ? `took turn ${num(p.attempt)}` : "took a turn"}
        </Line>
      );
    case "bot_status":
      return (
        <Line
          icon={str(p.status) === "failed" ? <CircleAlert size={13} /> : <Pause size={13} />}
          tone={str(p.status) === "failed" ? "danger" : "muted"}
          time={ev.createdAt}
        >
          {str(p.text) || `The bot is ${str(p.status)}.`}
        </Line>
      );
    case "proposal":
      return <Proposal projectId={projectId} ev={ev} bot={bot} />;
    default:
      return null;
  }
}

/**
 * What the bot did, read from the text of the event: a verb, the issue, the
 * rest of the sentence and the words it wrote. "wrote in the room of COT-26:
 * …" (older events) and "commented on COT-26" with a quote (newer ones) both
 * read as a comment on COT-26.
 */
export function channelAction(p: Record<string, unknown>): {
  verb: string;
  ref: string;
  rest: string;
  quote: string;
} {
  const text = str(p.text);
  const ref = str(p.identifier);
  let quote = str(p.quote);
  const legacy = "wrote in the room of ";
  if (text.startsWith(legacy)) {
    const body = text.slice(legacy.length);
    const i = body.indexOf(":");
    if (!quote && i >= 0) quote = body.slice(i + 1).trim();
    return { verb: "commented on", ref: (i >= 0 ? body.slice(0, i) : body).trim(), rest: "", quote };
  }
  const at = ref ? text.indexOf(ref) : -1;
  if (at >= 0) {
    return { verb: text.slice(0, at).trim(), ref, rest: text.slice(at + ref.length), quote };
  }
  return { verb: text, ref: "", rest: "", quote };
}

function ActionLine({ ev, bot }: { ev: ChannelEvent; bot: BotWho }) {
  const a = channelAction(ev.payload);
  return (
    <div className="flex flex-col gap-1.5">
      <Line icon={<BotMark bot={bot} size={18} />} time={ev.createdAt}>
        <Strong>{bot.name}</Strong> {a.verb}
        {a.ref && (
          <>
            {" "}
            <Strong>{a.ref}</Strong>
          </>
        )}
        {a.rest}
      </Line>
      {a.quote && <ClippedQuote text={a.quote} />}
    </div>
  );
}

/** Words under a line, kept to three lines; the full text is on hover. */
function ClippedQuote({ text }: { text: string }) {
  return (
    <Quote>
      <p title={text} className="line-clamp-3 whitespace-pre-wrap">
        {text}
      </p>
    </Quote>
  );
}

const ASK_LABEL: Record<string, string> = {
  waiting: "asks you",
  escalate: "needs your decision",
  stopped: "stopped",
};

/** A message of the bot, as a card: mark, name, what it waits for, time since; then the text and its options. */
function BotMessage({ ev, bot }: { ev: ChannelEvent; bot: BotWho }) {
  const p = ev.payload;
  const status = str(p.status);
  const ask = ASK_LABEL[status];
  const options = Array.isArray(p.options) ? p.options.filter((o): o is string => typeof o === "string") : [];
  return (
    <ActivityCard
      time={ev.createdAt}
      head={
        <>
          <BotMark bot={bot} />
          <span className="font-semibold text-[var(--color-fg-strong)]">{bot.name}</span>
          {ask && (
            <span
              className={cn(
                status === "stopped" ? "text-[var(--color-faint)]" : "font-medium text-[var(--color-warm)]",
              )}
            >
              {ask}
            </span>
          )}
        </>
      }
    >
      <Markdown content={str(p.text)} />
      {options.length > 0 && (
        <ol className="mt-2 flex flex-col gap-1 text-[12.5px] text-[var(--color-muted)]">
          {options.map((o, i) => (
            <li key={i}>
              {i + 1}. <span className="text-[var(--color-fg)]">{o}</span>
              {i === p.recommended && (
                <span className="ml-1.5 text-[11.5px] font-medium text-[var(--color-accent)]">Recommended</span>
              )}
            </li>
          ))}
        </ol>
      )}
    </ActivityCard>
  );
}

/** A message of a person, the current user included: avatar, name ("You"), time since, text and files. */
function PersonMessage({ ev, me }: { ev: ChannelEvent; me: string | undefined }) {
  const userId = str(ev.payload.userId);
  const name = ev.author || "A person";
  const text = str(ev.payload.text);
  const files = messageFiles(ev.payload);
  return (
    <ActivityCard
      time={ev.createdAt}
      head={
        <>
          <UserAvatar name={name} id={userId || name} size={20} />
          <span className="font-semibold text-[var(--color-fg-strong)]">{me && userId === me ? "You" : name}</span>
        </>
      }
    >
      {text && <Markdown content={text} />}
      {files.length > 0 && <MessageFiles files={files} />}
    </ActivityCard>
  );
}

/** The files of a message: images as pictures, other files as rows to download. */
function MessageFiles({ files }: { files: MessageFile[] }) {
  return (
    <ul aria-label="Files" className="mt-2 flex flex-wrap gap-1.5">
      {files.map((f) => (
        <li key={f.id}>
          <MessageFileItem file={f} />
        </li>
      ))}
    </ul>
  );
}

function MessageFileItem({ file }: { file: MessageFile }) {
  const url = fileUrl(file.id);
  const [enlarged, setEnlarged] = useState(false);
  const close = useCallback(() => setEnlarged(false), []);
  if (fileKind(file.contentType) === "image") {
    return (
      <>
        <button
          type="button"
          onClick={() => setEnlarged(true)}
          aria-label={`Enlarge ${file.name}`}
          title={file.name}
          className="block cursor-zoom-in overflow-hidden rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-panel)] focus-ring"
        >
          <img src={url} alt={file.name} loading="lazy" className="block max-h-[180px] max-w-[260px] object-contain" />
        </button>
        {enlarged && <ImageViewer src={url} alt={file.name} onClose={close} />}
      </>
    );
  }
  return (
    <a
      href={url}
      target="_blank"
      rel="noreferrer"
      download={file.name}
      className="flex items-center gap-2 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-panel)] px-3 py-2 text-[12.5px] text-[var(--color-fg)] transition-colors hover:border-[var(--color-line-strong)] focus-ring"
    >
      <FileKindIcon contentType={file.contentType} size={13} />
      <span className="max-w-[220px] truncate">{file.name}</span>
      <span className="text-[11px] text-[var(--color-faint)]">{formatSize(file.size)}</span>
      <Download size={12} className="text-[var(--color-faint)]" />
    </a>
  );
}

/** A change of the settings that the bot proposes. An owner or an admin applies it with their own role. */
function Proposal({ projectId, ev, bot }: { projectId: string; ev: ChannelEvent; bot: BotWho }) {
  const p = ev.payload;
  const status = str(p.status);
  const decide = useDecideProposal(projectId);
  const { canManageTeam } = usePermissions();
  const decider = ev.author || "A person";
  return (
    <ActivityCard
      time={ev.createdAt}
      head={
        <>
          <BotMark bot={bot} />
          <span className="font-semibold text-[var(--color-fg-strong)]">{bot.name}</span>
          <span className="text-[var(--color-faint)]">proposes a change</span>
        </>
      }
    >
      <p className="leading-relaxed text-[var(--color-fg-strong)]">
        {capitalize(str(p.summary))}
      </p>
      <p className="mt-1 font-mono text-[11px] text-[var(--color-faint)]">
        {str(p.method)} {str(p.path)}
      </p>
      <div className="mt-2.5 flex flex-wrap items-center gap-2">
        {status === "pending" ? (
          canManageTeam ? (
            <>
              <Button
                variant="primary"
                size="sm"
                disabled={decide.isPending}
                onClick={() => decide.mutate({ seq: ev.seq, apply: true })}
              >
                <Check size={14} />
                Apply
              </Button>
              <Button
                variant="secondary"
                size="sm"
                disabled={decide.isPending}
                onClick={() => decide.mutate({ seq: ev.seq, apply: false })}
              >
                <X size={14} />
                Dismiss
              </Button>
            </>
          ) : (
            <span className="text-[12px] text-[var(--color-faint)]">
              An owner or an admin of the team applies it.
            </span>
          )
        ) : (
          <span
            className={cn(
              "text-[12px]",
              status === "applied"
                ? "text-[var(--color-success-fg,var(--color-accent))]"
                : "text-[var(--color-faint)]",
            )}
          >
            {status === "applied" ? `Applied by ${decider}` : `Dismissed by ${decider}`}
          </span>
        )}
      </div>
      {decide.error && (
        <p className="mt-2 text-[12px] text-[var(--color-danger-fg)]">{decide.error.message}</p>
      )}
    </ActivityCard>
  );
}

/** The question that the bot waits on. An option answers it as a message of the person. */
function AskCard({ projectId, bot }: { projectId: string; bot: ProjectBot }) {
  const ask = bot.ask!;
  const name = bot.agentName || "The bot";
  const post = usePostChannelMessage(projectId);
  return (
    <section
      aria-label="Decision"
      className="mx-auto mb-2 max-w-[760px] rounded-[var(--radius-lg)] border border-[color-mix(in_srgb,var(--color-warm)_45%,transparent)] bg-[color-mix(in_srgb,var(--color-warm)_8%,transparent)] px-3 py-2.5"
    >
      <h3 className="text-[13px] font-semibold text-[var(--color-fg-strong)]">
        {ask.status === "escalate" ? `${name} needs your decision` : `${name} asks you`}
      </h3>
      {ask.options.length > 0 ? (
        <div className="mt-2 flex flex-wrap gap-2">
          {ask.options.map((o, i) => (
            <Button
              key={i}
              variant={i === ask.recommended ? "primary" : "secondary"}
              size="sm"
              disabled={post.isPending}
              onClick={() => post.mutate(o)}
              title={i === ask.recommended ? "Recommended" : undefined}
            >
              {o}
            </Button>
          ))}
        </div>
      ) : (
        <p className="mt-1 text-[12px] text-[var(--color-faint)]">Reply in the box below.</p>
      )}
      {post.error && <p className="mt-2 text-[12px] text-[var(--color-danger-fg)]">{post.error.message}</p>}
    </section>
  );
}

function NoBot({ project }: { project: Project | undefined }) {
  const path = useTeamPath();
  return (
    <div className="rounded-[var(--radius-lg)] border border-dashed border-[var(--color-border)] px-3.5 py-3 text-[12.5px] text-[var(--color-muted)]">
      This project has no bot.{" "}
      {project && (
        <Link
          to={path(`/projects/${project.id}/workflow`)}
          className="text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
        >
          Choose one in the settings
        </Link>
      )}
    </div>
  );
}

type PendingFile = { file: File; id?: string };

function Composer({ projectId, jobId }: { projectId: string; jobId?: string | null }) {
  const [draft, setDraft] = useState("");
  // Files of the next message. A file that is up keeps its id, so that a
  // retry after a failure sends only the rest.
  const [files, setFiles] = useState<PendingFile[]>([]);
  const [dragging, setDragging] = useState(false);
  const post = usePostChannelMessageWithFiles(projectId);
  const stop = useMutation({ mutationFn: (id: string) => api.channel.stop(projectId, id) });
  const ref = useRef<HTMLTextAreaElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [draft]);

  function attach(list: FileList | null | undefined) {
    const picked = Array.from(list ?? []);
    if (picked.length > 0) setFiles((fs) => [...fs, ...picked.map((file) => ({ file }))]);
  }

  const hasInput = draft.trim() !== "" || files.length > 0;
  const stopJobId = hasInput ? undefined : jobId;
  const canSend = hasInput && !post.isPending;

  function submit() {
    if (!canSend) return;
    post.mutate(
      {
        text: draft.trim(),
        files,
        onUploaded: (file, id) => setFiles((fs) => fs.map((f) => (f.file === file ? { ...f, id } : f))),
      },
      {
        onSuccess: () => {
          setDraft("");
          setFiles([]);
        },
      },
    );
  }

  return (
    <div className="mx-auto max-w-[760px]">
      <div
        className={cn(
          "rounded-[22px] border bg-[var(--color-panel)] px-2 py-2 shadow-[var(--shadow-sm)] focus-within:border-[var(--color-accent)]",
          dragging ? "border-[var(--color-accent)]" : "border-[var(--color-border)]",
        )}
        onPaste={(e) => {
          // Pasted text stays text; pasted files are attached.
          if (e.clipboardData.files.length === 0) return;
          e.preventDefault();
          attach(e.clipboardData.files);
        }}
        onDragOver={(e) => {
          if (!e.dataTransfer.types.includes("Files")) return;
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(e) => {
          setDragging(false);
          if (!e.dataTransfer.types.includes("Files")) return;
          e.preventDefault();
          attach(e.dataTransfer.files);
        }}
      >
        {files.length > 0 && (
          <ul aria-label="Files to send" className="mb-2 flex flex-wrap gap-1.5">
            {files.map((f, i) => (
              <li
                key={`${i}-${f.file.name}`}
                className="inline-flex max-w-full items-center gap-1.5 rounded-[var(--radius-md)] border border-[var(--color-hairline)] bg-[var(--color-bg)]/40 py-0.5 pl-2 pr-1 text-[11.5px]"
              >
                <FileKindIcon contentType={f.file.type} />
                <span className="max-w-[180px] truncate text-[var(--color-fg)]">{f.file.name}</span>
                <span className="shrink-0 text-[10.5px] text-[var(--color-faint)]">{formatSize(f.file.size)}</span>
                <button
                  type="button"
                  onClick={() => setFiles((fs) => fs.filter((x) => x !== f))}
                  disabled={post.isPending}
                  aria-label={`Remove ${f.file.name}`}
                  title="Remove"
                  className="rounded-[var(--radius-sm)] p-0.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring disabled:pointer-events-none disabled:opacity-40"
                >
                  <X size={12} />
                </button>
              </li>
            ))}
          </ul>
        )}
        <div className="flex items-end gap-2">
          <input
            ref={fileInput}
            type="file"
            multiple
            hidden
            aria-label="Files to attach"
            onChange={(e) => {
              attach(e.target.files);
              // The same file can be chosen again.
              e.target.value = "";
            }}
          />
          <button
            type="button"
            onClick={() => fileInput.current?.click()}
            disabled={post.isPending}
            title="Attach files, or paste or drop them here"
            aria-label="Attach files"
            className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-[var(--color-elevated)] text-[var(--color-fg)] transition-colors hover:brightness-95 focus-ring disabled:pointer-events-none disabled:opacity-40"
          >
            <Plus size={16} />
          </button>
          <textarea
            ref={ref}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                submit();
              }
            }}
            rows={1}
            aria-label="Message the bot"
            placeholder="Write to the bot…"
            className="max-h-[min(160px,20dvh)] min-h-[24px] flex-1 resize-none self-center bg-transparent px-1 text-[13px] leading-relaxed text-[var(--color-fg)] placeholder:text-[var(--color-faint)] outline-none"
          />
          <button
            onClick={() => stopJobId ? stop.mutate(stopJobId) : submit()}
            disabled={stopJobId ? stop.isPending : !canSend}
            title={stopJobId ? "Stop turn" : "Send"}
            aria-label={stopJobId ? "Stop turn" : "Send"}
            className={cn(
              "flex h-8 w-8 shrink-0 items-center justify-center rounded-full text-white transition-[filter,opacity] focus-ring",
              "bg-gradient-to-b from-[var(--color-accent-hover)] to-[var(--color-accent)] hover:brightness-110",
              "disabled:pointer-events-none disabled:opacity-40",
            )}
          >
            {stopJobId ? <Square size={14} fill="currentColor" /> : <ArrowUp size={16} />}
          </button>
        </div>
      </div>
      {post.isPending && files.some((f) => !f.id) && (
        <p className="mt-1.5 text-[12px] text-[var(--color-faint)]">Uploading files…</p>
      )}
      {stop.error && <p role="alert">{stop.error.message}</p>}
      {post.error && <p className="mt-1.5 text-[12px] text-[var(--color-danger-fg)]">{post.error.message}</p>}
    </div>
  );
}
