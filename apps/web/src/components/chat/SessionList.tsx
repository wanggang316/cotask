import { useMemo } from "react";
import { Link, useNavigate } from "react-router-dom";
import { ChevronLeft, SquarePen, Trash2 } from "lucide-react";
import type { ChatSession } from "@cotask/core";
import { useAgents } from "@/hooks/queries";
import { useChatSessions, useDeleteSession } from "@/hooks/chatQueries";
import { formatRelative } from "@/lib/format";
import { cn } from "@/lib/cn";
import { useTeamPath } from "@/team/TeamScope";
import { AgentMark } from "@/components/room/RoomTimeline";

/** The chats in groups by time, newest first; empty groups left out. */
export function groupChats(
  sessions: ChatSession[],
  now = new Date(),
): { title: string; sessions: ChatSession[] }[] {
  const titles = ["Today", "Yesterday", "Previous 7 days", "Previous 30 days", "Older"];
  const buckets: ChatSession[][] = titles.map(() => []);
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const sorted = [...sessions].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
  for (const s of sorted) {
    const d = new Date(s.updatedAt);
    const day = new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
    const days = Number.isNaN(day) ? Infinity : Math.round((today - day) / 86_400_000);
    const i = days <= 0 ? 0 : days === 1 ? 1 : days <= 7 ? 2 : days <= 30 ? 3 : 4;
    buckets[i].push(s);
  }
  return titles
    .map((title, i) => ({ title, sessions: buckets[i] }))
    .filter((g) => g.sessions.length > 0);
}

/**
 * The history of chats: beside the conversation on a wide screen, and in its
 * place on a small one when `mobileOpen` is set.
 */
export function SessionList({
  activeId,
  mobileOpen,
}: {
  activeId: string | undefined;
  mobileOpen: boolean;
}) {
  const path = useTeamPath();
  const sessions = useChatSessions();
  const agents = useAgents();
  const deleteSession = useDeleteSession();
  const navigate = useNavigate();

  const agentOf = useMemo(() => {
    const map = new Map((agents.data ?? []).map((a) => [a.id, a]));
    return (id: string) => map.get(id);
  }, [agents.data]);
  const agentName = (id: string) => agentOf(id)?.name ?? "Agent";

  const groups = groupChats(sessions.data ?? []);

  function remove(id: string) {
    deleteSession.mutate(id);
    if (id === activeId) navigate(path("/chat"));
  }

  return (
    <div
      className={cn(
        "h-full w-full shrink-0 flex-col border-r border-[var(--color-border)] bg-[var(--color-surface)] md:flex md:w-64",
        mobileOpen ? "flex" : "hidden",
      )}
    >
      <div className="flex items-center gap-1 px-3 py-3">
        <Link
          to={path("/chat")}
          className="-ml-1.5 rounded-[var(--radius-md)] p-1 text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring md:hidden"
          aria-label="Back to chat"
        >
          <ChevronLeft size={18} />
        </Link>
        <span className="flex-1 text-[13px] font-semibold text-[var(--color-fg-strong)]">
          History
        </span>
        <Link
          to={path("/chat")}
          className="rounded-[var(--radius-sm)] p-1 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
          aria-label="New chat"
          title="New chat"
        >
          <SquarePen size={15} />
        </Link>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
        {sessions.isLoading ? (
          <div className="px-2 py-4 text-[12.5px] text-[var(--color-faint)]">
            Loading…
          </div>
        ) : groups.length === 0 ? (
          <div className="px-2.5 py-2 text-[12.5px] text-[var(--color-faint)]">
            No chats yet. The chats you start appear here.
          </div>
        ) : (
          groups.map((group) => (
            <div key={group.title} className="mb-3">
              <div className="px-2.5 pb-1 pt-1.5 text-[11px] font-medium text-[var(--color-faint)]">
                {group.title}
              </div>
              <div className="space-y-0.5">
                {group.sessions.map((s) => {
                  const active = s.id === activeId;
                  return (
                    <button
                      key={s.id}
                      onClick={() => navigate(path(`/chat/${s.id}`))}
                      className={cn(
                        "group relative flex w-full items-center gap-2 rounded-[var(--radius-md)] px-2.5 py-1.5 text-left transition-colors focus-ring",
                        active
                          ? "bg-[var(--color-elevated)]"
                          : "hover:bg-[var(--color-elevated)]/60",
                      )}
                      title={`${s.title || "Untitled chat"} · ${agentName(s.agentId)}`}
                    >
                      <AgentMark role="agent" provider={agentOf(s.agentId)?.provider} size={18} />
                      <span
                        className={cn(
                          "min-w-0 flex-1 truncate text-[13px]",
                          active
                            ? "font-medium text-[var(--color-fg-strong)]"
                            : s.hasUnread
                              ? "text-[var(--color-fg-strong)]"
                              : "text-[var(--color-fg)]",
                        )}
                      >
                        {s.title || "Untitled chat"}
                      </span>
                      {s.hasUnread && !active && (
                        <span aria-label="Unread" className="h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--color-accent)]" />
                      )}
                      <span className="shrink-0 text-[11px] text-[var(--color-faint)] group-hover:hidden">
                        {formatRelative(s.updatedAt).replace(" ago", "")}
                      </span>
                      <span
                        onClick={(e) => {
                          e.stopPropagation();
                          remove(s.id);
                        }}
                        role="button"
                        tabIndex={-1}
                        aria-label="Delete chat"
                        title="Delete chat"
                        className="hidden shrink-0 rounded-[var(--radius-sm)] p-0.5 text-[var(--color-faint)] hover:bg-[var(--color-overlay)] hover:text-[var(--color-danger)] focus-ring group-hover:block"
                      >
                        <Trash2 size={13} />
                      </span>
                    </button>
                  );
                })}
              </div>
            </div>
          ))
        )}
      </div>
    </div>
  );
}
