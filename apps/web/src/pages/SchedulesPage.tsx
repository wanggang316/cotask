import { useState } from "react";
import { CalendarClock, Plus } from "lucide-react";
import type { Project, Schedule } from "@cotask/core";
import { useProjects } from "@/hooks/queries";
import { useSchedules } from "@/hooks/scheduleQueries";
import { ScheduleModal } from "@/components/schedules/ScheduleModal";
import { RunStatusBadge } from "@/components/schedules/RunStatusBadge";
import { Button } from "@/components/ui/Button";
import { describeCron, formatInZone } from "@/lib/schedule";

export function ScheduleRow({
  schedule,
  project,
  onOpen,
}: {
  schedule: Schedule;
  project: Project | undefined;
  onOpen: () => void;
}) {
  const on = schedule.triggers.filter((t) => t.enabled);
  const zone = on[0]?.timezone ?? schedule.triggers[0]?.timezone;
  const when = on.length === 0 ? "No time is on" : on.map((t) => describeCron(t.cron)).join(", ");
  return (
    <button
      onClick={onOpen}
      className="flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-[var(--color-elevated)]/60 focus-ring"
    >
      <CalendarClock size={15} className="shrink-0 text-[var(--color-faint)]" />
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <span className="truncate text-[13px] font-medium text-[var(--color-fg)]">{schedule.name}</span>
          {project && (
            <span className="font-mono text-[10.5px] text-[var(--color-faint)]">{project.key}</span>
          )}
          {schedule.mode === "run_only" && (
            <span
              title="Each run wakes the bot of the project"
              className="rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] font-medium text-[var(--color-muted)]"
            >
              bot
            </span>
          )}
          {schedule.status === "paused" && (
            <span className="rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] font-medium uppercase tracking-wide text-[var(--color-muted)]">
              paused
            </span>
          )}
        </div>
        <p className="mt-0.5 truncate text-[12.5px] text-[var(--color-muted)]">
          {when}
          {zone ? ` · ${zone}` : ""}
        </p>
      </div>
      <div className="hidden shrink-0 text-right sm:block">
        <div className="text-[12px] text-[var(--color-muted)]">
          {schedule.nextRunAt ? `Next ${formatInZone(schedule.nextRunAt, zone)}` : "Not scheduled"}
        </div>
        {schedule.lastRun && (
          <div className="mt-0.5 flex items-center justify-end gap-1.5 text-[11.5px] text-[var(--color-faint)]">
            {schedule.lastRun.taskIdentifier && <span className="font-mono">{schedule.lastRun.taskIdentifier}</span>}
            <RunStatusBadge status={schedule.lastRun.status} />
          </div>
        )}
      </div>
    </button>
  );
}

export function SchedulesPage() {
  const schedules = useSchedules();
  const projects = useProjects();
  const [projectFilter, setProjectFilter] = useState("");
  // undefined: closed. null: create. An id: edit that schedule.
  const [editing, setEditing] = useState<string | null | undefined>(undefined);

  const activeProjects = (projects.data ?? []).filter((p) => p.status === "active");
  const projectOf = (id: string) => (projects.data ?? []).find((p) => p.id === id);
  const list = (schedules.data ?? []).filter((s) => !projectFilter || s.projectId === projectFilter);
  const editingSchedule = editing ? ((schedules.data ?? []).find((s) => s.id === editing) ?? null) : null;

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-3xl px-6 py-8">
        <header className="mb-6 flex items-start justify-between gap-4">
          <div>
            <h1 className="font-display text-[22px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
              Schedules
            </h1>
            <p className="mt-1 text-[13px] text-[var(--color-muted)]">
              Work that starts at set times. Each run creates a task in its project, and the state table decides
              who works on it.
            </p>
          </div>
          <Button
            variant="primary"
            size="sm"
            onClick={() => setEditing(null)}
            disabled={activeProjects.length === 0}
          >
            <Plus size={14} />
            New schedule
          </Button>
        </header>

        {activeProjects.length > 1 && (
          <div className="mb-3 flex items-center gap-2">
            <select
              aria-label="Filter by project"
              value={projectFilter}
              onChange={(e) => setProjectFilter(e.target.value)}
              className="h-7 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[12.5px] text-[var(--color-fg)] focus-ring"
            >
              <option value="">All projects</option>
              {activeProjects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>
        )}

        {schedules.isLoading ? (
          <div className="flex h-40 items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
            <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
            Loading schedules…
          </div>
        ) : schedules.error ? (
          <p className="text-[12.5px] text-[var(--color-danger-fg)]">{schedules.error.message}</p>
        ) : list.length === 0 ? (
          <p className="text-[12.5px] text-[var(--color-faint)]">
            {activeProjects.length === 0
              ? "Create a project first: a schedule creates its tasks in a project."
              : "There are no schedules yet. A schedule can write the weekly report, check the dependencies every Monday, or clean up the backlog."}
          </p>
        ) : (
          <div className="panel-raised divide-y divide-[var(--color-hairline)] overflow-hidden rounded-[var(--radius-xl)] border border-[var(--color-border)]">
            {list.map((s) => (
              <ScheduleRow key={s.id} schedule={s} project={projectOf(s.projectId)} onOpen={() => setEditing(s.id)} />
            ))}
          </div>
        )}
      </div>
      {editing !== undefined && (
        <ScheduleModal
          key={editing ?? "new"}
          schedule={editingSchedule}
          defaultProjectId={projectFilter || activeProjects[0]?.id || ""}
          onClose={() => setEditing(undefined)}
        />
      )}
    </div>
  );
}
