import { useState } from "react";
import { Bot, Cpu, KeyRound, Layers, Plug, Plus, Server, Terminal, Users } from "lucide-react";
import type { Agent, Runtime } from "@cotask/core";
import {
  useAllAgents,
  useConnectCode,
  useDisconnectMachine,
  useRuntimes,
} from "@/hooks/queries";
import { serverAddress } from "@/lib/api";
import { AgentModal } from "@/components/agents/AgentModal";
import { Button } from "@/components/ui/Button";
import { CopyButton } from "@/components/ui/CopyButton";
import { formatRelative } from "@/lib/format";
import { cn } from "@/lib/cn";


function StatusDot({ online }: { online: boolean }) {
  return (
    <span className="relative flex h-2 w-2">
      {online && (
        <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-[var(--color-status-done)] opacity-60" />
      )}
      <span
        className={cn(
          "relative inline-flex h-2 w-2 rounded-full",
          online
            ? "bg-[var(--color-status-done)] shadow-[0_0_6px_var(--color-status-done)]"
            : "bg-[var(--color-faint)]",
        )}
      />
    </span>
  );
}

/**
 * The connect command of one machine. The server makes its token when the
 * person asks for the command: the token works one time, for a short time.
 */
function ConnectCard() {
  const connectCode = useConnectCode();
  const [copied, setCopied] = useState(false);
  const command = connectCode.data
    ? `cotask connect ${serverAddress()} --token ${connectCode.data.code}`
    : null;

  async function create() {
    setCopied(false);
    try {
      const { code } = await connectCode.mutateAsync();
      await navigator.clipboard.writeText(`cotask connect ${serverAddress()} --token ${code}`);
      setCopied(true);
    } catch {
      /* The command stays on the page with its Copy button. */
    }
  }

  return (
    <div className="panel-raised rounded-[var(--radius-xl)] border border-[var(--color-border)] p-5">
      <div className="flex items-start gap-3">
        <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-elevated)] text-[var(--color-accent)]">
          <Plug size={17} />
        </div>
        <div className="min-w-0 flex-1">
          <h3 className="text-[14px] font-semibold text-[var(--color-fg-strong)]">
            Connect a machine
          </h3>
          <p className="mt-1 text-[13px] leading-relaxed text-[var(--color-muted)]">
            Run the connect command on a machine with a coding CLI installed. It
            connects the machine to this server, starts the agent daemon, and
            exposes{" "}
            <span className="font-mono text-[12px] text-[var(--color-fg)]">claude</span> and{" "}
            <span className="font-mono text-[12px] text-[var(--color-fg)]">codex</span> on your
            PATH here as agents. No password is necessary.
          </p>
          {command ? (
            <div className="mt-3 flex items-center gap-2">
              <code
                data-testid="connect-command"
                className="min-w-0 flex-1 break-all rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/60 px-3 py-2 font-mono text-[12.5px] text-[var(--color-fg)]"
              >
                <span className="select-none text-[var(--color-faint)]">$ </span>
                {command}
              </code>
              <CopyButton value={command} />
            </div>
          ) : (
            <div className="mt-3">
              <Button variant="secondary" size="sm" onClick={create} disabled={connectCode.isPending}>
                <Terminal size={14} /> Copy the connect command
              </Button>
            </div>
          )}
          {connectCode.isError && (
            <p className="mt-2 text-[12px] text-[var(--color-danger)]">
              The server did not make a connect command. Try again.
            </p>
          )}
          <p className="mt-2.5 flex items-center gap-1.5 text-[12px] text-[var(--color-faint)]">
            <Terminal size={12} />
            {command
              ? `${copied ? "Copied. " : ""}The command works one time, in the next 15 minutes.`
              : "Each machine gets a credential of its own. You can disconnect a machine in the list of runtimes."}
          </p>
        </div>
      </div>
    </div>
  );
}

