import { useMemo, useState } from "react";
import {
  DndContext,
  DragOverlay,
  PointerSensor,
  closestCorners,
  useSensor,
  useSensors,
  type DragEndEvent,
  type DragOverEvent,
  type DragStartEvent,
} from "@dnd-kit/core";
import {
  SortableContext,
  arrayMove,
  verticalListSortingStrategy,
} from "@dnd-kit/sortable";
import { useDroppable } from "@dnd-kit/core";
import {
  STATUS_META,
  STATUS_ORDER,
  type Task,
  type TaskStatus,
} from "@cotask/core";
import { Plus } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { BoardCard } from "@/components/BoardCard";
import { StatusIcon } from "@/components/StatusIcon";
import {
  queryKeys,
  useProjects,
  useTasks,
  useUpdateTask,
  useUsers,
} from "@/hooks/queries";
import { useTaskFilter } from "@/hooks/useTaskFilter";
import { useUIStore } from "@/store/useUIStore";
import { positionBetween } from "@/lib/position";

type Columns = Record<TaskStatus, Task[]>;

function buildColumns(tasks: Task[]): Columns {
  const cols = {
    backlog: [],
    todo: [],
    in_progress: [],
    done: [],
    canceled: [],
  } as Columns;
  for (const t of tasks) cols[t.status].push(t);
  for (const s of STATUS_ORDER) {
    cols[s].sort((a, b) => a.position - b.position);
  }
  return cols;
}

function Column({
  status,
  children,
  count,
  onAdd,
}: {
  status: TaskStatus;
  children: React.ReactNode;
  count: number;
  onAdd: () => void;
}) {
  const { setNodeRef, isOver } = useDroppable({
    id: `col:${status}`,
    data: { type: "column", status },
  });
  return (
    <div className="flex h-full w-[284px] shrink-0 flex-col">
      <div className="mb-2 flex items-center gap-2 px-1.5">
        <StatusIcon status={status} size={14} />
        <span className="text-[13px] font-semibold text-[var(--color-fg)]">
          {STATUS_META[status].label}
        </span>
        <span className="rounded-full bg-[var(--color-elevated)] px-1.5 text-[11px] font-medium text-[var(--color-faint)]">
          {count}
        </span>
        <button
          onClick={onAdd}
          className="ml-auto rounded-[var(--radius-sm)] p-1 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
          aria-label="Add issue"
        >
          <Plus size={14} />
        </button>
      </div>
      <div ref={setNodeRef} className={cnCol(isOver)}>
        {children}
      </div>
    </div>
  );
}

function cnCol(isOver: boolean): string {
  return [
    "flex min-h-[120px] flex-1 flex-col gap-2 overflow-y-auto rounded-[var(--radius-lg)] border p-2 transition-colors duration-150",
    isOver
      ? "border-[color-mix(in_srgb,var(--color-accent)_55%,transparent)] bg-[color-mix(in_srgb,var(--color-accent)_8%,transparent)]"
      : "border-[var(--color-hairline)] bg-[var(--color-surface)]/35",
  ].join(" ");
}

