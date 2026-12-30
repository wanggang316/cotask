import { useEffect, useMemo, useState } from "react";
import { Archive, Pause, Play, Plus, Trash2, Zap } from "lucide-react";
import { DEFAULT_SCHEDULE_TITLE, type Schedule, type ScheduleMode, type ScheduleRun } from "@cotask/core";
import { Modal } from "@/components/ui/Modal";
import { Drawer } from "@/components/ui/Drawer";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input, Textarea } from "@/components/ui/Field";
import { useAgents, useProjects } from "@/hooks/queries";
import { useAuth } from "@/auth/AuthContext";
import { useProjectStates } from "@/hooks/roomQueries";
import { usePermissions } from "@/hooks/teamQueries";
import {
  useArchiveSchedule,
  useCreateSchedule,
  useCronPreview,
  useRunSchedule,
  useScheduleRuns,
  useUpdateSchedule,
} from "@/hooks/scheduleQueries";
import {
  FREQUENCIES,
  WEEKDAYS,
  formatInZone,
  fromCron,
  knownZones,
  newTrigger,
  toCron,
  type Frequency,
  type TriggerForm,
} from "@/lib/schedule";
import { useNavigate } from "react-router-dom";
import { useUIStore } from "@/store/useUIStore";
import { useTeamPath } from "@/team/TeamScope";
import { cn } from "@/lib/cn";
import { RunStatusBadge } from "./RunStatusBadge";

const selectCls =
  "h-8 w-full rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[13px] text-[var(--color-fg)] focus-ring";

interface Form {
  name: string;
  projectId: string;
  mode: ScheduleMode;
  instructions: string;
  initialStateId: string;
  titleTemplate: string;
  agentId: string;
  precheckCmd: string;
  runsIn: string;
  resultsTo: string;
  triggers: TriggerForm[];
}

function formOf(s: Schedule | null, projectId: string): Form {
  return {
    name: s?.name ?? "",
    projectId: s?.projectId ?? projectId,
    mode: s?.mode ?? "create_task",
    instructions: s?.instructions ?? "",
    initialStateId: s?.initialStateId ?? "",
    titleTemplate: s?.titleTemplate ?? "",
    agentId: s?.agentId ?? "",
    precheckCmd: s?.precheckCmd ?? "",
    runsIn: s?.runsIn ?? "channel",
    resultsTo: s?.resultsTo ?? "channel",
    triggers: s ? s.triggers.map((t) => fromCron(t.cron, t.timezone, t.enabled)) : [newTrigger()],
  };
}

function isShellPrecheckCmd(cmd: string): boolean {
  const c = cmd.trim();
  return c !== "" && !c.startsWith("builtin:");
}

/** A value that follows another after it stops changing for a moment. */
function useDebounced<T>(value: T, ms = 300): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const id = setTimeout(() => setV(value), ms);
    return () => clearTimeout(id);
  }, [value, ms]);
  return v;
}

