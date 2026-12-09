import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import {
  AlarmClock,
  Bell,
  BellOff,
  Check,
  CheckCheck,
  ChevronRight,
  Circle,
  CircleAlert,
  CircleCheck,
  CircleDot,
  GitPullRequest,
  Github,
  Inbox as InboxIcon,
  ListTree,
  MessageSquareText,
  MoreHorizontal,
  Trash2,
  UserPlus,
  Workflow,
  X,
} from "lucide-react";
import { INBOX_GROUPS, inboxGroupOf, type InboxGroup, type Notification } from "@cotask/core";
import { Avatar } from "@/components/Avatar";
import { AgentIcon, hasAgentMark } from "@/components/agents/AgentIcon";
import { RoomPanel } from "@/components/room/RoomPanel";
import { Dropdown, DropdownItem } from "@/components/ui/Dropdown";
import {
  snoozeOptions,
  useArchiveNotification,
  useArchiveRead,
  useInbox,
  useMarkRead,
  useReadAll,
  useSnoozeNotification,
  useUnsubscribe,
} from "@/hooks/inboxQueries";
import { useUIStore } from "@/store/useUIStore";
import { cn } from "@/lib/cn";

/** A short relative time, as Linear shows it: 5m, 3h, 2d, 3w. */
export function shortAgo(iso: string): string {
  const sec = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (sec < 60) return "now";
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min}m`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr}h`;
  const day = Math.floor(hr / 24);
  if (day < 7) return `${day}d`;
  const wk = Math.floor(day / 7);
  if (day < 30) return `${wk}w`;
  const mo = Math.floor(day / 30);
  if (mo < 12) return `${mo}mo`;
  return `${Math.floor(day / 365)}y`;
}

/** What happened, as the second line of a row says it: who did what. */
export function describe(n: Notification): string {
  const who = n.actor.name || "Someone";
  const text = n.text;
  switch (n.type) {
    case "needs_input":
      return text ? `${who} needs your input: ${text}` : `${who} needs your input`;
    case "assigned":
      return `${who} assigned the issue to you`;
    case "completed":
    case "canceled":
      return `Marked as ${text || (n.type === "completed" ? "Done" : "Canceled")} by ${who}`;
    case "pull_request":
      return `${who} ${text}`;
    case "subtask":
      return `Sub-issue ${text}`;
    default:
      return text ? `${who} commented: ${text}` : `${who} commented`;
  }
}

const BADGES: Record<string, { icon: ReactNode; className: string }> = {
  needs_input: { icon: <CircleAlert size={10} strokeWidth={2.6} />, className: "bg-[var(--color-warm)] text-white" },
  comment: { icon: <MessageSquareText size={9} strokeWidth={2.6} />, className: "bg-[var(--color-fg-strong)] text-[var(--color-surface)]" },
  assigned: { icon: <UserPlus size={9} strokeWidth={2.6} />, className: "bg-[var(--color-accent)] text-white" },
  completed: { icon: <Check size={10} strokeWidth={3} />, className: "bg-[var(--color-status-done)] text-white" },
  canceled: { icon: <X size={10} strokeWidth={3} />, className: "bg-[var(--color-status-canceled)] text-white" },
  pull_request: { icon: <GitPullRequest size={9} strokeWidth={2.6} />, className: "bg-[var(--color-elevated)] text-[var(--color-fg-strong)]" },
  subtask: { icon: <ListTree size={9} strokeWidth={2.6} />, className: "bg-[var(--color-elevated)] text-[var(--color-fg-strong)]" },
};

