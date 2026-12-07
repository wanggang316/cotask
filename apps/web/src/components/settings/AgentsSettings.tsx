import { useState, type ReactNode } from "react";
import {
  Bot,
  Check,
  Cpu,
  KeyRound,
  Layers,
  Pencil,
  Plug,
  Plus,
  Terminal,
  Users,
  X,
} from "lucide-react";
import { AgentIconTile } from "@/components/agents/AgentIcon";
import type { Agent, Runtime } from "@cotask/core";
import {
  useAllAgents,
  useConnectCode,
  useDisconnectMachine,
  useRenameMachine,
  useRuntimes,
} from "@/hooks/queries";
import { groupByMachine, type MachineGroup } from "@/lib/agents";
import { serverAddress } from "@/lib/api";
import { AgentModal } from "@/components/agents/AgentModal";
import { MachineIcon } from "@/components/machines/MachineIcon";
import { Button } from "@/components/ui/Button";
import { CopyButton } from "@/components/ui/CopyButton";
import { formatRelative } from "@/lib/format";
import { cn } from "@/lib/cn";
import { SectionHeader } from "@/components/settings/SettingsSection";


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

/** Installs the CLI from the Homebrew tap that each release of main updates. */
const INSTALL_COMMAND = "brew install wanggang316/tap/cotask";

/** One numbered step of connecting a machine. */
function ConnectStep({
  n,
  title,
  children,
}: {
  n: number;
  title: string;
  children: ReactNode;
}) {
  return (
    <li className="flex gap-3">
      <span className="mt-px flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-[var(--color-border)] text-[11px] font-medium tabular-nums text-[var(--color-muted)]">
        {n}
      </span>
      <div className="min-w-0 flex-1">
        <p className="mb-2 text-[13px] font-medium text-[var(--color-fg)]">{title}</p>
        {children}
      </div>
    </li>
  );
}

/** A shell command with its Copy button. */
function CommandLine({ command, testId }: { command: string; testId: string }) {
  return (
    <div className="flex items-center gap-2">
      <code
        data-testid={testId}
        className="min-w-0 flex-1 break-all rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/60 px-3 py-2 font-mono text-[12.5px] text-[var(--color-fg)]"
      >
        <span className="select-none text-[var(--color-faint)]">$ </span>
        {command}
      </code>
      <CopyButton value={command} />
    </div>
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
            Connect a machine with a coding CLI installed. The connect command connects
            the machine to this server, starts the agent daemon, and exposes{" "}
            <span className="font-mono text-[12px] text-[var(--color-fg)]">claude</span> and{" "}
            <span className="font-mono text-[12px] text-[var(--color-fg)]">codex</span> on your
            PATH here as agents. No password is necessary.
          </p>
          <ol className="mt-4 space-y-4">
            <ConnectStep n={1} title="Install the cotask CLI">
              <CommandLine command={INSTALL_COMMAND} testId="install-command" />
              <p className="mt-2 text-[12px] leading-relaxed text-[var(--color-faint)]">
                Homebrew on macOS or Linux. cotask tells you when a new version is out;
                update with{" "}
                <code className="font-mono text-[11.5px] text-[var(--color-muted)]">
                  cotask upgrade
                </code>
                , which runs{" "}
                <code className="font-mono text-[11.5px] text-[var(--color-muted)]">
                  brew upgrade
                </code>{" "}
                and restarts the daemon.
              </p>
            </ConnectStep>
            <ConnectStep n={2} title="Run the connect command on the machine">
              {command ? (
                <CommandLine command={command} testId="connect-command" />
              ) : (
                <Button variant="secondary" size="sm" onClick={create} disabled={connectCode.isPending}>
                  <Terminal size={14} /> Copy the connect command
                </Button>
              )}
              {connectCode.isError && (
                <p className="mt-2 text-[12px] text-[var(--color-danger)]">
                  The server did not make a connect command. Try again.
                </p>
              )}
              <p className="mt-2 text-[12px] leading-relaxed text-[var(--color-faint)]">
                {command
                  ? `${copied ? "Copied. " : ""}The command works one time, in the next 15 minutes.`
                  : "Each machine gets a credential of its own. You can rename or disconnect a machine in the list of machines."}
              </p>
            </ConnectStep>
          </ol>
        </div>
      </div>
    </div>
  );
}

/** The latest time that a runtime of the machine checked in. */
function lastSeen(runtimes: Runtime[]): string | null {
  let latest: string | null = null;
  for (const r of runtimes) {
    if (r.lastSeenAt && (!latest || r.lastSeenAt > latest)) latest = r.lastSeenAt;
  }
  return latest;
}