function TriggerRow({
  index,
  trigger,
  onChange,
  onRemove,
  canRemove,
}: {
  index: number;
  trigger: TriggerForm;
  onChange: (t: TriggerForm) => void;
  onRemove: () => void;
  canRemove: boolean;
}) {
  const cron = useDebounced(toCron(trigger));
  const zone = useDebounced(trigger.timezone.trim());
  const preview = useCronPreview(cron, zone);
  const n = index + 1;
  const set = <K extends keyof TriggerForm>(key: K, value: TriggerForm[K]) => onChange({ ...trigger, [key]: value });

  function setFrequency(f: Frequency) {
    // Custom starts from the expression of the preset, to edit it.
    onChange({ ...trigger, frequency: f, cron: f === "custom" ? toCron(trigger) : trigger.cron });
  }

  return (
    <div className="rounded-[var(--radius-lg)] border border-[var(--color-border)] p-3">
      <div className="flex flex-wrap items-end gap-2">
        <div className="min-w-[150px] flex-1">
          <FieldLabel>Repeat</FieldLabel>
          <select
            aria-label={`Repeat of trigger ${n}`}
            value={trigger.frequency}
            onChange={(e) => setFrequency(e.target.value as Frequency)}
            className={selectCls}
          >
            {FREQUENCIES.map((f) => (
              <option key={f.value} value={f.value}>
                {f.label}
              </option>
            ))}
          </select>
        </div>
        {trigger.frequency === "weekly" && (
          <div className="w-[130px]">
            <FieldLabel>On</FieldLabel>
            <select
              aria-label={`Day of trigger ${n}`}
              value={trigger.weekday}
              onChange={(e) => set("weekday", Number(e.target.value))}
              className={selectCls}
            >
              {WEEKDAYS.map((d, i) => (
                <option key={d} value={i}>
                  {d}
                </option>
              ))}
            </select>
          </div>
        )}
        {(trigger.frequency === "daily" || trigger.frequency === "weekdays" || trigger.frequency === "weekly") && (
          <div className="w-[110px]">
            <FieldLabel>At</FieldLabel>
            <Input
              type="time"
              aria-label={`Time of trigger ${n}`}
              value={trigger.time}
              onChange={(e) => set("time", e.target.value)}
            />
          </div>
        )}
        {trigger.frequency === "hourly" && (
          <div className="w-[110px]">
            <FieldLabel>Minute</FieldLabel>
            <Input
              type="number"
              min={0}
              max={59}
              aria-label={`Minute of trigger ${n}`}
              value={trigger.minute}
              onChange={(e) => set("minute", Math.max(0, Math.min(59, Number(e.target.value) || 0)))}
            />
          </div>
        )}
        {trigger.frequency === "custom" && (
          <div className="min-w-[150px] flex-1">
            <FieldLabel>Cron expression</FieldLabel>
            <Input
              aria-label={`Cron of trigger ${n}`}
              value={trigger.cron}
              onChange={(e) => set("cron", e.target.value)}
              placeholder="0 9 * * 1-5"
              className="font-mono text-[12px]"
              spellCheck={false}
            />
          </div>
        )}
        <div className="min-w-[170px] flex-1">
          <FieldLabel>Time zone</FieldLabel>
          <Input
            aria-label={`Time zone of trigger ${n}`}
            list="cotask-time-zones"
            value={trigger.timezone}
            onChange={(e) => set("timezone", e.target.value)}
            spellCheck={false}
          />
        </div>
        <label className="flex h-8 items-center gap-1.5 text-[12.5px] text-[var(--color-muted)]">
          <input
            type="checkbox"
            checked={trigger.enabled}
            onChange={(e) => set("enabled", e.target.checked)}
            aria-label={`Trigger ${n} is on`}
          />
          On
        </label>
        {canRemove && (
          <Button variant="ghost" size="icon" aria-label={`Remove trigger ${n}`} onClick={onRemove}>
            <Trash2 size={13} />
          </Button>
        )}
      </div>
      <div className="mt-2 text-[11.5px]" aria-label={`Next runs of trigger ${n}`}>
        {preview.error ? (
          <span className="text-[var(--color-danger-fg)]">{preview.error.message}</span>
        ) : preview.data ? (
          <span className="text-[var(--color-faint)]">
            Next: {preview.data.map((t) => formatInZone(t, zone || undefined)).join(" · ")}
          </span>
        ) : (
          <span className="text-[var(--color-faint)]">&nbsp;</span>
        )}
      </div>
    </div>
  );
}

function RunRow({
  run,
  timezone,
  onOpen,
  inPlace,
}: {
  run: ScheduleRun;
  timezone?: string;
  onOpen: () => void;
  /** Opens the room over the current page instead of on the issues page. */
  inPlace?: boolean;
}) {
  const openRoom = useUIStore((s) => s.openRoom);
  const navigate = useNavigate();
  const path = useTeamPath();
  const at = run.plannedAt ?? run.createdAt;
  return (
    <li className="flex items-center gap-3 px-3 py-2 text-[12.5px]">
      <span className="w-[150px] shrink-0 text-[var(--color-muted)]">{formatInZone(at, timezone)}</span>
      <span className="w-[56px] shrink-0 text-[var(--color-faint)]">{run.source === "manual" ? "by hand" : "on time"}</span>
      <RunStatusBadge status={run.status} />
      {run.taskId && run.taskIdentifier ? (
        <button
          onClick={() => {
            // The room of a task opens on the page of the issues, or over
            // the page of the project.
            openRoom(run.taskId as string);
            if (!inPlace) navigate(path());
            onOpen();
          }}
          className="font-mono text-[11.5px] text-[var(--color-accent)] hover:underline focus-ring"
        >
          {run.taskIdentifier}
        </button>
      ) : null}
      {run.reason && <span className="min-w-0 flex-1 truncate text-[var(--color-faint)]">{run.reason}</span>}
    </li>
  );
}

