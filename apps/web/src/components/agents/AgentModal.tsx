import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Archive, Eye, EyeOff, Plus, RotateCcw, Trash2 } from "lucide-react";
import type { Agent, AgentInput, AgentJob, AgentVisibility, Runtime } from "@cotask/core";
import { Modal } from "@/components/ui/Modal";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input, Textarea } from "@/components/ui/Field";
import {
  useAgentEnv,
  useAgentJobs,
  useAgentUsage,
  useCancelAgentJobs,
  useCreateAgent,
  useSetAgentArchived,
  useSetAgentEnv,
  useUpdateAgent,
} from "@/hooks/queries";
import { useUIStore } from "@/store/useUIStore";
import { formatRelative } from "@/lib/format";
import { cn } from "@/lib/cn";
import { teamPath, useTeam, useTeamPath } from "@/team/TeamScope";
import { useAuth } from "@/auth/AuthContext";

type Tab = "settings" | "environment" | "activity";

const selectCls =
  "h-8 w-full rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[13px] text-[var(--color-fg)] focus-ring";

interface Form {
  name: string;
  description: string;
  runtimeId: string;
  model: string;
  thinkingLevel: string;
  customArgs: string;
  maxConcurrentTasks: string;
  instructions: string;
  visibility: AgentVisibility;
}

function formOf(agent: Agent | null, runtimes: Runtime[]): Form {
  return {
    name: agent?.name ?? "",
    description: agent?.description ?? "",
    runtimeId: agent?.runtimeId ?? runtimes[0]?.id ?? "",
    model: agent?.model ?? "",
    thinkingLevel: agent?.thinkingLevel ?? "",
    customArgs: (agent?.customArgs ?? []).join("\n"),
    maxConcurrentTasks: String(agent?.maxConcurrentTasks ?? 1),
    instructions: agent?.instructions ?? "",
    visibility: agent?.visibility ?? "private",
  };
}

/**
 * Creates an agent, or edits one: its settings, its environment variables
 * and its activity. An agent is archived, not deleted, so that the rooms
 * that show its work stay readable.
 */
