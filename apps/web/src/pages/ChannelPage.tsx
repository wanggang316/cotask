import { useEffect, useRef, useState } from "react";
import { Link, useParams } from "react-router-dom";
import {
  ArrowUp,
  Bot,
  Check,
  ChevronLeft,
  CircleAlert,
  Clock,
  Lightbulb,
  Pause,
  Wrench,
  X,
} from "lucide-react";
import type { ChannelEvent, Project, ProjectBot } from "@cotask/core";
import { useAuth } from "@/auth/AuthContext";
import { UserAvatar } from "@/components/Avatar";
import { Markdown } from "@/components/chat/Markdown";
import { Button } from "@/components/ui/Button";
import { roleColor } from "@/components/room/roles";
import { useProjects } from "@/hooks/queries";
import { usePermissions } from "@/hooks/teamQueries";
import {
  useChannel,
  useChannelStream,
  useDecideProposal,
  usePostChannelMessage,
  useProjectBot,
} from "@/hooks/botQueries";
import { cn } from "@/lib/cn";
import { formatTime } from "@/lib/format";
import { useTeamPath } from "@/team/TeamScope";

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

const BOT_COLOR = roleColor("bot");

/**
 * The channel of a project (ADR 0015): the people of the team talk to the bot
 * of the project, see what it did and what woke it, and apply or dismiss the
 * changes of the settings that it proposes.
 */
export function ChannelPage() {
  const path = useTeamPath();
  const { projectId = "" } = useParams();
  const projects = useProjects();
  const project = (projects.data ?? []).find((p) => p.id === projectId);
  const bot = useProjectBot(projectId);
  const channel = useChannel(projectId);
  useChannelStream(projectId);

  return (
    <div className="flex h-full min-h-0 flex-col">
      <header className="flex shrink-0 items-center gap-3 border-b border-[var(--color-hairline)] px-4 py-2.5">
        <Link
          to={path("/")}
          className="flex h-7 w-7 items-center justify-center rounded-[var(--radius-md)] text-[var(--color-muted)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
          aria-label="Back to the issues"
        >
          <ChevronLeft size={16} />
        </Link>
        <div className="min-w-0">
          <h1 className="truncate text-[14px] font-semibold text-[var(--color-fg-strong)]">
            {project ? `${project.name} · Channel` : "Channel"}
          </h1>
          <BotStatus bot={bot.data} />
        </div>
        <Link
          to={path(`/projects/${projectId}/workflow`)}
          className="ml-auto text-[12px] text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
        >
          Settings
        </Link>
      </header>

      <Timeline
        projectId={projectId}
        events={channel.data ?? []}
        loading={channel.isLoading}
        bot={bot.data}
      />

      <div className="shrink-0 px-4 pb-4">
        {bot.data?.ask && <AskCard projectId={projectId} bot={bot.data} />}
        {bot.data && !bot.data.agentId ? <NoBot project={project} /> : <Composer projectId={projectId} />}
      </div>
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
  const count = events.length;
  useEffect(() => {
    endRef.current?.scrollIntoView({ block: "end" });
  }, [count]);
  const me = useAuth().user?.id;

  return (
    <div role="log" aria-label="Channel" className="min-h-0 flex-1 overflow-y-auto px-4 py-4">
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
                <Event projectId={projectId} ev={ev} me={me} botName={bot?.agentName || "Bot"} />
              </li>
            ))}
          </ol>
        )}
        <div ref={endRef} />
      </div>
    </div>
  );
}