/**
 * Creates a schedule, or edits one: its name, project, instructions, the
 * state and title of its tasks, and its triggers. An existing schedule also
 * shows its last runs and can run now, pause, resume and be archived. The
 * form starts from the schedule when the modal mounts, so the page gives the
 * modal a new key each time it opens.
 */
export function ScheduleModal({
  schedule,
  defaultProjectId,
  onClose,
  drawer = false,
}: {
  /** Null creates a schedule. */
  schedule: Schedule | null;
  defaultProjectId: string;
  onClose: () => void;
  /** Shows the schedule in a drawer from the right, over the page. */
  drawer?: boolean;
}) {
  const [form, setForm] = useState<Form>(() => formOf(schedule, defaultProjectId));
  const [notice, setNotice] = useState<string | null>(null);
  const { user } = useAuth();
  const projects = useProjects();
  const agents = useAgents();
  const states = useProjectStates(form.projectId || null);
  const runs = useScheduleRuns(schedule?.id ?? null);
  const createSchedule = useCreateSchedule();
  const updateSchedule = useUpdateSchedule();
  const archiveSchedule = useArchiveSchedule();
  const runSchedule = useRunSchedule();
  const { canManageCreated } = usePermissions();
  const readOnly = !!schedule && !canManageCreated(schedule.createdBy);
  const zones = useMemo(knownZones, []);

  const activeProjects = (projects.data ?? []).filter((p) => p.status === "active" || p.id === form.projectId);
  const ownedAgents = (agents.data ?? []).filter((a) => !a.archivedAt && a.ownerId === user?.id);
  const isShellPrecheck = isShellPrecheckCmd(form.precheckCmd);
  const busy = createSchedule.isPending || updateSchedule.isPending || archiveSchedule.isPending || runSchedule.isPending;
  const error = createSchedule.error ?? updateSchedule.error ?? archiveSchedule.error ?? runSchedule.error;

  function patch<K extends keyof Form>(key: K, value: Form[K]) {
    setForm((f) => ({ ...f, [key]: value }));
  }

  function setTrigger(i: number, t: TriggerForm) {
    setForm((f) => ({ ...f, triggers: f.triggers.map((x, j) => (j === i ? t : x)) }));
  }

  const valid =
    form.name.trim() !== "" &&
    form.projectId !== "" &&
    form.triggers.length > 0 &&
    (!isShellPrecheck || form.agentId !== "");

  function save() {
    const triggers = form.triggers.map((t) => ({ cron: toCron(t), timezone: t.timezone.trim(), enabled: t.enabled }));
    const input = {
      name: form.name.trim(),
      instructions: form.instructions,
      initialStateId: form.initialStateId || null,
      titleTemplate: form.titleTemplate.trim(),
      agentId: isShellPrecheck ? form.agentId || null : null,
      precheckCmd: form.precheckCmd.trim(),
      runsIn: form.runsIn,
      resultsTo: form.resultsTo,
      triggers,
    };
    if (schedule) updateSchedule.mutate({ id: schedule.id, input }, { onSuccess: onClose });
    else createSchedule.mutate({ ...input, projectId: form.projectId, mode: form.mode }, { onSuccess: onClose });
  }

  function runNow() {
    if (!schedule) return;
    setNotice(null);
    runSchedule.mutate(schedule.id, {
      onSuccess: (run) => {
        void runs.refetch();
        setNotice(
          run.taskIdentifier
            ? `Created ${run.taskIdentifier}.`
            : schedule.mode === "run_only" && run.status === "completed"
              ? "The bot of the project is woken."
              : `The run was ${run.status}${run.reason ? `: ${run.reason}` : "."}`,
        );
      },
    });
  }

  const paused = schedule?.status === "paused";
  const Shell = drawer ? Drawer : Modal;
  const zone = schedule?.triggers[0]?.timezone;

  return (
    <Shell
      open
      onClose={onClose}
      width={drawer ? "max-w-2xl" : "max-w-3xl"}
      title={schedule ? schedule.name : "New schedule"}
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            {schedule && !readOnly && (
              <>
                <Button variant="secondary" size="sm" disabled={busy} onClick={runNow}>
                  <Zap size={13} />
                  Run now
                </Button>
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={busy}
                  onClick={() =>
                    updateSchedule.mutate({ id: schedule.id, input: { status: paused ? "active" : "paused" } }, { onSuccess: onClose })
                  }
                >
                  {paused ? <Play size={13} /> : <Pause size={13} />}
                  {paused ? "Resume" : "Pause"}
                </Button>
                <Button
                  variant="danger"
                  size="sm"
                  disabled={busy}
                  onClick={() => archiveSchedule.mutate(schedule.id, { onSuccess: onClose })}
                >
                  <Archive size={13} />
                  Archive
                </Button>
              </>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Button variant="ghost" onClick={onClose} disabled={busy}>
              {readOnly ? "Close" : "Cancel"}
            </Button>
            {!readOnly && (
              <Button variant="primary" onClick={save} disabled={busy || !valid}>
                {schedule ? "Save changes" : "Create schedule"}
              </Button>
            )}
          </div>
        </div>
      }
    >
      <fieldset disabled={readOnly} className="m-0 min-w-0 space-y-4 border-0 p-0">
        {readOnly && (
          <p className="text-[12.5px] leading-relaxed text-[var(--color-muted)]">
            Only its creator, an owner or an admin of the team changes this schedule.
          </p>
        )}
        {schedule?.pausedReason && (
          <p className="rounded-[var(--radius-md)] border border-[var(--color-border)] px-3 py-2 text-[12.5px] text-[var(--color-muted)]">
            The server paused this schedule: {schedule.pausedReason}
          </p>
        )}
        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <FieldLabel>Name</FieldLabel>
            <Input
              autoFocus={!schedule}
              value={form.name}
              onChange={(e) => patch("name", e.target.value)}
              placeholder="Weekly report"
            />
          </div>
          <div>
            <FieldLabel>Project</FieldLabel>
            <select
              aria-label="Project"
              value={form.projectId}
              disabled={!!schedule}
              onChange={(e) => setForm((f) => ({ ...f, projectId: e.target.value, initialStateId: "" }))}
              className={selectCls}
            >
              {form.projectId === "" && <option value="">Choose a project</option>}
              {activeProjects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name} ({p.key})
                </option>
              ))}
            </select>
          </div>
        </div>

        <div>
          <FieldLabel>Each run</FieldLabel>
          <select
            aria-label="Each run"
            value={form.mode}
            disabled={!!schedule}
            onChange={(e) => patch("mode", e.target.value as ScheduleMode)}
            className={selectCls}
          >
            <option value="create_task">Creates a task in the project</option>
            <option value="run_only">Wakes the bot of the project, without a task</option>
          </select>
          {form.mode === "run_only" && (
            <p className="mt-1 text-[11px] text-[var(--color-faint)]">
              The bot gets the instructions in the channel of the project. A project without a bot fails the run.
            </p>
          )}
        </div>

        <div>
          <FieldLabel>When</FieldLabel>
          <div className="space-y-2">
            {form.triggers.map((t, i) => (
              <TriggerRow
                key={i}
                index={i}
                trigger={t}
                onChange={(next) => setTrigger(i, next)}
                onRemove={() => patch("triggers", form.triggers.filter((_, j) => j !== i))}
                canRemove={form.triggers.length > 1}
              />
            ))}
          </div>
          {form.triggers.length < 10 && (
            <Button
              variant="ghost"
              size="sm"
              className="mt-1.5"
              onClick={() => patch("triggers", [...form.triggers, newTrigger(form.triggers[0]?.timezone)])}
            >
              <Plus size={13} />
              Add a time
            </Button>
          )}
          <datalist id="cotask-time-zones">
            {zones.map((z) => (
              <option key={z} value={z} />
            ))}
          </datalist>
        </div>

        <div>
          <FieldLabel>Instructions in Markdown</FieldLabel>
          <Textarea
            aria-label="Instructions"
            value={form.instructions}
            onChange={(e) => patch("instructions", e.target.value)}
            rows={7}
            placeholder={
              form.mode === "run_only"
                ? "What the bot does at each run, e.g. triage the new tasks."
                : "What the agents do at each run. It becomes the description of the task."
            }
            className="text-[12.5px] leading-relaxed"
          />
        </div>

        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <FieldLabel>Precheck gate (optional)</FieldLabel>
            <Input
              aria-label="Precheck gate"
              list="cotask-precheck-builtins"
              value={form.precheckCmd}
              onChange={(e) => patch("precheckCmd", e.target.value)}
              placeholder="builtin:has_open_tasks or shell command"
              className="font-mono text-[12px]"
              spellCheck={false}
            />
            <datalist id="cotask-precheck-builtins">
              <option value="builtin:has_open_tasks" />
              <option value="builtin:has_open_prs" />
              <option value="builtin:has_stale_tasks" />
            </datalist>
            <p className="mt-1 text-[11px] text-[var(--color-faint)]">
              Skips scheduled ticks when false. Manual Run now bypasses prechecks.
            </p>
            {isShellPrecheck && (
              <div className="mt-2">
                <FieldLabel>Precheck runtime agent</FieldLabel>
                <select
                  aria-label="Precheck runtime agent"
                  value={form.agentId}
                  onChange={(e) => patch("agentId", e.target.value)}
                  className={selectCls}
                >
                  <option value="">Choose an owned agent</option>
                  {ownedAgents.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name} ({a.runtimeName || a.provider})
                    </option>
                  ))}
                  {form.agentId && !ownedAgents.some((a) => a.id === form.agentId) && (
                    <option value={form.agentId}>{form.agentId}</option>
                  )}
                </select>
                <p className="mt-1 text-[11px] text-[var(--color-faint)]">
                  Shell prechecks require an explicit runtime agent you own.
                </p>
              </div>
            )}
          </div>
          {form.mode === "run_only" && (
            <div className="grid grid-cols-2 gap-2">
              <div>
                <FieldLabel>Runs in</FieldLabel>
                <select
                  aria-label="Runs in"
                  value={form.runsIn}
                  onChange={(e) => patch("runsIn", e.target.value)}
                  className={selectCls}
                >
                  <option value="channel">Channel</option>
                  <option value="new">New turn</option>
                </select>
              </div>
              <div>
                <FieldLabel>Results to</FieldLabel>
                <select
                  aria-label="Results to"
                  value={form.resultsTo}
                  onChange={(e) => patch("resultsTo", e.target.value)}
                  className={selectCls}
                >
                  <option value="channel">Channel</option>
                  <option value="quiet">Quiet</option>
                </select>
              </div>
            </div>
          )}
        </div>

        {form.mode === "create_task" && (
          <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <FieldLabel>State of the task</FieldLabel>
            <select
              aria-label="State of the task"
              value={form.initialStateId}
              onChange={(e) => patch("initialStateId", e.target.value)}
              className={selectCls}
            >
              <option value="">The first todo state</option>
              {(states.data ?? []).map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
            <p className="mt-1 text-[11px] text-[var(--color-faint)]">The state table decides who works on the task.</p>
          </div>
          <div>
            <FieldLabel>Title of the task</FieldLabel>
            <Input
              aria-label="Title of the task"
              value={form.titleTemplate}
              onChange={(e) => patch("titleTemplate", e.target.value)}
              placeholder={DEFAULT_SCHEDULE_TITLE}
            />
            <p className="mt-1 text-[11px] text-[var(--color-faint)]">
              Can use {"{{name}}"}, {"{{date}}"} and {"{{time}}"}.
            </p>
          </div>
          </div>
        )}
      </fieldset>

      {schedule && (
        <div className="mt-5">
          <FieldLabel>Last runs</FieldLabel>
          {notice && <p className="mb-2 text-[12.5px] text-[var(--color-fg)]">{notice}</p>}
          {runs.data && runs.data.length > 0 ? (
            <ul
              aria-label="Runs"
              className={cn(
                "divide-y divide-[var(--color-hairline)] overflow-hidden rounded-[var(--radius-lg)] border border-[var(--color-border)]",
              )}
            >
              {runs.data.map((r) => (
                <RunRow key={r.id} run={r} timezone={zone} onOpen={onClose} inPlace={drawer} />
              ))}
            </ul>
          ) : (
            <p className="text-[12.5px] text-[var(--color-faint)]">No runs yet.</p>
          )}
        </div>
      )}

      {error && (
        <div className="mt-3 rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
          {error.message}
        </div>
      )}
    </Shell>
  );
}