export function AgentModal({
  open,
  onClose,
  agent,
  runtimes,
}: {
  open: boolean;
  onClose: () => void;
  /** Null creates an agent. */
  agent: Agent | null;
  runtimes: Runtime[];
}) {
  const [tab, setTab] = useState<Tab>("settings");
  const [form, setForm] = useState<Form>(formOf(agent, runtimes));
  const createAgent = useCreateAgent();
  const updateAgent = useUpdateAgent();
  const setArchived = useSetAgentArchived();
  const { user } = useAuth();
  // An owner or an admin edits the agents of other members too. Such an
  // agent stays on the machine of its owner.
  const mine = !agent || agent.ownerId === user?.id;

  // The form follows the agent that the modal opens for, not its refreshes.
  const agentId = agent?.id ?? null;
  useEffect(() => {
    if (!open) return;
    setTab("settings");
    setForm(formOf(agent, runtimes));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, agentId]);

  function patch<K extends keyof Form>(key: K, value: Form[K]) {
    setForm((f) => ({ ...f, [key]: value }));
  }

  const busy = createAgent.isPending || updateAgent.isPending || setArchived.isPending;
  const error = createAgent.error ?? updateAgent.error ?? setArchived.error;
  const archived = !!agent?.archivedAt;

  function save() {
    const input: AgentInput = {
      name: form.name.trim(),
      description: form.description,
      model: form.model.trim(),
      thinkingLevel: form.thinkingLevel.trim(),
      customArgs: form.customArgs
        .split("\n")
        .map((a) => a.trim())
        .filter(Boolean),
      maxConcurrentTasks: Number(form.maxConcurrentTasks) || 1,
      instructions: form.instructions,
    };
    // The runtime and the visibility belong to the owner of the agent: an
    // owner or an admin of the team who edits it leaves them as they are.
    if (mine) {
      input.runtimeId = form.runtimeId;
      input.visibility = form.visibility;
    }
    if (agent) updateAgent.mutate({ id: agent.id, input }, { onSuccess: onClose });
    else createAgent.mutate({ ...input, name: form.name.trim(), runtimeId: form.runtimeId }, { onSuccess: onClose });
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      width="max-w-2xl"
      title={agent ? agent.name : "New agent"}
      footer={
        tab === "settings" ? (
          <div className="flex w-full items-center justify-between">
            <div>
              {agent && (
                <Button
                  variant={archived ? "secondary" : "danger"}
                  size="sm"
                  disabled={busy}
                  onClick={() =>
                    setArchived.mutate({ id: agent.id, archived: !archived }, { onSuccess: onClose })
                  }
                >
                  {archived ? <RotateCcw size={13} /> : <Archive size={13} />}
                  {archived ? "Restore" : "Archive"}
                </Button>
              )}
            </div>
            <div className="flex items-center gap-2">
              <Button variant="ghost" onClick={onClose} disabled={busy}>
                Cancel
              </Button>
              <Button
                variant="primary"
                onClick={save}
                disabled={busy || !form.name.trim() || !form.runtimeId}
              >
                {agent ? "Save changes" : "Create agent"}
              </Button>
            </div>
          </div>
        ) : undefined
      }
    >
      {agent && (
        <div role="tablist" className="mb-4 flex gap-1 border-b border-[var(--color-hairline)]">
          {(["settings", "environment", "activity"] as Tab[]).map((t) => (
            <button
              key={t}
              role="tab"
              aria-selected={tab === t}
              onClick={() => setTab(t)}
              className={cn(
                "-mb-px border-b-2 px-2.5 pb-2 text-[13px] capitalize transition-colors focus-ring",
                tab === t
                  ? "border-[var(--color-accent)] font-medium text-[var(--color-fg-strong)]"
                  : "border-transparent text-[var(--color-muted)] hover:text-[var(--color-fg)]",
              )}
            >
              {t}
            </button>
          ))}
        </div>
      )}

      {tab === "settings" && (
        <div className="space-y-3">
          <div className="grid grid-cols-2 gap-3">
            <div>
              <FieldLabel>Name</FieldLabel>
              <Input
                autoFocus={!agent}
                value={form.name}
                onChange={(e) => patch("name", e.target.value)}
                placeholder="Reviewer"
              />
            </div>
            <div>
              <FieldLabel>Runtime</FieldLabel>
              {mine ? (
                <select
                  value={form.runtimeId}
                  onChange={(e) => patch("runtimeId", e.target.value)}
                  className={selectCls}
                >
                  {runtimes.length === 0 && <option value="">No runtime is connected</option>}
                  {runtimes.map((r) => (
                    <option key={r.id} value={r.id}>
                      {r.provider} on {r.name || r.daemonId}
                      {r.status === "online" ? "" : " (offline)"}
                    </option>
                  ))}
                </select>
              ) : (
                <p className="flex h-8 items-center text-[13px] text-[var(--color-muted)]">
                  {agent?.provider} on {agent?.runtimeName || agent?.daemonId}, the machine of its owner
                </p>
              )}
            </div>
          </div>
          <div>
            <FieldLabel>Who can bind it to the work of the team</FieldLabel>
            {mine ? (
              <select
                value={form.visibility}
                onChange={(e) => patch("visibility", e.target.value as AgentVisibility)}
                aria-label="Visibility"
                className={selectCls}
              >
                <option value="private">Only me</option>
                <option value="team">Me, and the owners and admins of the team</option>
              </select>
            ) : (
              <p className="flex h-8 items-center text-[13px] text-[var(--color-muted)]" aria-label="Visibility">
                {form.visibility === "team" ? "Its owner, and the owners and admins of the team" : "Only its owner"}
              </p>
            )}
            <p className="mt-1 text-[11px] text-[var(--color-faint)]">
              {mine
                ? "A task always runs on the machine of the owner of the agent."
                : "Only the owner of the agent changes this. A task always runs on the machine of its owner."}
            </p>
          </div>
          <div>
            <FieldLabel>Description</FieldLabel>
            <Input
              value={form.description}
              onChange={(e) => patch("description", e.target.value)}
              placeholder="What this agent is for"
            />
          </div>
          <div className="grid grid-cols-3 gap-3">
            <div>
              <FieldLabel>Model</FieldLabel>
              <Input
                value={form.model}
                onChange={(e) => patch("model", e.target.value)}
                placeholder="CLI default"
                className="font-mono text-[12px]"
              />
            </div>
            <div>
              <FieldLabel>Thinking level</FieldLabel>
              <Input
                value={form.thinkingLevel}
                onChange={(e) => patch("thinkingLevel", e.target.value)}
                placeholder="CLI default"
              />
            </div>
            <div>
              <FieldLabel>Turns at a time</FieldLabel>
              <Input
                type="number"
                min={1}
                max={16}
                value={form.maxConcurrentTasks}
                onChange={(e) => patch("maxConcurrentTasks", e.target.value)}
              />
            </div>
          </div>
          <div>
            <FieldLabel>Instructions</FieldLabel>
            <Textarea
              value={form.instructions}
              onChange={(e) => patch("instructions", e.target.value)}
              rows={7}
              placeholder="Added to the system prompt of every turn of this agent."
            />
          </div>
          <div>
            <FieldLabel>CLI arguments, one for each line</FieldLabel>
            <Textarea
              value={form.customArgs}
              onChange={(e) => patch("customArgs", e.target.value)}
              rows={2}
              className="font-mono text-[12px]"
              spellCheck={false}
            />
          </div>
          {error && (
            <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
              {error.message}
            </div>
          )}
        </div>
      )}

      {agent && tab === "environment" && <EnvironmentTab agent={agent} />}
      {agent && tab === "activity" && <ActivityTab agent={agent} onNavigate={onClose} />}
    </Modal>
  );
}

