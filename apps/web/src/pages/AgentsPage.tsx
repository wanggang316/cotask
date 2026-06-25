import { Bot, Cpu, Plug, Server, Terminal } from "lucide-react";
import type { Agent, Runtime } from "@cotask/core";
import { useAgents, useRuntimes } from "@/hooks/queries";
import { CopyButton } from "@/components/ui/CopyButton";
import { formatRelative } from "@/lib/format";
import { cn } from "@/lib/cn";

const DAEMON_CMD = "cotask daemon start";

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

function ConnectCard() {
  return (
    <div className="panel-raised rounded-[var(--radius-xl)] border border-[var(--color-border)] p-5">
      <div className="flex items-start gap-3">
        <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-elevated)] text-[var(--color-accent)]">
          <Plug size={17} />
        </div>
        <div className="min-w-0 flex-1">
          <h3 className="text-[14px] font-semibold text-[var(--color-fg-strong)]">
            Connect a local agent
          </h3>
          <p className="mt-1 text-[13px] leading-relaxed text-[var(--color-muted)]">
            Run the cotask daemon on a machine with a coding CLI installed. It
            registers a runtime, auto-detects{" "}
            <span className="font-mono text-[12px] text-[var(--color-fg)]">claude</span> and{" "}
            <span className="font-mono text-[12px] text-[var(--color-fg)]">codex</span> on your
            PATH, and exposes them here as agents you can chat with.
          </p>
          <div className="mt-3 flex items-center gap-2">
            <code className="flex-1 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/60 px-3 py-2 font-mono text-[12.5px] text-[var(--color-fg)]">
              <span className="select-none text-[var(--color-faint)]">$ </span>
              {DAEMON_CMD}
            </code>
            <CopyButton value={DAEMON_CMD} />
          </div>
          <p className="mt-2.5 flex items-center gap-1.5 text-[12px] text-[var(--color-faint)]">
            <Terminal size={12} />
            Keep it running; the runtime drops to offline a few seconds after the
            daemon stops.
          </p>
        </div>
      </div>
    </div>
  );
}

function RuntimeRow({ runtime }: { runtime: Runtime }) {
  const online = runtime.status === "online";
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
    </div>
  );
}

function AgentCard({ agent }: { agent: Agent }) {
  const online = agent.runtimeStatus === "online";
  return (
    <div className="panel-raised rounded-[var(--radius-lg)] border border-[var(--color-border)] p-4">
      <div className="flex items-start gap-3">
        <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-elevated)] text-[var(--color-accent)]">
          <Bot size={16} />
        </div>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <span className="truncate text-[13.5px] font-semibold text-[var(--color-fg-strong)]">
              {agent.name}
            </span>
            <StatusDot online={online} />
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
          </div>
        </div>
      </div>
    </div>
  );
}

export function AgentsPage() {
  const runtimes = useRuntimes();
  const agents = useAgents();

  const runtimeList = runtimes.data ?? [];
  const agentList = agents.data ?? [];
  const loading = runtimes.isLoading || agents.isLoading;
  const hasAnything = runtimeList.length > 0 || agentList.length > 0;

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-3xl px-6 py-8">
        <header className="mb-6">
          <h1 className="font-display text-[22px] font-medium tracking-tight text-[var(--color-fg-strong)]">
            Agents
          </h1>
          <p className="mt-1 text-[13px] text-[var(--color-muted)]">
            Coding agents exposed by the local daemons connected to your workspace.
          </p>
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
                    <AgentCard key={a.id} agent={a} />
                  ))}
                </div>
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
                  Start a daemon on your machine to bring a coding agent online.
                </p>
              </div>
            )}

            <ConnectCard />
          </div>
        )}
      </div>
    </div>
  );
}