export function BoardView() {
  const filter = useTaskFilter();
  const tasks = useTasks(filter);
  const projects = useProjects();
  const users = useUsers();
  const updateTask = useUpdateTask();
  const openEditTask = useUIStore((s) => s.openEditTask);
  const openCreateTask = useUIStore((s) => s.openCreateTask);
  const qc = useQueryClient();

  const [activeId, setActiveId] = useState<string | null>(null);

  const projectMap = useMemo(
    () => new Map((projects.data ?? []).map((p) => [p.id, p])),
    [projects.data],
  );
  const userMap = useMemo(
    () => new Map((users.data ?? []).map((u) => [u.id, u])),
    [users.data],
  );

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 5 } }),
  );

  const columns = useMemo(() => buildColumns(tasks.data ?? []), [tasks.data]);
  const allTasks = tasks.data ?? [];
  const activeTask = activeId ? allTasks.find((t) => t.id === activeId) : null;

  function statusOf(id: string): TaskStatus | null {
    if (id.startsWith("col:")) return id.slice(4) as TaskStatus;
    const t = allTasks.find((x) => x.id === id);
    return t ? t.status : null;
  }

  // Optimistically mutate the cached task list for the current filter.
  function patchCache(updater: (tasks: Task[]) => Task[]) {
    qc.setQueryData<Task[]>(queryKeys.tasks(filter), (prev) =>
      prev ? updater(prev) : prev,
    );
  }

  function onDragStart(e: DragStartEvent) {
    setActiveId(String(e.active.id));
  }

  // Live-move the card between columns as it's dragged over.
  function onDragOver(e: DragOverEvent) {
    const { active, over } = e;
    if (!over) return;
    const activeIdStr = String(active.id);
    const overIdStr = String(over.id);
    const fromStatus = statusOf(activeIdStr);
    const toStatus = statusOf(overIdStr);
    if (!fromStatus || !toStatus || fromStatus === toStatus) return;

    patchCache((prev) =>
      prev.map((t) => (t.id === activeIdStr ? { ...t, status: toStatus } : t)),
    );
  }

  async function onDragEnd(e: DragEndEvent) {
    const { active, over } = e;
    setActiveId(null);
    if (!over) return;

    const activeIdStr = String(active.id);
    const overIdStr = String(over.id);
    const dragged = allTasks.find((t) => t.id === activeIdStr);
    if (!dragged) return;

    const toStatus = statusOf(overIdStr);
    if (!toStatus) return;

    // onDragOver already moved the card into the destination column in the
    // cache, so the column (including the dragged card) comes straight from it.
    const current = qc.getQueryData<Task[]>(queryKeys.tasks(filter)) ?? allTasks;
    const col = current
      .filter((t) => t.status === toStatus)
      .sort((a, b) => a.position - b.position);

    const oldIndex = col.findIndex((t) => t.id === activeIdStr);
    if (oldIndex === -1) return;

    // Destination slot: the over card's index, or the column tail when the
    // drop lands on empty column space.
    let newIndex: number;
    if (overIdStr.startsWith("col:")) {
      newIndex = col.length - 1;
    } else {
      const i = col.findIndex((t) => t.id === overIdStr);
      newIndex = i === -1 ? col.length - 1 : i;
    }

    // arrayMove handles drag direction (down vs up) correctly; the fractional
    // position then comes from the neighbours at the card's new slot.
    const reordered = arrayMove(col, oldIndex, newIndex);
    const pos = reordered.findIndex((t) => t.id === activeIdStr);
    const newPosition = positionBetween(
      reordered[pos - 1]?.position,
      reordered[pos + 1]?.position,
    );

    // No actual move (dropped onto itself / same slot) — skip the write.
    if (dragged.status === toStatus && dragged.position === newPosition) return;

    // Optimistic local update.
    patchCache((prev) =>
      prev.map((t) =>
        t.id === activeIdStr
          ? { ...t, status: toStatus, position: newPosition }
          : t,
      ),
    );

    try {
      await updateTask.mutateAsync({
        id: activeIdStr,
        input: { status: toStatus, position: newPosition },
      });
    } catch {
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    }
  }

  if (tasks.isError) {
    return (
      <div className="flex h-full items-center justify-center text-[13px] text-[var(--color-warm)]">
        Failed to load issues.
      </div>
    );
  }

  return (
    <DndContext
      sensors={sensors}
      collisionDetection={closestCorners}
      onDragStart={onDragStart}
      onDragOver={onDragOver}
      onDragEnd={onDragEnd}
    >
      <div className="flex h-full animate-fade gap-3 overflow-x-auto p-4">
        {STATUS_ORDER.map((status) => {
          const items = columns[status];
          return (
            <Column
              key={status}
              status={status}
              count={items.length}
              onAdd={() => openCreateTask({ status })}
            >
              <SortableContext
                items={items.map((t) => t.id)}
                strategy={verticalListSortingStrategy}
              >
                {items.length === 0 ? (
                  <button
                    onClick={() => openCreateTask({ status })}
                    className="flex items-center justify-center gap-1 rounded-[var(--radius-md)] border border-dashed border-[var(--color-hairline)] px-1 py-3 text-[12px] text-[var(--color-faint)] transition-colors hover:border-[var(--color-border)] hover:text-[var(--color-muted)] focus-ring"
                  >
                    <Plus size={13} /> Add issue
                  </button>
                ) : (
                  items.map((t) => (
                    <BoardCard
                      key={t.id}
                      task={t}
                      project={t.projectId ? projectMap.get(t.projectId) : undefined}
                      assignee={t.assigneeId ? userMap.get(t.assigneeId) : undefined}
                      onClick={() => openEditTask(t)}
                    />
                  ))
                )}
              </SortableContext>
            </Column>
          );
        })}
      </div>

      <DragOverlay>
        {activeTask ? (
          <BoardCard
            task={activeTask}
            project={
              activeTask.projectId ? projectMap.get(activeTask.projectId) : undefined
            }
            assignee={
              activeTask.assigneeId ? userMap.get(activeTask.assigneeId) : undefined
            }
            onClick={() => {}}
            overlay
          />
        ) : null}
      </DragOverlay>
    </DndContext>
  );
}