interface EnvRow {
  name: string;
  value: string;
}

function EnvironmentTab({ agent }: { agent: Agent }) {
  const env = useAgentEnv(agent.id);
  const setEnv = useSetAgentEnv(agent.id);
  const [rows, setRows] = useState<EnvRow[] | null>(null);
  const [reveal, setReveal] = useState(false);

  // Load once: later refreshes must not overwrite what the person types.
  useEffect(() => {
    if (rows === null && env.data) {
      setRows(Object.entries(env.data).map(([name, value]) => ({ name, value })));
    }
  }, [env.data, rows]);

  const list = rows ?? [];
  function update(i: number, next: Partial<EnvRow>) {
    setRows(list.map((r, j) => (j === i ? { ...r, ...next } : r)));
  }

  function save() {
    const out: Record<string, string> = {};
    for (const r of list) {
      if (r.name.trim()) out[r.name.trim()] = r.value;
    }
    setEnv.mutate(out);
  }

  return (
    <div className="space-y-3">
      <p className="text-[12.5px] leading-relaxed text-[var(--color-muted)]">
        These variables are set for every turn of this agent, for example a token for{" "}
        <span className="font-mono text-[12px] text-[var(--color-fg)]">gh</span>. The values are stored on
        the server and are shown only here.
      </p>
      {env.isLoading ? (
        <div className="text-[12.5px] text-[var(--color-faint)]">Loading…</div>
      ) : (
        <div className="space-y-2">
          {list.map((row, i) => (
            <div key={i} className="flex items-center gap-2">
              <Input
                value={row.name}
                onChange={(e) => update(i, { name: e.target.value })}
                placeholder="NAME"
                aria-label="Variable name"
                className="w-52 font-mono text-[12px]"
                spellCheck={false}
              />
              <Input
                type={reveal ? "text" : "password"}
                value={row.value}
                onChange={(e) => update(i, { value: e.target.value })}
                placeholder="value"
                aria-label={`Value of ${row.name || "the variable"}`}
                className="flex-1 font-mono text-[12px]"
                autoComplete="off"
                spellCheck={false}
              />
              <button
                onClick={() => setRows(list.filter((_, j) => j !== i))}
                aria-label={`Remove ${row.name || "the variable"}`}
                className="rounded-[var(--radius-sm)] p-1.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-danger)] focus-ring"
              >
                <Trash2 size={14} />
              </button>
            </div>
          ))}
          {list.length === 0 && (
            <div className="text-[12.5px] text-[var(--color-faint)]">This agent has no variables.</div>
          )}
        </div>
      )}
      <div className="flex items-center gap-2">
        <Button variant="secondary" size="sm" onClick={() => setRows([...list, { name: "", value: "" }])}>
          <Plus size={13} />
          Add variable
        </Button>
        <Button variant="ghost" size="sm" onClick={() => setReveal((v) => !v)}>
          {reveal ? <EyeOff size={13} /> : <Eye size={13} />}
          {reveal ? "Hide values" : "Show values"}
        </Button>
        <Button
          variant="primary"
          size="sm"
          className="ml-auto"
          disabled={setEnv.isPending || rows === null}
          onClick={save}
        >
          Save variables
        </Button>
      </div>
      {setEnv.error && <p className="text-[12px] text-[var(--color-danger-fg)]">{setEnv.error.message}</p>}
      {setEnv.isSuccess && !setEnv.error && (
        <p className="text-[12px] text-[var(--color-status-done)]">Saved.</p>
      )}
    </div>
  );
}

