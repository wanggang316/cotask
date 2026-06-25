import { useMemo } from "react";
import { STATUS_META, STATUS_ORDER, type Task } from "@cotask/core";
import { Inbox } from "lucide-react";
import { TaskRow } from "@/components/TaskRow";
import { StatusIcon } from "@/components/StatusIcon";
import { useProjects, useTasks, useUsers } from "@/hooks/queries";
import { useTaskFilter } from "@/hooks/useTaskFilter";
import { useFilterStore } from "@/store/useFilterStore";
import { useUIStore } from "@/store/useUIStore";

export function ListView() {
  const filter = useTaskFilter();
  const sortBy = useFilterStore((s) => s.sortBy);
  const tasks = useTasks(filter);
  const projects = useProjects();
  const users = useUsers();
  const openEditTask = useUIStore((s) => s.openEditTask);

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

  const groups = useMemo(() => {
    const data = tasks.data ?? [];
    if (!grouped) return null;
    const map = new Map<string, Task[]>();
    for (const s of STATUS_ORDER) map.set(s, []);
    for (const t of data) map.get(t.status)?.push(t);
    return STATUS_ORDER.map((s) => ({ status: s, items: map.get(s) ?? [] })).filter(
      (g) => g.items.length > 0,
    );
  }, [tasks.data, grouped]);

  if (tasks.isLoading) {
    return (
      <div className="flex h-full items-center justify-center text-[13px] text-[var(--color-faint)]">
        Loading issues…
      </div>
    );
  }

  if (tasks.isError) {
    return (
      <div className="flex h-full items-center justify-center text-[13px] text-[#e08a6e]">
        Failed to load issues.
      </div>
    );
  }

  const data = tasks.data ?? [];
  if (data.length === 0) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 text-center">
        <div className="flex h-12 w-12 items-center justify-center rounded-full bg-[var(--color-elevated)] text-[var(--color-faint)]">
          <Inbox size={22} />
        </div>
        <div className="text-[14px] font-medium text-[var(--color-fg)]">
          No issues
        </div>
        <div className="max-w-xs text-[13px] text-[var(--color-faint)]">
          Nothing matches the current view. Create a new issue to get started.
        </div>
      </div>
    );
  }

  function renderRow(t: Task) {
    return (
      <TaskRow
        key={t.id}
        task={t}
        project={t.projectId ? projectMap.get(t.projectId) : undefined}
        assignee={t.assigneeId ? userMap.get(t.assigneeId) : undefined}
        onClick={() => openEditTask(t)}
      />
    );
  }

  return (
    <div className="h-full overflow-y-auto">
      {grouped && groups ? (
        groups.map((g) => (
          <div key={g.status}>
            <div className="sticky top-0 z-10 flex items-center gap-2 bg-[var(--color-bg)]/95 px-4 py-1.5 backdrop-blur">
              <StatusIcon status={g.status} size={13} />
              <span className="text-[12px] font-medium text-[var(--color-fg)]">
                {STATUS_META[g.status].label}
              </span>
              <span className="text-[12px] text-[var(--color-faint)]">
                {g.items.length}
              </span>
            </div>
            {g.items.map(renderRow)}
          </div>
        ))
      ) : (
        <div>{data.map(renderRow)}</div>
      )}
    </div>
  );
}