/** The avatar of who acted, with the type of the activity in the corner. */
function ActorAvatar({ n, size = 36 }: { n: Notification; size?: number }) {
  const a = n.actor;
  let face: ReactNode;
  if (a.kind === "user") {
    face = <Avatar name={a.name} id={a.id} src={a.avatarUrl} size={size} />;
  } else {
    const github = a.kind === "system" && a.name === "GitHub";
    face = (
      <span
        className={cn(
          "flex items-center justify-center rounded-full border border-[var(--color-border)] bg-[var(--color-elevated)]",
          a.kind === "agent" && !hasAgentMark(a.provider) ? "text-[var(--color-accent)]" : "text-[var(--color-fg-strong)]",
        )}
        style={{ width: size, height: size }}
      >
        {a.kind === "agent" ? (
          <AgentIcon provider={a.provider} size={size * 0.55} />
        ) : github ? (
          <Github size={size * 0.55} />
        ) : (
          <Workflow size={size * 0.5} />
        )}
      </span>
    );
  }
  const badge = BADGES[n.type] ?? BADGES.comment;
  return (
    <span className="relative shrink-0" style={{ width: size, height: size }}>
      {face}
      <span
        className={cn(
          "absolute -bottom-0.5 -right-0.5 flex h-[17px] w-[17px] items-center justify-center rounded-full ring-2 ring-[var(--color-surface)]",
          badge.className,
        )}
      >
        {badge.icon}
      </span>
    </span>
  );
}

function SnoozeMenu({ onPick, trigger }: { onPick: (until: Date) => void; trigger: ReactNode }) {
  return (
    <Dropdown align="right" role="menu" trigger={trigger} contentClassName="min-w-[180px]">
      {(close) =>
        snoozeOptions().map((o) => (
          <DropdownItem
            key={o.label}
            role="menuitem"
            onClick={() => {
              onPick(o.until);
              close();
            }}
          >
            <span className="flex-1">{o.label}</span>
            <span className="text-[11px] text-[var(--color-faint)]">
              {o.until.toLocaleString(undefined, { weekday: "short", hour: "numeric", minute: "2-digit" })}
            </span>
          </DropdownItem>
        ))
      }
    </Dropdown>
  );
}

const iconButton =
  "flex h-6 w-6 items-center justify-center rounded-[var(--radius-sm)] text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring";

function InboxRow({
  n,
  selected,
  onOpen,
}: {
  n: Notification;
  selected: boolean;
  onOpen: () => void;
}) {
  const markRead = useMarkRead();
  const archive = useArchiveNotification();
  const snooze = useSnoozeNotification();
  const unsubscribe = useUnsubscribe();
  const unread = !n.readAt;
  const snoozed = !!n.snoozedUntil;

  return (
    <div
      role="option"
      aria-selected={selected}
      data-notification={n.id}
      onClick={onOpen}
      className={cn(
        "group relative flex cursor-pointer items-center gap-3 px-4 py-2.5 transition-colors",
        selected ? "bg-[var(--color-elevated)]" : "hover:bg-[var(--color-elevated)]/50",
      )}
    >
      <ActorAvatar n={n} />
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-1.5">
          {unread && <span aria-label="Unread" className="h-2 w-2 shrink-0 rounded-full bg-[var(--color-accent)]" />}
          <span
            className={cn(
              "truncate text-[13.5px]",
              unread ? "font-medium text-[var(--color-fg-strong)]" : "text-[var(--color-muted)]",
            )}
          >
            {n.task.title}
          </span>
        </div>
        <div className="mt-0.5 flex items-center gap-2 text-[12.5px] text-[var(--color-faint)]">
          <span className="min-w-0 flex-1 truncate">
            {snoozed && <AlarmClock size={11} className="mr-1 inline -translate-y-px" />}
            {describe(n)}
          </span>
          <span className="shrink-0 tabular-nums group-hover:invisible">
            {snoozed ? `until ${shortUntil(n.snoozedUntil!)}` : shortAgo(n.sortAt)}
          </span>
        </div>
      </div>
      {/* The actions of a row show on hover, over its time. */}
      <div
        className="absolute bottom-1.5 right-3 hidden items-center gap-0.5 rounded-[var(--radius-md)] bg-[var(--color-surface)] p-0.5 shadow-[var(--shadow-pop)] group-hover:flex"
        onClick={(e) => e.stopPropagation()}
      >
        <button
          className={iconButton}
          title={unread ? "Mark as read (U)" : "Mark as unread (U)"}
          aria-label={unread ? "Mark as read" : "Mark as unread"}
          onClick={() => markRead.mutate({ id: n.id, read: unread })}
        >
          {unread ? <CircleCheck size={13} /> : <Bell size={13} />}
        </button>
        {snoozed ? (
          <button
            className={iconButton}
            title="Unsnooze"
            aria-label="Unsnooze"
            onClick={() => snooze.mutate({ id: n.id, until: null })}
          >
            <AlarmClock size={13} />
          </button>
        ) : (
          <SnoozeMenu
            onPick={(until) => snooze.mutate({ id: n.id, until: until.toISOString() })}
            trigger={
              <button className={iconButton} title="Snooze (H)" aria-label="Snooze">
                <AlarmClock size={13} />
              </button>
            }
          />
        )}
        <button
          className={iconButton}
          title="Unsubscribe from the issue"
          aria-label="Unsubscribe"
          onClick={() => unsubscribe.mutate(n.taskId)}
        >
          <BellOff size={13} />
        </button>
        <button
          className={iconButton}
          title="Delete (Backspace)"
          aria-label="Delete"
          onClick={() => archive.mutate(n.id)}
        >
          <Trash2 size={13} />
        </button>
      </div>
    </div>
  );
}

