import { useMemo } from "react";
import { STATUS_META, STATUS_ORDER, type Task, type TaskStatus } from "@cotask/core";
import { Inbox } from "lucide-react";
import { TaskRow } from "@/components/TaskRow";
import { StatusIcon } from "@/components/StatusIcon";
import { useProjects, useTasks, useUsers } from "@/hooks/queries";
import { useProjectStates } from "@/hooks/roomQueries";
import { useTaskFilter } from "@/hooks/useTaskFilter";
import { useFilterStore } from "@/store/useFilterStore";
import { useUIStore } from "@/store/useUIStore";

export function ListView() {
  const filter = useTaskFilter();
  const sortBy = useFilterStore((s) => s.sortBy);
  const scope = useFilterStore((s) => s.scope);
  const states = useProjectStates(scope.kind === "project" ? scope.id : null);
  const tasks = useTasks(filter);
  const projects = useProjects();
  const users = useUsers();
  const openEditTask = useUIStore((s) => s.openEditTask);
  const openCreateTask = useUIStore((s) => s.openCreateTask);
  const roomTaskId = useUIStore((s) => s.roomTaskId);
  const toggleRoom = useUIStore((s) => s.toggleRoom);

  const projectMap = useMemo(
    () => new Map((projects.data ?? []).map((p) => [p.id, p])),
    [projects.data],
  );
  const userMap = useMemo(
    () => new Map((users.data ?? []).map((u) => [u.id, u])),
    [users.data],
  );

  // Group by status only when sorting manually/by position; otherwise flat.
  const grouped = sortBy === "position";

  // The list of one project has a group for each state of the project; the
  // list of several projects has a group for each category.
  const groups = useMemo(() => {
    const data = tasks.data ?? [];
    if (!grouped) return null;
    const projectStates = scope.kind === "project" ? (states.data ?? []) : [];
    const defs: { key: string; label: string; category: TaskStatus }[] =
      projectStates.length > 0
        ? projectStates.map((s) => ({ key: s.id, label: s.name, category: s.category }))
        : STATUS_ORDER.map((s) => ({ key: s, label: STATUS_META[s].label, category: s }));
    const byState = projectStates.length > 0;
    const map = new Map<string, Task[]>(defs.map((d) => [d.key, []]));
    for (const t of data) map.get(byState ? (t.stateId ?? "") : t.status)?.push(t);
    return defs
      .map((d) => ({ ...d, items: map.get(d.key) ?? [] }))
      .filter((g) => g.items.length > 0);
  }, [tasks.data, grouped, scope.kind, states.data]);

  if (tasks.isLoading) {
    return (
      <div className="flex h-full items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
        <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
        Loading issues…
      </div>
    );
  }

  if (tasks.isError) {
    return (
      <div className="flex h-full items-center justify-center text-[13px] text-[var(--color-warm)]">
        Failed to load issues.
      </div>
    );
  }

  const data = tasks.data ?? [];
  if (data.length === 0) {
    return (
      <div className="flex h-full animate-rise flex-col items-center justify-center gap-3 text-center">
        <div className="flex h-14 w-14 items-center justify-center rounded-[var(--radius-xl)] border border-[var(--color-border)] bg-[var(--color-panel)] text-[var(--color-faint)] shadow-[var(--shadow-md)]">
          <Inbox size={24} />
        </div>
        <div className="font-display text-[18px] font-semibold text-[var(--color-fg-strong)]">
          Nothing here yet
        </div>
        <div className="max-w-xs text-[13px] leading-relaxed text-[var(--color-faint)]">
          Nothing matches the current view.{" "}
          <button
            onClick={() => openCreateTask({})}
            className="text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
          >
            Create an issue
          </button>{" "}
          to get started.
        </div>
      </div>
    );
  }

  function renderRow(t: Task, index: number) {
    return (
      <TaskRow
        key={t.id}
        task={t}
        index={index}
        project={t.projectId ? projectMap.get(t.projectId) : undefined}
        assignee={t.assigneeId ? userMap.get(t.assigneeId) : undefined}
        selected={t.id === roomTaskId}
        onClick={() => (t.projectId ? toggleRoom(t.id) : openEditTask(t))}
      />
    );
  }

  let cursor = 0;

  return (
    <div className="h-full overflow-y-auto pb-16">
      {grouped && groups ? (
        groups.map((g) => (
          <div key={g.key}>
            <div className="sticky top-0 z-10 flex items-center gap-2 border-b border-[var(--color-hairline)] bg-[var(--color-bg)]/85 px-4 py-1.5 backdrop-blur-md">
              <StatusIcon status={g.category} size={13} />
              <span className="text-[12px] font-semibold text-[var(--color-fg)]">
                {g.label}
              </span>
              <span className="rounded-full bg-[var(--color-elevated)] px-1.5 text-[11px] font-medium text-[var(--color-faint)]">
                {g.items.length}
              </span>
            </div>
            {g.items.map((t) => renderRow(t, cursor++))}
          </div>
        ))
      ) : (
        <div>{data.map((t, i) => renderRow(t, i))}</div>
      )}
    </div>
  );
}