function compact(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

const JOB_COLOR: Record<string, string> = {
  queued: "var(--color-faint)",
  dispatched: "var(--color-accent)",
  running: "var(--color-accent)",
  completed: "var(--color-status-done)",
  failed: "var(--color-danger-fg)",
  cancelled: "var(--color-muted)",
};

function ActivityTab({ agent, onNavigate }: { agent: Agent; onNavigate: () => void }) {
  const path = useTeamPath();
  const currentSlug = useTeam().slug;
  const jobs = useAgentJobs(agent.id);
  const usage = useAgentUsage(agent.id);
  const cancel = useCancelAgentJobs(agent.id);
  const openRoom = useUIStore((s) => s.openRoom);
  const navigate = useNavigate();
  const active = agent.runningTasks + agent.queuedTasks;
  const u = usage.data;

  function open(job: AgentJob) {
    if (job.taskId && job.team && job.team.slug !== currentSlug) {
      // The room of a task of another team opens in that team.
      navigate(`${teamPath(job.team.slug)}?room=${encodeURIComponent(job.taskId)}`);
    } else if (job.taskId) {
      openRoom(job.taskId);
      navigate(path());
    } else if (job.chatSessionId) {
      navigate(path(`/chat/${job.chatSessionId}`));
    } else {
      return;
    }
    onNavigate();
  }

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-4 gap-2">
        {[
          ["Turns", u ? String(u.turns) : "–"],
          ["Completed", u ? String(u.completed) : "–"],
          ["Failed", u ? String(u.failed) : "–"],
          ["Tokens in / out", u ? `${compact(u.inputTokens)} / ${compact(u.outputTokens)}` : "–"],
        ].map(([label, value]) => (
          <div
            key={label}
            className="rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2"
          >
            <div className="text-[10.5px] font-medium uppercase tracking-[0.04em] text-[var(--color-faint)]">
              {label}
            </div>
            <div className="mt-0.5 text-[15px] font-semibold tabular-nums text-[var(--color-fg-strong)]">
              {value}
            </div>
          </div>
        ))}
      </div>
      <div className="flex items-center justify-between gap-2">
        <span className="text-[11px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)]">
          Last {u?.days ?? 30} days above. Latest turns below.
        </span>
        <Button variant="danger" size="sm" disabled={active === 0 || cancel.isPending} onClick={() => cancel.mutate()}>
          Stop all ({active})
        </Button>
      </div>
      <div className="max-h-72 divide-y divide-[var(--color-hairline)] overflow-y-auto rounded-[var(--radius-lg)] border border-[var(--color-border)]">
        {(jobs.data ?? []).length === 0 ? (
          <div className="px-3 py-4 text-[12.5px] text-[var(--color-faint)]">
            {jobs.isLoading ? "Loading…" : "This agent has not run a turn yet."}
          </div>
        ) : (
          (jobs.data ?? []).map((job) => (
            <button
              key={job.id}
              onClick={() => open(job)}
              className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-[12.5px] transition-colors hover:bg-[var(--color-elevated)]/55 focus-ring"
            >
              <span className="w-[72px] shrink-0" style={{ color: JOB_COLOR[job.status] ?? "var(--color-muted)" }}>
                {job.status}
              </span>
              <span className="w-[58px] shrink-0 truncate font-mono text-[11.5px] text-[var(--color-faint)]">
                {job.taskIdentifier || "chat"}
              </span>
              <span className="min-w-0 flex-1 truncate text-[var(--color-fg)]">
                {job.taskTitle || "Chat turn"}
                {job.role && <span className="ml-2 text-[var(--color-faint)]">{job.role}</span>}
              </span>
              {(job.inputTokens > 0 || job.outputTokens > 0) && (
                <span className="shrink-0 font-mono text-[11px] tabular-nums text-[var(--color-faint)]">
                  {compact(job.inputTokens)} / {compact(job.outputTokens)}
                </span>
              )}
              <span className="w-[68px] shrink-0 text-right text-[11px] text-[var(--color-faint)]">
                {formatRelative(job.createdAt)}
              </span>
            </button>
          ))
        )}
      </div>
      {cancel.error && <p className="text-[12px] text-[var(--color-danger-fg)]">{cancel.error.message}</p>}
    </div>
  );
}
