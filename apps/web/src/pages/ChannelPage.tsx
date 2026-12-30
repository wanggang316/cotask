import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { useMutation } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { Link, useParams } from "react-router-dom";
import {
  Archive,
  ArrowUp,
  Square,
  Bell,
  BookOpen,
  Check,
  ChevronDown,
  ChevronRight,
  CircleAlert,
  Eraser,
  Lightbulb,
  Mail,
  MessageSquare,
  RotateCcw,
  Settings,
  Clock,
  Download,
  History,
  Plus,
  Pause,
  Terminal,
  X,
} from "lucide-react";
import {
  structuredQuestionSchema,
  type BotOutputLine,
  type ChannelEvent,
  type ChannelOutbox,
  type OutboxItem,
  type Project,
  type ProjectBot,
  type StructuredQuestion,
} from "@cotask/core";
import { PendingMessage } from "@/components/chat/PendingMessage";
import { useChannelOutbox } from "@/hooks/useChannelOutbox";
import { useAuth } from "@/auth/AuthContext";
import { Markdown } from "@/components/chat/Markdown";
import { Button } from "@/components/ui/Button";
import { ActivityCard, AgentMark, Line, Quote, Strong } from "@/components/room/RoomTimeline";
import { ChoiceCard, StructuredAskCard } from "@/components/chat/ChoiceCard";
import { ConversationTime, MyBubble, PersonBubble, WorkingLine, showsTime } from "@/components/chat/Conversation";
import { FileKindIcon, fileKind, fileUrl, formatSize } from "@/components/room/RoomFiles";
import { ImageViewer } from "@/components/ui/ImageViewer";
import { useProjects, useTasks } from "@/hooks/queries";
import { usePermissions } from "@/hooks/teamQueries";
import { useChooseChannelRoute, useWatchOwnerWork } from "@/hooks/useChannelRoutes";
import {
  ChannelPartList,
  OwnerWorkBadge,
  ReplyControl,
  ReplyPreviewBanner,
  ReplyQuote,
  replyPreviewText,
  resolveOwnerWork,
  resolveReplyPart,
  type ChannelReplyTarget,
  type ChannelRouteMutation,
} from "@/components/channel/ChannelRouting";
import {
  useAcceptBotSuggestion,
  useAnswerBotAsk,
  useBotChats,
  useBotOutput,
  useBotSuggestions,
  useChannel,
  useChannelStream,
  useCloseBotChat,
  useCreateBotChat,
  useDecideProposal,
  useDismissBotSuggestion,
  useForgetBotWork,
  useNewBotChat,
  useOpenBotChat,
  usePostChannelMessage,
  useProjectBot,
  useSnoozeBotSuggestion,
} from "@/hooks/botQueries";
import { cn } from "@/lib/cn";
import { useTeamPath } from "@/team/TeamScope";
import { useFilterStore } from "@/store/useFilterStore";
import { ProjectTile } from "@/components/ProjectIcon";
import { Toolbar } from "@/components/Toolbar";
import { RoomPanel } from "@/components/room/RoomPanel";
import { ProjectSettingsModal } from "@/components/project/ProjectSettingsModal";
import { BotProfileModal } from "@/components/project/BotProfileModal";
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
  const [chatId, setChatId] = useState<string | null>(null);
  const [replyTarget, setReplyTarget] = useState<ChannelReplyTarget | null>(null);
  const [replyFocusTick, setReplyFocusTick] = useState(0);
  const [creatingChat, setCreatingChat] = useState(false);
  const [newChatTitle, setNewChatTitle] = useState("");
  const [showArchivedChats, setShowArchivedChats] = useState(false);
  const bot = useProjectBot(projectId, chatId);
  const channel = useChannel(projectId, chatId);
  const projectTasks = useTasks(projectId ? { projectId } : {});
  const chooseRoute = useChooseChannelRoute(projectId);
  const chats = useBotChats(projectId, true);
  const createChat = useCreateBotChat(projectId);
  const closeChat = useCloseBotChat(projectId);
  const openChat = useOpenBotChat(projectId);
  const newChatSession = useNewBotChat(projectId);
  const forgetWork = useForgetBotWork(projectId);
  const suggestions = useBotSuggestions(projectId, "open");
  const acceptSuggestion = useAcceptBotSuggestion(projectId);
  const dismissSuggestion = useDismissBotSuggestion(projectId);
  const snoozeSuggestion = useSnoozeBotSuggestion(projectId);
  const [suggestionsOpen, setSuggestionsOpen] = useState(true);
  useChannelStream(projectId, chatId);
  useWatchOwnerWork(projectId, chatId, channel.data, bot.data);
  const outbox = useChannelOutbox(projectId, channel.data, chatId);
  const setScope = useFilterStore((s) => s.setScope);
  const view = useFilterStore((s) => s.view);
  const roomTaskId = useUIStore((s) => s.roomTaskId);
  const openRoom = useUIStore((s) => s.openRoom);
  const closeRoom = useUIStore((s) => s.closeRoom);
  const taskIdByIdentifier = useMemo(
    () => new Map((projectTasks.data ?? []).map((t) => [t.identifier, t.id])),
    [projectTasks.data],
  );
  const handleReply = useCallback((target: ChannelReplyTarget) => {
    setReplyTarget(target);
    setReplyFocusTick((n) => n + 1);
  }, []);
  const clearReply = useCallback(() => setReplyTarget(null), []);
  // A small screen shows one pane at a time; a wide one shows the bot on
  // the left and the issues or the schedules on the right.
  const [pane, setPane] = useState<ProjectPane>("bot");
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [profileOpen, setProfileOpen] = useState(false);
  const [showActivityLog, setShowActivityLog] = useState(false);

  // The issues on the right are those of this project.
  useEffect(() => {
    if (projectId) setScope({ kind: "project", id: projectId });
    setChatId(null);
    setReplyTarget(null);
    setCreatingChat(false);
    setNewChatTitle("");
    setShowArchivedChats(false);
  }, [projectId, setScope]);

  // Quoted replies belong to Home Channel; clear reply state when switching chats.
  useEffect(() => {
    setReplyTarget(null);
  }, [chatId]);

  const openChats = (chats.data ?? []).filter((c) => c.status === "open");
  const closedChats = (chats.data ?? []).filter((c) => c.status === "closed");
  const openSuggestions = suggestions.data ?? [];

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
          <div className="ml-auto flex shrink-0 items-center gap-1">
            <button
              type="button"
              onClick={() => setShowActivityLog((v) => !v)}
              aria-pressed={showActivityLog}
              title={showActivityLog ? "Hide quiet turns and activity log" : "Show quiet turns and activity log"}
              aria-label="Toggle activity log"
              className={cn(
                "flex h-8 w-8 shrink-0 items-center justify-center rounded-[var(--radius-md)] focus-ring",
                showActivityLog
                  ? "bg-[var(--color-elevated)] text-[var(--color-fg-strong)]"
                  : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)]",
              )}
            >
              <History size={16} />
            </button>
            <button
              type="button"
              onClick={() => setProfileOpen(true)}
              disabled={!project}
              title="Bot charter & memory"
              aria-label="Bot charter and memory"
              className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[var(--radius-md)] text-[var(--color-muted)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring disabled:opacity-50"
            >
              <BookOpen size={16} />
            </button>
            <button
              type="button"
              onClick={() => setSettingsOpen(true)}
              disabled={!project}
              title="Project settings"
              aria-label="Project settings"
              className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[var(--radius-md)] text-[var(--color-muted)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring disabled:opacity-50"
            >
              <Settings size={17} />
            </button>
          </div>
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
          <div
            aria-label="Bot chats"
            className="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-[var(--color-hairline)] bg-[var(--color-bg)]/30 px-4 py-1.5 text-[12px]"
          >
            <button
              type="button"
              onClick={() => setChatId(null)}
              className={cn(
                "inline-flex h-6 items-center gap-1 rounded-[var(--radius-sm)] px-2 font-medium transition-colors focus-ring",
                chatId === null
                  ? "bg-[var(--color-elevated)] text-[var(--color-fg-strong)] shadow-sm"
                  : "text-[var(--color-muted)] hover:text-[var(--color-fg)]",
              )}
            >
              <MessageSquare size={12} />
              Home
            </button>
            {openChats.map((c) => {
              const active = chatId === c.id;
              return (
                <span
                  key={c.id}
                  className={cn(
                    "inline-flex h-6 items-center gap-1 rounded-[var(--radius-sm)] pl-2 pr-1 font-medium transition-colors",
                    active
                      ? "bg-[var(--color-elevated)] text-[var(--color-fg-strong)] shadow-sm"
                      : "text-[var(--color-muted)] hover:text-[var(--color-fg)]",
                  )}
                >
                  <button
                    type="button"
                    onClick={() => setChatId(c.id)}
                    className="max-w-[140px] truncate focus-ring"
                  >
                    {c.title}
                  </button>
                  <button
                    type="button"
                    aria-label={`Close topic ${c.title}`}
                    title="Close topic"
                    disabled={closeChat.isPending}
                    onClick={() => {
                      closeChat.mutate(c.id, {
                        onSuccess: () => {
                          if (chatId === c.id) setChatId(null);
                        },
                      });
                    }}
                    className="rounded p-0.5 text-[var(--color-faint)] hover:bg-[var(--color-border)] hover:text-[var(--color-fg)] focus-ring"
                  >
                    <X size={11} />
                  </button>
                </span>
              );
            })}
            {creatingChat ? (
              <form
                className="inline-flex items-center gap-1"
                onSubmit={(e) => {
                  e.preventDefault();
                  const title = newChatTitle.trim();
                  if (!title || createChat.isPending) return;
                  createChat.mutate(title, {
                    onSuccess: (created) => {
                      setChatId(created.id);
                      setCreatingChat(false);
                      setNewChatTitle("");
                    },
                  });
                }}
              >
                <input
                  type="text"
                  value={newChatTitle}
                  onChange={(e) => setNewChatTitle(e.target.value)}
                  placeholder="Topic title…"
                  aria-label="New topic title"
                  autoFocus
                  className="h-6 w-36 rounded-[var(--radius-sm)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[12px] text-[var(--color-fg)] focus-ring"
                />
                <Button type="submit" size="sm" variant="primary" disabled={!newChatTitle.trim() || createChat.isPending}>
                  Create
                </Button>
                <button
                  type="button"
                  onClick={() => {
                    setCreatingChat(false);
                    setNewChatTitle("");
                  }}
                  aria-label="Cancel new topic"
                  className="rounded p-1 text-[var(--color-faint)] hover:text-[var(--color-fg)]"
                >
                  <X size={12} />
                </button>
              </form>
            ) : (
              <button
                type="button"
                onClick={() => setCreatingChat(true)}
                className="inline-flex h-6 items-center gap-1 rounded-[var(--radius-sm)] px-2 text-[var(--color-muted)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
              >
                <Plus size={12} />
                New topic
              </button>
            )}

            <div className="ml-auto flex items-center gap-1">
              {closedChats.length > 0 && (
                <button
                  type="button"
                  onClick={() => setShowArchivedChats((v) => !v)}
                  className={cn(
                    "inline-flex h-6 items-center gap-1 rounded-[var(--radius-sm)] px-2 text-[11.5px] focus-ring",
                    showArchivedChats
                      ? "bg-[var(--color-elevated)] text-[var(--color-fg-strong)]"
                      : "text-[var(--color-faint)] hover:text-[var(--color-fg)]",
                  )}
                >
                  <Archive size={11} />
                  Archived ({closedChats.length})
                </button>
              )}
              <button
                type="button"
                disabled={newChatSession.isPending}
                onClick={() => newChatSession.mutate(chatId)}
                title="Start a fresh bot session while keeping history, charter, and memory"
                className="inline-flex h-6 items-center gap-1 rounded-[var(--radius-sm)] px-2 text-[11.5px] text-[var(--color-faint)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring disabled:opacity-40"
              >
                <RotateCcw size={11} />
                Fresh session
              </button>
              <button
                type="button"
                disabled={forgetWork.isPending}
                onClick={() => forgetWork.mutate(chatId)}
                title="Forget active continuation pointers for this chat"
                className="inline-flex h-6 items-center gap-1 rounded-[var(--radius-sm)] px-2 text-[11.5px] text-[var(--color-faint)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring disabled:opacity-40"
              >
                <Eraser size={11} />
                Forget work
              </button>
            </div>
          </div>

          {showArchivedChats && closedChats.length > 0 && (
            <div className="flex shrink-0 flex-wrap items-center gap-1.5 border-b border-[var(--color-hairline)] bg-[var(--color-panel)] px-4 py-1.5 text-[11.5px]">
              <span className="text-[var(--color-faint)]">Archived topics:</span>
              {closedChats.map((c) => (
                <button
                  key={c.id}
                  type="button"
                  disabled={openChat.isPending}
                  onClick={() => {
                    openChat.mutate(c.id, {
                      onSuccess: () => {
                        setChatId(c.id);
                        setShowArchivedChats(false);
                      },
                    });
                  }}
                  className="inline-flex items-center gap-1 rounded-full border border-[var(--color-border)] px-2 py-0.5 text-[var(--color-muted)] hover:border-[var(--color-accent)] hover:text-[var(--color-fg)] focus-ring"
                >
                  {c.title} · Reopen
                </button>
              ))}
            </div>
          )}

          {openSuggestions.length > 0 && (
            <section
              aria-label="Suggestions"
              className="shrink-0 border-b border-[var(--color-hairline)] bg-[var(--color-panel)]/70 px-4 py-2 text-[12px]"
            >
              <button
                type="button"
                aria-expanded={suggestionsOpen}
                onClick={() => setSuggestionsOpen((v) => !v)}
                className="flex w-full items-center gap-1.5 text-left font-medium text-[var(--color-fg-strong)] focus-ring"
              >
                {suggestionsOpen ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
                <Lightbulb size={13} className="text-[var(--color-warm)]" />
                <span>Suggestions ({openSuggestions.length})</span>
              </button>
              {suggestionsOpen && (
                <ul className="mt-2 flex flex-col gap-2">
                  {openSuggestions.map((s) => (
                    <li
                      key={s.id}
                      className="flex flex-wrap items-start justify-between gap-2 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2"
                    >
                      <div className="min-w-0 flex-1">
                        <p className="font-medium text-[var(--color-fg-strong)]">{s.title}</p>
                        {s.rationale && (
                          <p className="mt-0.5 text-[11.5px] text-[var(--color-muted)]">{s.rationale}</p>
                        )}
                      </div>
                      <div className="flex shrink-0 items-center gap-1.5">
                        <Button
                          size="sm"
                          variant="primary"
                          disabled={acceptSuggestion.isPending}
                          onClick={() => acceptSuggestion.mutate(s.id)}
                        >
                          Create issue
                        </Button>
                        <Button
                          size="sm"
                          variant="secondary"
                          disabled={snoozeSuggestion.isPending}
                          onClick={() => snoozeSuggestion.mutate({ suggestionId: s.id, days: 7 })}
                        >
                          Snooze
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={dismissSuggestion.isPending}
                          onClick={() => dismissSuggestion.mutate(s.id)}
                        >
                          Dismiss
                        </Button>
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </section>
          )}

          <Timeline
            projectId={projectId}
            chatId={chatId}
            events={channel.data ?? []}
            loading={channel.isLoading}
            bot={bot.data}
            outbox={outbox.box}
            pending={outbox.items}
            showActivityLog={showActivityLog}
            taskIdByIdentifier={taskIdByIdentifier}
            onOpenRoom={openRoom}
            chooseRoute={chooseRoute}
            onReply={handleReply}
          />

          <div className="shrink-0 px-4 pb-4">
            {bot.data && !bot.data.agentId && !replyTarget ? (
              <NoBot project={project} />
            ) : (
              <Composer
                outbox={outbox.box}
                sending={outbox.items.some((i) => i.status === "sending")}
                jobId={bot.data?.working ? bot.data.jobId : undefined}
                projectId={projectId}
                chatId={chatId}
                replyTarget={replyTarget}
                replyFocusTick={replyFocusTick}
                onClearReply={clearReply}
              />
            )}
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
      {profileOpen && project && (
        <BotProfileModal projectId={project.id} onClose={() => setProfileOpen(false)} />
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
  chatId,
  events,
  loading,
  bot,
  outbox,
  pending,
  showActivityLog,
  taskIdByIdentifier,
  onOpenRoom,
  chooseRoute,
  onReply,
}: {
  projectId: string;
  chatId: string | null;
  events: ChannelEvent[];
  loading: boolean;
  bot: ProjectBot | undefined;
  outbox: ChannelOutbox | null;
  pending: readonly OutboxItem[];
  showActivityLog: boolean;
  taskIdByIdentifier: ReadonlyMap<string, string>;
  onOpenRoom: (taskId: string) => void;
  chooseRoute: ChannelRouteMutation;
  onReply: (target: ChannelReplyTarget) => void;
}) {
  const endRef = useRef<HTMLDivElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const visibleEvents = showActivityLog
    ? events
    : events.filter((ev) => ev.type !== "quiet" && ev.type !== "turn_started");
  const count = visibleEvents.length;
  const replied = turnReplied(events);
  const working = !!bot?.working && !replied;
  const output = useBotOutput(projectId, working, chatId);
  const lines = working && output.data && output.data.jobId === bot?.jobId ? output.data.lines : [];
  const outputSize = lines.reduce((n, l) => n + l.text.length, 0);
  useEffect(() => {
    endRef.current?.scrollIntoView({ block: "end" });
  }, [count, working, outputSize, pending.length]);
  const me = useAuth().user?.id;
  const who: BotWho = { name: bot?.agentName || "Bot", provider: bot?.agentProvider };
  const lastBotMessage = [...visibleEvents].reverse().find((e) => e.type === "message" && str(e.payload.by) === "bot")?.seq;

  return (
    <div ref={scrollRef} role="log" aria-label="Channel" className="min-h-0 flex-1 overflow-y-auto px-4 py-4">
      <div className="mx-auto flex max-w-[760px] flex-col">
        {loading ? (
          <div className="text-[12.5px] text-[var(--color-faint)]">Loading the channel…</div>
        ) : count === 0 && pending.length === 0 ? (
          <div className="text-[12.5px] leading-relaxed text-[var(--color-faint)]">
            Nothing happened in this channel yet. Ask the bot to plan the work, create issues, or report on
            the project.
          </div>
        ) : (
          <ol className="flex flex-col gap-4">
            {visibleEvents.map((ev, i) => (
              <li key={ev.seq} className="flex flex-col gap-4">
                {ev.type === "message" && showsTime(ev.createdAt, visibleEvents[i - 1]?.createdAt) && (
                  <ConversationTime time={ev.createdAt} />
                )}
                <Event
                  projectId={projectId}
                  chatId={chatId}
                  ev={ev}
                  me={me}
                  bot={who}
                  botData={bot}
                  activeAskQuestions={ev.seq === lastBotMessage ? (bot?.ask?.questions ?? []) : []}
                  events={visibleEvents}
                  open={!!bot?.ask && ev.seq === lastBotMessage}
                  taskIdByIdentifier={taskIdByIdentifier}
                  onOpenRoom={onOpenRoom}
                  chooseRoute={chooseRoute}
                  onReply={onReply}
                />
              </li>
            ))}
          </ol>
        )}
        {!loading && pending.length > 0 && (
          <ol aria-label="Unsent messages" className={cn("flex flex-col gap-4", count > 0 && "mt-4")}>
            {pending.map((item) => (
              <li key={item.id}>
                <PendingMessage item={item} outbox={outbox} />
              </li>
            ))}
          </ol>
        )}
        {working && !loading && (
          <div className="mt-3">
            <WorkingSteps bot={who} lines={lines} />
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
 * The answer to come while the bot works: the text that it writes and a
 * quiet line for each of its steps, as they come, then a line that it works.
 * The final reply replaces it; the history does not keep it.
 */
function WorkingSteps({ bot, lines }: { bot: BotWho; lines: BotOutputLine[] }) {
  return (
    <div
      role="status"
      aria-label={`${bot.name} is working`}
      className="flex flex-col gap-2.5 text-[13px] [overflow-wrap:anywhere]"
    >
      {lines.map((l) =>
        l.kind === "step" ? (
          <div key={l.seq} className="flex items-center gap-2 text-[12.5px] text-[var(--color-muted)]">
            <span className="flex w-[18px] shrink-0 justify-center text-[var(--color-faint)]">
              <Terminal size={13} />
            </span>
            <span className="min-w-0 truncate">{l.text}</span>
          </div>
        ) : (
          <Markdown key={l.seq} content={l.text} />
        ),
      )}
      <WorkingLine text={`${bot.name} is working…`} />
    </div>
  );
}

/**
 * One row of the channel, in the two kinds of rows of the activity of an
 * issue: a line for what happened (a turn, an action of the bot, a notice,
 * a schedule), a card for what someone wrote (a message, a proposal).
 */
function Event({
  projectId,
  chatId,
  ev,
  me,
  bot,
  botData,
  activeAskQuestions,
  events,
  open,
  taskIdByIdentifier,
  onOpenRoom,
  chooseRoute,
  onReply,
}: {
  projectId: string;
  chatId: string | null;
  ev: ChannelEvent;
  me: string | undefined;
  bot: BotWho;
  botData: ProjectBot | undefined;
  activeAskQuestions: StructuredQuestion[];
  events: ChannelEvent[];
  /** Whether the bot still waits on this message, a question. */
  open: boolean;
  taskIdByIdentifier: ReadonlyMap<string, string>;
  onOpenRoom: (taskId: string) => void;
  chooseRoute: ChannelRouteMutation;
  onReply: (target: ChannelReplyTarget) => void;
}) {
  const p = ev.payload;
  const canReply = !chatId;
  switch (ev.type) {
    case "message":
      if (str(p.by) === "bot") {
        return (
          <BotMessage
            projectId={projectId}
            chatId={chatId}
            ev={ev}
            bot={bot}
            activeAskQuestions={activeAskQuestions}
            events={events}
            open={open}
          />
        );
      }
      if (str(p.by) === "owner") {
        const identifier = str(p.identifier);
        const label = `Owner · ${identifier}`;
        const quote = str(p.quote);
        const taskId = identifier ? taskIdByIdentifier.get(identifier) : undefined;
        return (
          <div className="flex flex-col gap-1.5">
            <article aria-label={label} className="space-y-2 text-[13px] [overflow-wrap:anywhere]">
              <h3 className="text-[12px] font-semibold text-[var(--color-fg-strong)]">
                Owner ·{" "}
                {taskId && identifier ? (
                  <button
                    type="button"
                    onClick={() => onOpenRoom(taskId)}
                    className="font-mono text-[var(--color-accent)] hover:underline focus-ring"
                  >
                    {identifier}
                  </button>
                ) : (
                  identifier
                )}
              </h3>
              {quote && <ReplyQuote text={quote} />}
              <Markdown content={str(p.text)} />
              {canReply && (
                <div>
                  <ReplyControl event={ev} onReply={onReply} />
                </div>
              )}
            </article>
            <ChannelPartList
              event={ev}
              isMine={false}
              bot={botData}
              taskIdByIdentifier={taskIdByIdentifier}
              onOpenRoom={onOpenRoom}
              chooseRoute={chooseRoute}
              canReply={canReply}
              onReply={onReply}
            />
          </div>
        );
      }
      return (
        <div className="flex flex-col">
          <PersonMessage ev={ev} me={me} canReply={canReply} onReply={onReply} />
          <ChannelPartList
            event={ev}
            isMine={!!me && str(p.userId) === me}
            bot={botData}
            taskIdByIdentifier={taskIdByIdentifier}
            onOpenRoom={onOpenRoom}
            chooseRoute={chooseRoute}
            canReply={canReply}
            onReply={onReply}
          />
        </div>
      );
    case "notice":
      if (str(p.mailId) || str(p.mailKind)) {
        const kind = str(p.mailKind) || "mail";
        const subject = str(p.subject);
        return (
          <ActivityCard
            time={ev.createdAt}
            head={
              <>
                <Mail size={13} className="text-[var(--color-accent)]" />
                <span className="font-semibold text-[var(--color-fg-strong)]">
                  Cross-agent {kind}
                </span>
                {subject && <span className="text-[var(--color-muted)]">· {subject}</span>}
              </>
            }
          >
            <p className="whitespace-pre-wrap text-[12.5px] text-[var(--color-fg)]">{str(p.text)}</p>
          </ActivityCard>
        );
      }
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
      return (
        <ActionLine
          ev={ev}
          bot={bot}
          botData={botData}
          taskIdByIdentifier={taskIdByIdentifier}
          onOpenRoom={onOpenRoom}
        />
      );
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
    case "fresh_session":
      return (
        <div className="flex items-center gap-3 py-1 text-[11px] text-[var(--color-faint)]">
          <div className="h-px flex-1 bg-[var(--color-hairline)]" />
          <span>{str(p.text) || "Fresh session"}</span>
          <div className="h-px flex-1 bg-[var(--color-hairline)]" />
        </div>
      );
    case "external_escalation":
      return (
        <ActivityCard
          time={ev.createdAt}
          head={
            <>
              <CircleAlert size={13} className="text-[var(--color-warm)]" />
              <span className="font-semibold text-[var(--color-fg-strong)]">Human review required</span>
            </>
          }
        >
          <p className="whitespace-pre-wrap text-[12.5px] text-[var(--color-fg)]">{str(p.text)}</p>
        </ActivityCard>
      );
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

function ActionLine({
  ev,
  bot,
  botData,
  taskIdByIdentifier,
  onOpenRoom,
}: {
  ev: ChannelEvent;
  bot: BotWho;
  botData: ProjectBot | undefined;
  taskIdByIdentifier: ReadonlyMap<string, string>;
  onOpenRoom: (taskId: string) => void;
}) {
  const a = channelAction(ev.payload);
  const taskId = a.ref ? taskIdByIdentifier.get(a.ref) : undefined;
  const work =
    str(ev.payload.action) === "handoff"
      ? resolveOwnerWork(botData, num(ev.payload.sourceSeq), num(ev.payload.part) || 1)
      : null;
  return (
    <div className="flex flex-col gap-1.5">
      <Line icon={<BotMark bot={bot} size={18} />} time={ev.createdAt}>
        <Strong>{bot.name}</Strong> {a.verb}
        {a.ref && (
          <>
            {" "}
            {taskId ? (
              <button
                type="button"
                onClick={() => onOpenRoom(taskId)}
                className="font-mono font-medium text-[var(--color-accent)] hover:underline focus-ring"
              >
                {a.ref}
              </button>
            ) : (
              <Strong>{a.ref}</Strong>
            )}
          </>
        )}
        {a.rest}
      </Line>
      {work && (
        <div className="pl-[26px]">
          <OwnerWorkBadge status={work} taskId={taskId} identifier={a.ref} onOpenRoom={onOpenRoom} />
        </div>
      )}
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

/**
 * A message of the bot: its text on the page, with no box, as an answer in
 * a chat. A question with options ends with a card of them: a click answers
 * while the bot waits; later, the card shows the answer.
 */
function BotMessage({
  projectId,
  chatId,
  ev,
  bot,
  activeAskQuestions,
  events,
  open,
}: {
  projectId: string;
  chatId: string | null;
  ev: ChannelEvent;
  bot: BotWho;
  activeAskQuestions: StructuredQuestion[];
  events: ChannelEvent[];
  open: boolean;
}) {
  const p = ev.payload;
  const status = str(p.status);
  const asks = status === "waiting" || status === "escalate";
  const options = Array.isArray(p.options) ? p.options.filter((o): o is string => typeof o === "string") : [];
  const payloadQuestions: StructuredQuestion[] = Array.isArray(p.questions)
    ? p.questions.flatMap((raw) => {
        const parsed = structuredQuestionSchema.safeParse(raw);
        return parsed.success ? [parsed.data] : [];
      })
    : [];
  const questions = open && activeAskQuestions.length > 0 ? activeAskQuestions : payloadQuestions;
  const isStructuredAsk =
    questions.length > 1 ||
    questions.some((q) => q.multi || q.question.trim() !== "" || q.options.length === 0);
  const title = status === "escalate" ? `${bot.name} needs your decision` : `${bot.name} asks you`;
  const post = usePostChannelMessage(projectId, chatId);
  const answer = useAnswerBotAsk(projectId, chatId);
  // The channel has several people: the bot says who it is when it speaks after someone else.
  const previous = [...events].reverse().find((e) => e.seq < ev.seq && e.type === "message");
  const named = !previous || str(previous.payload.by) !== "bot";
  return (
    <div className="flex flex-col gap-2.5 text-[13px] [overflow-wrap:anywhere]">
      {named && (
        <div className="flex items-center gap-1.5 text-[12px]">
          <BotMark bot={bot} size={16} />
          <span className="font-semibold text-[var(--color-fg-strong)]">{bot.name}</span>
        </div>
      )}
      {status === "stopped" && <p className="text-[12px] text-[var(--color-faint)]">Stopped</p>}
      {asks && options.length === 0 && questions.length === 0 && (
        <p className="text-[12px] font-medium text-[var(--color-warm)]">{title}</p>
      )}
      <Markdown content={str(p.text)} />
      {asks && isStructuredAsk ? (
        <StructuredAskCard
          title={title}
          questions={questions}
          enabled={open && !answer.isPending}
          submitting={answer.isPending}
          onSubmit={(answers) => answer.mutate(answers)}
          error={answer.error?.message}
        />
      ) : (
        asks &&
        options.length > 0 && (
          <ChoiceCard
            title={title}
            options={options}
            recommended={typeof p.recommended === "number" ? p.recommended : -1}
            chosen={chosenOption(ev, events, options)}
            enabled={open && !post.isPending}
            onChoose={(o) => post.mutate(o)}
            error={post.error?.message}
          />
        )
      )}
    </div>
  );
}

/** The option that a person answered a question with: the first message of a person after it, when it says one. */
function chosenOption(ev: ChannelEvent, events: ChannelEvent[], options: string[]): number | undefined {
  const next = events.find((e) => e.seq > ev.seq && e.type === "message" && !e.payload.replyTo);
  if (!next || str(next.payload.by) === "bot") return undefined;
  const i = options.indexOf(str(next.payload.text).trim());
  return i >= 0 ? i : undefined;
}

/** A message of a person: yours as a bubble on the right, another person's as a bubble on the left under their name. */
function PersonMessage({
  ev,
  me,
  canReply,
  onReply,
}: {
  ev: ChannelEvent;
  me: string | undefined;
  canReply: boolean;
  onReply: (target: ChannelReplyTarget) => void;
}) {
  const userId = str(ev.payload.userId);
  const text = str(ev.payload.text);
  const quote = str(ev.payload.quote);
  const files = messageFiles(ev.payload);
  if (me && userId === me) {
    return (
      <div className="flex flex-col items-end gap-1">
        {quote && <ReplyQuote text={quote} align="end" />}
        <MyBubble text={text}>{files.length > 0 && <MessageFiles files={files} align="end" />}</MyBubble>
        {canReply && <ReplyControl event={ev} onReply={onReply} />}
      </div>
    );
  }
  return (
    <div className="flex flex-col items-start gap-1">
      {quote && <ReplyQuote text={quote} align="start" />}
      <PersonBubble name={ev.author || "A person"} userId={userId} text={text}>
        {files.length > 0 && <MessageFiles files={files} align="start" />}
      </PersonBubble>
      {canReply && <ReplyControl event={ev} onReply={onReply} />}
    </div>
  );
}

/** The files of a message: images as pictures, other files as rows to download. */
function MessageFiles({ files, align }: { files: MessageFile[]; align: "start" | "end" }) {
  return (
    <ul aria-label="Files" className={cn("mt-1.5 flex flex-wrap gap-1.5", align === "end" ? "justify-end" : "justify-start")}>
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

type PendingFile = { file: File };
type ComposerDraft = { draft: string; files: PendingFile[] };

function Composer({
  projectId,
  chatId,
  outbox,
  sending,
  jobId,
  replyTarget,
  replyFocusTick,
  onClearReply,
}: {
  projectId: string;
  chatId: string | null;
  outbox: ChannelOutbox | null;
  sending: boolean;
  jobId?: string | null;
  replyTarget: ChannelReplyTarget | null;
  replyFocusTick: number;
  onClearReply: () => void;
}) {
  const me = useAuth().user?.id ?? "anon";
  const scopeKey = `${me}:${projectId}:${chatId ?? "home"}`;
  // Isolate composer draft text and staged files per (user, project, chat) so
  // switching between Home Channel and topic chats never leaks unsent input.
  const [draftsByScope, setDraftsByScope] = useState<Record<string, ComposerDraft>>({});
  const current = draftsByScope[scopeKey] ?? { draft: "", files: [] };
  const draft = current.draft;
  const files = current.files;
  const setDraft = useCallback(
    (next: string | ((prev: string) => string)) => {
      setDraftsByScope((prev) => {
        const cur = prev[scopeKey] ?? { draft: "", files: [] };
        const value = typeof next === "function" ? next(cur.draft) : next;
        return { ...prev, [scopeKey]: { ...cur, draft: value } };
      });
    },
    [scopeKey],
  );
  const setFiles = useCallback(
    (next: PendingFile[] | ((prev: PendingFile[]) => PendingFile[])) => {
      setDraftsByScope((prev) => {
        const cur = prev[scopeKey] ?? { draft: "", files: [] };
        const value = typeof next === "function" ? next(cur.files) : next;
        return { ...prev, [scopeKey]: { ...cur, files: value } };
      });
    },
    [scopeKey],
  );
  const [dragging, setDragging] = useState(false);
  const stop = useMutation({ mutationFn: (id: string) => api.channel.stop(projectId, id, chatId || undefined) });
  const ref = useRef<HTMLTextAreaElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);

  useEffect(() => {
    setDragging(false);
  }, [scopeKey]);

  useEffect(() => {
    if (replyFocusTick > 0) ref.current?.focus();
  }, [replyFocusTick]);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [draft, scopeKey]);

  function attach(list: FileList | null | undefined) {
    const picked = Array.from(list ?? []);
    if (picked.length > 0) setFiles((fs) => [...fs, ...picked.map((file) => ({ file }))]);
  }

  const hasInput = draft.trim() !== "" || files.length > 0;
  const stopJobId = hasInput || replyTarget ? undefined : jobId;
  const canSend = hasInput && !!outbox && !sending;

  function submit() {
    if (!canSend || !outbox) return;
    const replyPayload =
      !chatId && replyTarget
        ? {
            seq: replyTarget.event.seq,
            part: resolveReplyPart(replyTarget.event, replyTarget.part),
            quote: replyPreviewText(replyTarget.event, replyTarget.part),
          }
        : undefined;
    // The message shows at once in the channel; the outbox sends it.
    const started = outbox.send(
      draft,
      files.map((f) => ({ blob: f.file, name: f.file.name, type: f.file.type })),
      replyPayload,
    );
    if (!started) return;
    setDraftsByScope((prev) => ({ ...prev, [scopeKey]: { draft: "", files: [] } }));
    if (replyTarget) onClearReply();
  }

  return (
    <div className="mx-auto max-w-[760px]">
      {!chatId && replyTarget && <ReplyPreviewBanner target={replyTarget} onCancel={onClearReply} />}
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
                  disabled={sending}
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
            disabled={sending}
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
            placeholder={replyTarget ? "Reply…" : "Write to the bot…"}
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
      {stop.error && <p role="alert">{stop.error.message}</p>}
      {outbox?.error && <p className="mt-1.5 text-[12px] text-[var(--color-danger-fg)]">{outbox.error}</p>}
    </div>
  );
}