function shortUntil(iso: string): string {
  const d = new Date(iso);
  const sameDay = d.toDateString() === new Date().toDateString();
  return sameDay
    ? d.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" })
    : d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

type Tab = "all" | "needs";

/** The glyph of a group header, in the colour of the agents' status. */
const GROUP_ICONS: Record<InboxGroup, ReactNode> = {
  needs: <CircleAlert size={14} className="text-[var(--color-warm)]" />,
  working: <CircleDot size={14} className="text-[var(--color-accent)]" />,
  idle: <Circle size={14} className="text-[var(--color-faint)]" />,
  done: <CircleCheck size={14} className="text-[var(--color-status-done)]" />,
};

/** Groups that start folded: closed work. */
const FOLDED_BY_DEFAULT: InboxGroup[] = ["done"];
const FOLD_KEY = "cotask.inbox.folded";

/** The folded groups of the inbox, kept across reloads. */
function useFoldedGroups() {
  const [state, setState] = useState<Record<string, boolean>>(() => {
    try {
      return JSON.parse(localStorage.getItem(FOLD_KEY) ?? "{}");
    } catch {
      return {};
    }
  });
  const isFolded = useCallback(
    (key: InboxGroup) => state[key] ?? FOLDED_BY_DEFAULT.includes(key),
    [state],
  );
  const toggle = useCallback((key: InboxGroup) => {
    setState((prev) => {
      const next = { ...prev, [key]: !(prev[key] ?? FOLDED_BY_DEFAULT.includes(key)) };
      localStorage.setItem(FOLD_KEY, JSON.stringify(next));
      return next;
    });
  }, []);
  return { isFolded, toggle };
}

/**
 * The inbox, the way Linear has it: one row for each task that the person
 * follows, with its latest activity. A click opens the room of the task on
 * the right and reads the row.
 */
export function InboxPage() {
  const [tab, setTab] = useState<Tab>("all");
  const [showSnoozed, setShowSnoozed] = useState(false);
  const inbox = useInbox(showSnoozed);
  const roomTaskId = useUIStore((s) => s.roomTaskId);
  const openRoom = useUIStore((s) => s.openRoom);
  const closeRoom = useUIStore((s) => s.closeRoom);
  const markRead = useMarkRead();
  const archive = useArchiveNotification();
  const readAll = useReadAll();
  const archiveRead = useArchiveRead();

  // The room of another page does not stay open here.
  useEffect(() => {
    closeRoom();
    return () => closeRoom();
  }, [closeRoom]);

  const folded = useFoldedGroups();
  const all = inbox.data ?? [];
  const needs = all.filter((n) => inboxGroupOf(n) === "needs" && !n.snoozedUntil);
  // The rows are grouped by what the agents of their task do: what waits for
  // the person first, closed work last. Inside a group the newest come
  // first, and the snoozed rows last.
  const groups = useMemo(() => {
    const list = tab === "needs" ? needs : all;
    return INBOX_GROUPS.map((g) => ({
      ...g,
      items: list
        .filter((n) => inboxGroupOf(n) === g.key)
        .sort((a, b) => Number(!!a.snoozedUntil) - Number(!!b.snoozedUntil)),
    })).filter((g) => g.items.length > 0);
  }, [tab, all, needs]);
  // The rows that J/K walk: those of the open groups.
  const rows = useMemo(
    () => groups.flatMap((g) => (folded.isFolded(g.key) ? [] : g.items)),
    [groups, folded],
  );
  const selected = all.find((n) => n.taskId === roomTaskId) ?? null;

  function open(n: Notification) {
    openRoom(n.taskId);
    if (!n.readAt) markRead.mutate({ id: n.id, read: true });
  }

  // J/K move, U reads or unreads, Backspace deletes, Esc closes, as in Linear.
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      const t = e.target as HTMLElement | null;
      if (t && (t.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(t.tagName))) return;
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const i = selected ? rows.indexOf(selected) : -1;
      const go = (j: number) => {
        const n = rows[Math.max(0, Math.min(rows.length - 1, j))];
        if (n) {
          open(n);
          document.querySelector(`[data-notification="${n.id}"]`)?.scrollIntoView({ block: "nearest" });
        }
      };
      if (e.key === "j" || e.key === "ArrowDown") {
        e.preventDefault();
        go(i + 1);
      } else if (e.key === "k" || e.key === "ArrowUp") {
        e.preventDefault();
        go(i - 1);
      } else if (e.key === "u" && selected) {
        markRead.mutate({ id: selected.id, read: !selected.readAt });
      } else if ((e.key === "Backspace" || e.key === "Delete") && selected) {
        e.preventDefault();
        archive.mutate(selected.id);
        const next = rows[i + 1] ?? rows[i - 1];
        if (next) open(next);
        else closeRoom();
      }
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  const unreadCount = all.filter((n) => !n.readAt && !n.snoozedUntil).length;

  return (
    <div className="flex h-full">
      <div className="flex h-full min-w-0 flex-1 flex-col">
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-[var(--color-border)] px-3 md:px-4">
          <h1 className="text-[14px] font-semibold text-[var(--color-fg-strong)]">Inbox</h1>
          <div className="ml-2 flex items-center gap-0.5 rounded-[var(--radius-md)] bg-[var(--color-elevated)]/60 p-0.5">
            {(
              [
                ["all", "All", unreadCount],
                ["needs", "Needs you", needs.filter((n) => !n.readAt).length],
              ] as const
            ).map(([key, label, count]) => (
              <button
                key={key}
                onClick={() => setTab(key)}
                className={cn(
                  "flex items-center gap-1.5 rounded-[var(--radius-sm)] px-2 py-0.5 text-[12px] transition-colors focus-ring",
                  tab === key
                    ? "bg-[var(--color-surface)] font-medium text-[var(--color-fg-strong)] shadow-[var(--shadow-sm,0_1px_2px_#0000001a)]"
                    : "text-[var(--color-muted)] hover:text-[var(--color-fg)]",
                )}
              >
                {label}
                {count > 0 && <span className="tabular-nums text-[11px] text-[var(--color-faint)]">{count}</span>}
              </button>
            ))}
          </div>
          <div className="flex-1" />
          <Dropdown
            align="right"
            role="menu"
            trigger={
              <button className={iconButton} aria-label="Inbox options">
                <MoreHorizontal size={15} />
              </button>
            }
          >
            {(close) => (
              <>
                <DropdownItem
                  role="menuitem"
                  onClick={() => {
                    readAll.mutate();
                    close();
                  }}
                >
                  <CheckCheck size={14} /> Mark all as read
                </DropdownItem>
                <DropdownItem
                  role="menuitem"
                  onClick={() => {
                    archiveRead.mutate();
                    close();
                  }}
                >
                  <Trash2 size={14} /> Delete all read
                </DropdownItem>
                <DropdownItem
                  role="menuitem"
                  selected={showSnoozed}
                  onClick={() => {
                    setShowSnoozed((v) => !v);
                    close();
                  }}
                >
                  <AlarmClock size={14} /> Show snoozed
                </DropdownItem>
              </>
            )}
          </Dropdown>
        </header>

        <div role="listbox" aria-label="Notifications" className="min-h-0 flex-1 overflow-y-auto pb-1">
          {inbox.isLoading ? (
            <div className="flex h-40 items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
              <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
              Loading…
            </div>
          ) : inbox.error ? (
            <p className="px-4 py-6 text-[12.5px] text-[var(--color-danger-fg)]">{inbox.error.message}</p>
          ) : groups.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2 px-6 py-20 text-center">
              <InboxIcon size={28} className="text-[var(--color-faint)]" />
              <p className="text-[13.5px] font-medium text-[var(--color-fg)]">
                {tab === "needs" ? "Nothing needs you" : "You're all caught up"}
              </p>
              <p className="max-w-[280px] text-[12.5px] text-[var(--color-faint)]">
                {tab === "needs"
                  ? "When an agent waits for your decision or answer, the issue shows here."
                  : "Activity on the issues you created, are assigned to or commented on shows here."}
              </p>
            </div>
          ) : (
            groups.map((g) => {
              const isFolded = folded.isFolded(g.key);
              const unread = g.items.filter((n) => !n.readAt).length;
              return (
                <section key={g.key} aria-label={g.label}>
                  <button
                    type="button"
                    onClick={() => folded.toggle(g.key)}
                    aria-expanded={!isFolded}
                    className="sticky top-0 z-10 flex h-9 w-full items-center gap-2 border-b border-[var(--color-hairline)] bg-[var(--color-elevated)]/70 px-3 text-left backdrop-blur-md focus-ring md:px-4"
                  >
                    <ChevronRight
                      size={13}
                      className={cn(
                        "shrink-0 text-[var(--color-faint)] transition-transform duration-150",
                        !isFolded && "rotate-90",
                      )}
                    />
                    {GROUP_ICONS[g.key]}
                    <span className="truncate text-[13px] font-medium text-[var(--color-fg-strong)]">{g.label}</span>
                    <span className="text-[12px] tabular-nums text-[var(--color-faint)]">{g.items.length}</span>
                    {isFolded && unread > 0 && (
                      <span className="ml-auto text-[11.5px] tabular-nums text-[var(--color-faint)]">
                        {unread} unread
                      </span>
                    )}
                  </button>
                  {/* The rows stay mounted so that folding can animate their
                      height (grid rows 1fr → 0fr); a folded group is inert. */}
                  <div
                    inert={isFolded}
                    className={cn(
                      "grid transition-[grid-template-rows,opacity,visibility] duration-200 ease-out motion-reduce:transition-none",
                      isFolded ? "invisible grid-rows-[0fr] opacity-0" : "grid-rows-[1fr] opacity-100",
                    )}
                  >
                    <div className="min-h-0 overflow-hidden">
                      {g.items.map((n) => (
                        <InboxRow key={n.id} n={n} selected={selected?.id === n.id} onOpen={() => open(n)} />
                      ))}
                    </div>
                  </div>
                </section>
              );
            })
          )}
        </div>
      </div>
      {roomTaskId && <RoomPanel taskId={roomTaskId} />}
    </div>
  );
}
