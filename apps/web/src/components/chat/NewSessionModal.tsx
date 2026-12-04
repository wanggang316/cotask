import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Bot } from "lucide-react";
import { AgentIconTile } from "@/components/agents/AgentIcon";
import { useAgents } from "@/hooks/queries";
import { useCreateSession } from "@/hooks/chatQueries";
import { Modal } from "@/components/ui/Modal";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input } from "@/components/ui/Field";
import { cn } from "@/lib/cn";
import { useSettingsLink } from "@/components/settings/SettingsSection";
import { useTeamPath } from "@/team/TeamScope";
import { useAuth } from "@/auth/AuthContext";
import { ownAgents } from "@/lib/agents";

export function NewSessionModal({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const agents = useAgents();
  const { user } = useAuth();
  const createSession = useCreateSession();
  const navigate = useNavigate();
  const path = useTeamPath();
  const settingsLink = useSettingsLink();
  const [agentId, setAgentId] = useState("");
  const [title, setTitle] = useState("");
  const [error, setError] = useState<string | null>(null);

  // An owner or an admin lists every agent of the team; a chat is with an
  // agent of the user.
  const agentList = ownAgents(agents.data ?? [], user?.id);

  useEffect(() => {
    if (!open) return;
    setAgentId(agentList[0]?.id ?? "");
    setTitle("");
    setError(null);
    // Only re-seed when the modal opens or the agent set changes.
  }, [open, agents.data]);

  async function create() {
    if (!agentId) {
      setError("Pick an agent to start a session.");
      return;
    }
    setError(null);
    try {
      const session = await createSession.mutateAsync({
        agentId,
        title: title.trim() || undefined,
      });
      onClose();
      navigate(path(`/chat/${session.id}`));
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to create session");
    }
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      width="max-w-md"
      title="New chat"
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={createSession.isPending}>
            Cancel
          </Button>
          <Button
            variant="primary"
            onClick={create}
            disabled={createSession.isPending || agentList.length === 0}
          >
            {createSession.isPending ? "Starting…" : "Start chat"}
          </Button>
        </>
      }
    >
      {agentList.length === 0 ? (
        <div className="flex flex-col items-center gap-3 py-4 text-center">
          <div className="flex h-12 w-12 items-center justify-center rounded-[var(--radius-xl)] border border-[var(--color-border)] bg-[var(--color-elevated)] text-[var(--color-faint)]">
            <Bot size={22} />
          </div>
          <p className="max-w-xs text-[13px] leading-relaxed text-[var(--color-muted)]">
            No agents are online. Start a local daemon, then come back to begin a
            chat.
          </p>
          <Button
            variant="secondary"
            size="sm"
            onClick={() => {
              onClose();
              const to = settingsLink("agents");
              navigate(to.to, { state: to.state });
            }}
          >
            View agents
          </Button>
        </div>
      ) : (
        <div className="space-y-4">
          <div>
            <FieldLabel>Agent</FieldLabel>
            <div className="space-y-1.5">
              {agentList.map((a) => {
                const active = a.id === agentId;
                const online = a.runtimeStatus === "online";
                return (
                  <button
                    key={a.id}
                    type="button"
                    onClick={() => setAgentId(a.id)}
                    className={cn(
                      "flex w-full items-center gap-3 rounded-[var(--radius-md)] border px-3 py-2 text-left transition-colors focus-ring",
                      active
                        ? "border-[var(--color-accent)] bg-[color-mix(in_srgb,var(--color-accent)_10%,transparent)]"
                        : "border-[var(--color-border)] hover:bg-[var(--color-elevated)]/50",
                    )}
                  >
                    <AgentIconTile provider={a.provider} size={14} className="h-7 w-7" />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-[13px] font-medium text-[var(--color-fg)]">
                        {a.name}
                      </span>
                      <span className="block truncate text-[11.5px] text-[var(--color-faint)]">
                        {a.provider}
                        {a.model ? ` · ${a.model}` : ""}
                      </span>
                    </span>
                    <span
                      className={cn(
                        "h-2 w-2 shrink-0 rounded-full",
                        online
                          ? "bg-[var(--color-status-done)] shadow-[0_0_6px_var(--color-status-done)]"
                          : "bg-[var(--color-faint)]",
                      )}
                      title={online ? "online" : "offline"}
                    />
                  </button>
                );
              })}
            </div>
          </div>
          <div>
            <FieldLabel>Title (optional)</FieldLabel>
            <Input
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="What's this about?"
            />
          </div>
          {error && (
            <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
              {error}
            </div>
          )}
        </div>
      )}
    </Modal>
  );
}
