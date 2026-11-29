import { useMemo } from "react";
import { useNavigate } from "react-router-dom";
import { MessageSquarePlus, Trash2 } from "lucide-react";
import { useAgents } from "@/hooks/queries";
import { useChatSessions, useDeleteSession } from "@/hooks/chatQueries";
import { useChatStore } from "@/store/useChatStore";
import { formatRelative } from "@/lib/format";
import { cn } from "@/lib/cn";
import { useTeamPath } from "@/team/TeamScope";

export function SessionList({ activeId }: { activeId: string | undefined }) {
  const path = useTeamPath();
  const sessions = useChatSessions();
  const agents = useAgents();
  const deleteSession = useDeleteSession();
  const openNewSession = useChatStore((s) => s.openNewSession);
  const navigate = useNavigate();

  const agentName = useMemo(() => {
    const map = new Map((agents.data ?? []).map((a) => [a.id, a.name]));
    return (id: string) => map.get(id) ?? "Agent";
  }, [agents.data]);

  const list = sessions.data ?? [];

  function remove(id: string) {
    deleteSession.mutate(id);
    if (id === activeId) navigate(path("/chat"));
  }

  return (
    <div
      className={cn(
        "h-full w-full shrink-0 flex-col border-r border-[var(--color-border)] bg-[var(--color-surface)] md:flex md:w-64",
        // On a small screen an open chat takes the place of the list.
        activeId ? "hidden" : "flex",
      )}
    >
      <div className="flex items-center justify-between px-3 py-3">
        <span className="text-[13px] font-semibold text-[var(--color-fg-strong)]">
          Conversations
        </span>
        <button
          onClick={openNewSession}
          className="rounded-[var(--radius-sm)] p-1 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
          aria-label="New chat"
          title="New chat"
        >
          <MessageSquarePlus size={16} />
        </button>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
        {sessions.isLoading ? (
          <div className="px-2 py-4 text-[12.5px] text-[var(--color-faint)]">
            Loading…
          </div>
        ) : list.length === 0 ? (
          <button
            onClick={openNewSession}
            className="mt-1 flex w-full items-center gap-2 rounded-[var(--radius-md)] px-2.5 py-2 text-[12.5px] text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)]/60 hover:text-[var(--color-fg)] focus-ring"
          >
            <MessageSquarePlus size={14} /> Start your first chat
          </button>
        ) : (
          <div className="space-y-0.5">
            {list.map((s) => {
              const active = s.id === activeId;
              return (
                <button
                  key={s.id}
                  onClick={() => navigate(path(`/chat/${s.id}`))}
                  className={cn(
                    "group relative flex w-full items-start gap-2 rounded-[var(--radius-md)] px-2.5 py-2 text-left transition-colors focus-ring",
                    active
                      ? "bg-[var(--color-elevated)]"
                      : "hover:bg-[var(--color-elevated)]/60",
                  )}
                >
                  {active && (
                    <span className="absolute left-0 top-1/2 h-5 w-[2.5px] -translate-y-1/2 rounded-r-full bg-[var(--color-accent)]" />
                  )}
                  {s.hasUnread && !active && (
                    <span className="mt-1.5 h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--color-accent)]" />
                  )}
                  <span className="min-w-0 flex-1">
                    <span
                      className={cn(
                        "block truncate text-[13px]",
                        active
                          ? "font-medium text-[var(--color-fg-strong)]"
                          : "text-[var(--color-fg)]",
                      )}
                    >
                      {s.title || "Untitled chat"}
                    </span>
                    <span className="mt-0.5 flex items-center gap-1.5 text-[11px] text-[var(--color-faint)]">
                      <span className="truncate">{agentName(s.agentId)}</span>
                      <span>·</span>
                      <span className="shrink-0">{formatRelative(s.updatedAt)}</span>
                    </span>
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
                    className="shrink-0 rounded-[var(--radius-sm)] p-1 text-[var(--color-faint)] opacity-0 transition-opacity hover:bg-[var(--color-overlay)] hover:text-[var(--color-danger)] focus-ring group-hover:opacity-100"
                  >
                    <Trash2 size={13} />
                  </span>
                </button>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