function Event({
  projectId,
  ev,
  me,
  botName,
}: {
  projectId: string;
  ev: ChannelEvent;
  me: string | undefined;
  botName: string;
}) {
  const p = ev.payload;
  switch (ev.type) {
    case "message":
      if (str(p.by) === "bot") return <BotMessage ev={ev} name={botName} />;
      if (str(p.userId) === me) return <MyMessage ev={ev} />;
      return <PersonMessage ev={ev} />;
    case "notice":
      return (
        <Line icon={<CircleAlert size={13} />} time={ev.createdAt}>
          {str(p.text)}
        </Line>
      );
    case "schedule":
      return (
        <Line icon={<Clock size={13} />} time={ev.createdAt}>
          Schedule: {str(p.text)}
        </Line>
      );
    case "action":
      return (
        <Line icon={<Wrench size={13} />} time={ev.createdAt}>
          <span style={{ color: BOT_COLOR }}>{botName}</span> {str(p.text)}
        </Line>
      );
    case "quiet":
      return (
        <Line icon={<Check size={13} />} time={ev.createdAt}>
          <span style={{ color: BOT_COLOR }}>{botName}</span> had nothing to do
          {str(p.text) ? `: ${str(p.text)}` : "."}
        </Line>
      );
    case "turn_started":
      return (
        <Line icon={<Bot size={13} />} time={ev.createdAt}>
          {botName} started a turn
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
      return <Proposal projectId={projectId} ev={ev} botName={botName} />;
    default:
      return null;
  }
}

function BotMessage({ ev, name }: { ev: ChannelEvent; name: string }) {
  const p = ev.payload;
  const status = str(p.status);
  const ask = status === "escalate" ? "Needs your decision" : status === "waiting" ? "Asks you" : "";
  const options = Array.isArray(p.options) ? p.options.filter((o): o is string => typeof o === "string") : [];
  return (
    <div className="flex justify-start">
      <div className="max-w-[88%]">
        <div className="mb-1 flex items-center gap-1.5 pl-1 text-[11px]">
          <span className="h-1.5 w-1.5 rounded-full" style={{ backgroundColor: BOT_COLOR }} />
          <span className="font-medium text-[var(--color-fg)]">{name}</span>
          <span className="text-[var(--color-faint)]">Bot</span>
          {ask && <span className="font-medium text-[var(--color-warm)]">{ask}</span>}
        </div>
        <div className="rounded-[var(--radius-lg)] rounded-tl-[4px] border border-[var(--color-border)] bg-[var(--color-panel)] px-3.5 py-2.5 [overflow-wrap:anywhere]">
          <Markdown content={str(p.text)} />
          {options.length > 0 && (
            <ol className="mt-2 flex flex-col gap-1 text-[12.5px] text-[var(--color-muted)]">
              {options.map((o, i) => (
                <li key={i}>
                  {i + 1}. {o}
                  {i === p.recommended && (
                    <span className="ml-1.5 text-[var(--color-accent)]">recommended</span>
                  )}
                </li>
              ))}
            </ol>
          )}
        </div>
        <div className="mt-1 pl-1 text-[10.5px] text-[var(--color-faint)]">{formatTime(ev.createdAt)}</div>
      </div>
    </div>
  );
}

function MyMessage({ ev }: { ev: ChannelEvent }) {
  return (
    <div className="flex justify-end">
      <div className="max-w-[82%]">
        <div className="rounded-[var(--radius-lg)] rounded-tr-[4px] bg-[color-mix(in_srgb,var(--color-accent)_18%,var(--color-elevated))] px-3.5 py-2.5 text-[13px] leading-relaxed text-[var(--color-fg-strong)] [overflow-wrap:anywhere]">
          <span className="whitespace-pre-wrap">{str(ev.payload.text)}</span>
        </div>
        <div className="mt-1 pr-1 text-right text-[10.5px] text-[var(--color-faint)]">
          {formatTime(ev.createdAt)}
        </div>
      </div>
    </div>
  );
}

function PersonMessage({ ev }: { ev: ChannelEvent }) {
  const name = ev.author || "A person";
  return (
    <div className="flex justify-start">
      <div className="max-w-[82%]">
        <div className="mb-1 flex items-center gap-1.5 pl-1 text-[11px]">
          <UserAvatar name={name} id={str(ev.payload.userId) || name} size={16} />
          <span className="font-medium text-[var(--color-fg)]">{name}</span>
        </div>
        <div className="rounded-[var(--radius-lg)] rounded-tl-[4px] bg-[var(--color-elevated)] px-3.5 py-2.5 text-[13px] leading-relaxed text-[var(--color-fg-strong)] [overflow-wrap:anywhere]">
          <span className="whitespace-pre-wrap">{str(ev.payload.text)}</span>
        </div>
        <div className="mt-1 pl-1 text-[10.5px] text-[var(--color-faint)]">{formatTime(ev.createdAt)}</div>
      </div>
    </div>
  );
}

/** A change of the settings that the bot proposes. An owner or an admin applies it with their own role. */
function Proposal({ projectId, ev, botName }: { projectId: string; ev: ChannelEvent; botName: string }) {
  const p = ev.payload;
  const status = str(p.status);
  const decide = useDecideProposal(projectId);
  const { canManageTeam } = usePermissions();
  const decider = ev.author || "A person";
  return (
    <div className="rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-panel)] px-3.5 py-3">
      <div className="mb-1.5 flex items-center gap-1.5 text-[11px]">
        <Lightbulb size={13} className="text-[var(--color-warm)]" />
        <span className="font-medium text-[var(--color-fg)]">{botName} proposes a change</span>
        <span className="ml-auto text-[10.5px] text-[var(--color-faint)]">{formatTime(ev.createdAt)}</span>
      </div>
      <p className="text-[13px] leading-relaxed text-[var(--color-fg-strong)] [overflow-wrap:anywhere]">
        {capitalize(str(p.summary))}
      </p>
      <p className="mt-1 font-mono text-[11px] text-[var(--color-faint)] [overflow-wrap:anywhere]">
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
    </div>
  );
}

/** The question that the bot waits on. An option answers it as a message of the person. */
function AskCard({ projectId, bot }: { projectId: string; bot: ProjectBot }) {
  const ask = bot.ask!;
  const post = usePostChannelMessage(projectId);
  return (
    <div className="mx-auto mb-2 max-w-[760px] rounded-[var(--radius-lg)] border border-[color-mix(in_srgb,var(--color-warm)_45%,transparent)] bg-[var(--color-panel)] px-3.5 py-2.5">
      <p className="text-[11px] font-semibold uppercase tracking-[0.06em] text-[var(--color-warm)]">
        {ask.status === "escalate" ? "The bot needs your decision" : "The bot asks you"}
      </p>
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
    </div>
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

function Composer({ projectId }: { projectId: string }) {
  const [draft, setDraft] = useState("");
  const post = usePostChannelMessage(projectId);
  const ref = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [draft]);

  function submit() {
    const text = draft.trim();
    if (!text || post.isPending) return;
    post.mutate(text, { onSuccess: () => setDraft("") });
  }

  return (
    <div className="mx-auto max-w-[760px]">
      <div className="flex items-end gap-2 rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-panel)] px-3 py-2 focus-within:border-[var(--color-accent)]">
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
          className="max-h-[min(160px,20dvh)] min-h-[24px] flex-1 resize-none bg-transparent text-[13px] leading-relaxed text-[var(--color-fg)] placeholder:text-[var(--color-faint)] outline-none"
        />
        <button
          onClick={submit}
          disabled={!draft.trim() || post.isPending}
          title="Send"
          aria-label="Send"
          className={cn(
            "flex h-7 w-7 shrink-0 items-center justify-center rounded-[var(--radius-md)] text-white transition-[filter,opacity] focus-ring",
            "bg-gradient-to-b from-[var(--color-accent-hover)] to-[var(--color-accent)] hover:brightness-110",
            "disabled:pointer-events-none disabled:opacity-40",
          )}
        >
          <ArrowUp size={16} />
        </button>
      </div>
      {post.error && <p className="mt-1.5 text-[12px] text-[var(--color-danger-fg)]">{post.error.message}</p>}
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
        <span className="ml-auto shrink-0 pl-2 text-[10.5px] text-[var(--color-faint)]">
          {formatTime(time)}
        </span>
      )}
    </div>
  );
}