/** The name of a machine, which its owner can change in place. */
function MachineName({ group }: { group: MachineGroup }) {
  const rename = useRenameMachine();
  const [draft, setDraft] = useState<string | null>(null);
  const deviceName = group.runtimes.find((r) => r.deviceName)?.deviceName ?? "";
  const label = group.name || deviceName || group.daemonId;

  if (draft === null) {
    return (
      <div className="flex min-w-0 items-center gap-1.5">
        <span className="truncate text-[13.5px] font-semibold text-[var(--color-fg-strong)]">
          {label}
        </span>
        {group.mine && (
          <button
            type="button"
            onClick={() => setDraft(group.name)}
            title="Rename this machine"
            aria-label="Rename this machine"
            className="shrink-0 rounded-[var(--radius-sm)] p-0.5 text-[var(--color-faint)] transition-colors hover:text-[var(--color-fg)] focus-ring"
          >
            <Pencil size={12} />
          </button>
        )}
      </div>
    );
  }

  const save = () => {
    const name = draft.trim();
    if (name === group.name) {
      setDraft(null);
      return;
    }
    rename.mutate({ daemonId: group.daemonId, name }, { onSuccess: () => setDraft(null) });
  };
  return (
    <form
      className="flex min-w-0 flex-1 items-center gap-1.5"
      onSubmit={(e) => {
        e.preventDefault();
        save();
      }}
    >
      <input
        autoFocus
        value={draft}
        maxLength={80}
        placeholder={deviceName || "Machine name"}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => e.key === "Escape" && setDraft(null)}
        className="min-w-0 flex-1 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-panel)] px-2 py-1 text-[13px] text-[var(--color-fg)] focus-ring"
      />
      <button
        type="submit"
        disabled={rename.isPending}
        title="Save"
        aria-label="Save the name"
        className="shrink-0 rounded-[var(--radius-sm)] p-1 text-[var(--color-accent)] hover:bg-[var(--color-elevated)] focus-ring"
      >
        <Check size={14} />
      </button>
      <button
        type="button"
        onClick={() => setDraft(null)}
        title="Cancel"
        aria-label="Cancel"
        className="shrink-0 rounded-[var(--radius-sm)] p-1 text-[var(--color-faint)] hover:bg-[var(--color-elevated)] focus-ring"
      >
        <X size={14} />
      </button>
      {rename.isError && (
        <span className="text-[11.5px] text-[var(--color-danger)]">
          {(rename.error as Error).message}
        </span>
      )}
    </form>
  );
}

/** One machine: its agent CLIs, and the agents that run on it. */
function MachineSection({
  group,
  onOpen,
}: {
  group: MachineGroup;
  onOpen: (agentId: string) => void;
}) {
  const disconnect = useDisconnectMachine();
  const [confirming, setConfirming] = useState(false);
  const connected = group.runtimes.some((r) => r.connected);
  return (
    <section className="panel-raised overflow-hidden rounded-[var(--radius-xl)] border border-[var(--color-border)]">
      <div className="flex items-center gap-3 border-b border-[var(--color-hairline)] px-4 py-3">
        <StatusDot online={group.online} />
        <MachineIcon kind={group.kind} os={group.os} className="text-[var(--color-faint)]" />
        <div className="min-w-0 flex-1">
          <MachineName group={group} />
          {group.runtimes.length > 0 ? (
            <div className="mt-1 flex flex-wrap items-center gap-1.5">
              {group.runtimes.map((r) => (
                <span
                  key={r.id}
                  title={r.status === "online" ? "online" : `last seen ${formatRelative(r.lastSeenAt)}`}
                  className={cn(
                    "rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] font-medium uppercase tracking-wide",
                    r.status === "online" ? "text-[var(--color-muted)]" : "text-[var(--color-faint)] opacity-70",
                  )}
                >
                  {r.provider}
                  {r.version && (
                    <span className="ml-1 font-mono normal-case tracking-normal text-[var(--color-faint)]">
                      v{r.version}
                    </span>
                  )}
                </span>
              ))}
            </div>
          ) : (
            <div className="mt-0.5 text-[11.5px] text-[var(--color-faint)]">Shared with the team</div>
          )}
        </div>
        {group.mine && (
          <span
            className={cn(
              "shrink-0 text-[12px]",
              group.online ? "text-[var(--color-status-done)]" : "text-[var(--color-faint)]",
            )}
          >
            {group.online ? "online" : `last seen ${formatRelative(lastSeen(group.runtimes))}`}
          </span>
        )}
        {connected && (
          <button
            type="button"
            disabled={disconnect.isPending}
            onClick={() => (confirming ? disconnect.mutate(group.daemonId) : setConfirming(true))}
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
      {group.agents.length > 0 ? (
        <div className="grid gap-3 p-3 sm:grid-cols-2">
          {group.agents.map((a) => (
            <AgentCard key={a.id} agent={a} onOpen={() => onOpen(a.id)} />
          ))}
        </div>
      ) : (
        <p className="px-4 py-3 text-[12.5px] text-[var(--color-faint)]">
          No agents on this machine.
        </p>
      )}
    </section>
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

function AgentCard({
  agent,
  onOpen,
  showMachine = false,
}: {
  agent: Agent;
  onOpen: () => void;
  /** Name the machine on the card, where no machine group around it does. */
  showMachine?: boolean;
}) {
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
        <AgentIconTile provider={agent.provider} size={16} className="h-8 w-8" />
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
            {showMachine && agent.runtimeName && (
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

/** The agents of the team and the machines they run on, in Settings. */
export function AgentsSettings() {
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
  const machines = groupByMachine(runtimeList, agentList);
  const loading = runtimes.isLoading || agents.isLoading;
  const hasAnything = runtimeList.length > 0 || agentList.length > 0;

  return (
    <>
      <SectionHeader
        title="Agents"
        description="Coding agents exposed by the local daemons connected to your workspace."
        action={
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
        }
      />

        {loading ? (
          <div className="flex h-40 items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
            <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
            Loading agents…
          </div>
        ) : (
          <div className="space-y-7">
            {/* Machines, each with the agents that run on it */}
            {machines.length > 0 && (
              <div className="space-y-4">
                <h2 className="px-1 text-[11px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)]">
                  Machines
                </h2>
                {machines.map((g) => (
                  <MachineSection key={g.daemonId} group={g} onOpen={setEditing} />
                ))}
              </div>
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
                      <AgentCard key={a.id} agent={a} onOpen={() => setEditing(a.id)} showMachine />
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
                <div className="font-display text-[18px] font-semibold text-[var(--color-fg-strong)]">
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
      <AgentModal
        open={editing !== undefined}
        onClose={() => setEditing(undefined)}
        agent={editingAgent}
        runtimes={runtimeList}
      />
    </>
  );
}