function RuntimeRow({ runtime }: { runtime: Runtime }) {
  const online = runtime.status === "online";
  const disconnect = useDisconnectMachine();
  const [confirming, setConfirming] = useState(false);
  return (
    <div className="flex items-center gap-3 px-4 py-3">
      <StatusDot online={online} />
      <Server size={15} className="shrink-0 text-[var(--color-faint)]" />
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <span className="truncate text-[13px] font-medium text-[var(--color-fg)]">
            {runtime.name || runtime.daemonId}
          </span>
          <span className="rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] font-medium uppercase tracking-wide text-[var(--color-muted)]">
            {runtime.provider}
          </span>
          {runtime.version && (
            <span className="font-mono text-[11px] text-[var(--color-faint)]">
              v{runtime.version}
            </span>
          )}
        </div>
      </div>
      <span
        className={cn(
          "text-[12px]",
          online ? "text-[var(--color-status-done)]" : "text-[var(--color-faint)]",
        )}
      >
        {online ? "online" : `last seen ${formatRelative(runtime.lastSeenAt)}`}
      </span>
      {runtime.connected && (
        <button
          type="button"
          disabled={disconnect.isPending}
          onClick={() => (confirming ? disconnect.mutate(runtime.daemonId) : setConfirming(true))}
          onBlur={() => setConfirming(false)}
          title="Revoke the credential of this machine. Its daemon stops working until you connect the machine again."
          className={cn(
            "shrink-0 rounded-[var(--radius-md)] border border-[var(--color-border)] px-2 py-1 text-[12px] transition-colors focus-ring",
            confirming
              ? "border-[var(--color-danger)] text-[var(--color-danger)]"
              : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)]",
          )}
        >
          {confirming ? "Disconnect this machine?" : "Disconnect"}
        </button>
      )}
    </div>
  );
}

/** What the agent does now, in words. */
function agentStatusText(agent: Agent): string {
  switch (agent.status) {
    case "archived":
      return "archived";
    case "offline":
      return "offline";
    case "working":
      return agent.queuedTasks > 0
        ? `working, ${agent.queuedTasks} queued`
        : `working on ${agent.runningTasks}`;
    default:
      return agent.queuedTasks > 0 ? `${agent.queuedTasks} queued` : "idle";
  }
}

function AgentCard({ agent, onOpen }: { agent: Agent; onOpen: () => void }) {
  const online = agent.runtimeStatus === "online";
  const archived = agent.status === "archived";
  return (
    <button
      onClick={onOpen}
      className={cn(
        "panel-raised rounded-[var(--radius-lg)] border border-[var(--color-border)] p-4 text-left transition-[border-color,transform] duration-150 hover:-translate-y-0.5 hover:border-[color-mix(in_srgb,var(--color-accent)_50%,transparent)] focus-ring",
        archived && "opacity-60",
      )}
    >
      <div className="flex items-start gap-3">
        <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-elevated)] text-[var(--color-accent)]">
          <Bot size={16} />
        </div>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <span className="truncate text-[13.5px] font-semibold text-[var(--color-fg-strong)]">
              {agent.name}
            </span>
            {!archived && <StatusDot online={online} />}
            <span
              className={cn(
                "ml-auto shrink-0 text-[11.5px]",
                agent.status === "working"
                  ? "text-[var(--color-accent)]"
                  : "text-[var(--color-faint)]",
              )}
            >
              {agentStatusText(agent)}
            </span>
          </div>
          {agent.description && (
            <p className="mt-0.5 line-clamp-2 text-[12.5px] leading-relaxed text-[var(--color-muted)]">
              {agent.description}
            </p>
          )}
          <div className="mt-2 flex flex-wrap items-center gap-1.5">
            <span className="inline-flex items-center gap-1 rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] font-medium uppercase tracking-wide text-[var(--color-muted)]">
              <Cpu size={11} /> {agent.provider}
            </span>
            {agent.runtimeName && (
              <span className="rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] text-[var(--color-faint)]">
                {agent.runtimeName}
              </span>
            )}
            {agent.visibility === "team" && (
              <span
                title="The owners and admins of the team can bind it"
                className="inline-flex items-center gap-1 rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] text-[var(--color-faint)]"
              >
                <Users size={11} /> shared with the team
              </span>
            )}
            {agent.model && (
              <span className="rounded-full border border-[var(--color-border)] px-1.5 py-px font-mono text-[10.5px] text-[var(--color-faint)]">
                {agent.model}
              </span>
            )}
            {agent.thinkingLevel && (
              <span className="rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] text-[var(--color-faint)]">
                thinking: {agent.thinkingLevel}
              </span>
            )}
            {agent.maxConcurrentTasks > 1 && (
              <span className="inline-flex items-center gap-1 rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] text-[var(--color-faint)]">
                <Layers size={11} /> {agent.maxConcurrentTasks} at a time
              </span>
            )}
            {agent.envKeys.length > 0 && (
              <span className="inline-flex items-center gap-1 rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] text-[var(--color-faint)]">
                <KeyRound size={11} /> {agent.envKeys.length} variable{agent.envKeys.length > 1 ? "s" : ""}
              </span>
            )}
          </div>
        </div>
      </div>
    </button>
  );
}

export function AgentsPage() {
  const runtimes = useRuntimes();
  const agents = useAllAgents();
  // undefined: closed. null: create. An id: edit that agent.
  const [editing, setEditing] = useState<string | null | undefined>(undefined);
  const [showArchived, setShowArchived] = useState(false);

  const runtimeList = runtimes.data ?? [];
  const everyAgent = agents.data ?? [];
  const agentList = everyAgent.filter((a) => !a.archivedAt);
  const archivedList = everyAgent.filter((a) => a.archivedAt);
  const editingAgent = editing ? (everyAgent.find((a) => a.id === editing) ?? null) : null;
  const loading = runtimes.isLoading || agents.isLoading;
  const hasAnything = runtimeList.length > 0 || agentList.length > 0;

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-3xl px-6 py-8">
        <header className="mb-6 flex items-start justify-between gap-4">
          <div>
            <h1 className="font-display text-[22px] font-medium tracking-tight text-[var(--color-fg-strong)]">
              Agents
            </h1>
            <p className="mt-1 text-[13px] text-[var(--color-muted)]">
              Coding agents exposed by the local daemons connected to your workspace.
            </p>
          </div>
          <Button
            variant="primary"
            size="sm"
            disabled={runtimeList.length === 0}
            title={runtimeList.length === 0 ? "Connect a runtime first" : undefined}
            onClick={() => setEditing(null)}
          >
            <Plus size={14} />
            New agent
          </Button>
        </header>

        {loading ? (
          <div className="flex h-40 items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
            <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
            Loading agents…
          </div>
        ) : (
          <div className="space-y-7">
            {/* Runtimes */}
            {runtimeList.length > 0 && (
              <section>
                <h2 className="mb-2 px-1 text-[11px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)]">
                  Runtimes
                </h2>
                <div className="panel-raised divide-y divide-[var(--color-hairline)] overflow-hidden rounded-[var(--radius-xl)] border border-[var(--color-border)]">
                  {runtimeList.map((r) => (
                    <RuntimeRow key={r.id} runtime={r} />
                  ))}
                </div>
              </section>
            )}

            {/* Agents */}
            {agentList.length > 0 && (
              <section>
                <h2 className="mb-2 px-1 text-[11px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)]">
                  Available agents
                </h2>
                <div className="grid gap-3 sm:grid-cols-2">
                  {agentList.map((a) => (
                    <AgentCard key={a.id} agent={a} onOpen={() => setEditing(a.id)} />
                  ))}
                </div>
              </section>
            )}

            {archivedList.length > 0 && (
              <section>
                <button
                  onClick={() => setShowArchived((v) => !v)}
                  aria-expanded={showArchived}
                  className="mb-2 px-1 text-[11px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)] transition-colors hover:text-[var(--color-muted)] focus-ring"
                >
                  {showArchived ? "Hide" : "Show"} archived agents ({archivedList.length})
                </button>
                {showArchived && (
                  <div className="grid gap-3 sm:grid-cols-2">
                    {archivedList.map((a) => (
                      <AgentCard key={a.id} agent={a} onOpen={() => setEditing(a.id)} />
                    ))}
                  </div>
                )}
              </section>
            )}

            {!hasAnything && (
              <div className="mb-2 flex animate-rise flex-col items-center gap-3 py-8 text-center">
                <div className="flex h-14 w-14 items-center justify-center rounded-[var(--radius-xl)] border border-[var(--color-border)] bg-[var(--color-panel)] text-[var(--color-faint)] shadow-[var(--shadow-md)]">
                  <Bot size={24} />
                </div>
                <div className="font-display text-[18px] font-medium text-[var(--color-fg-strong)]">
                  No agents connected yet
                </div>
                <p className="max-w-sm text-[13px] leading-relaxed text-[var(--color-faint)]">
                  Connect a machine to bring a coding agent online.
                </p>
              </div>
            )}

            <ConnectCard />
          </div>
        )}
      </div>
      <AgentModal
        open={editing !== undefined}
        onClose={() => setEditing(undefined)}
        agent={editingAgent}
        runtimes={runtimeList}
      />
    </div>
  );
}
