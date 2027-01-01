import { useMemo, useState } from "react";
import {
  DndContext,
  DragOverlay,
  MouseSensor,
  TouchSensor,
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
  type ProjectState,
  type Task,
  type TaskStatus,
} from "@cotask/core";
import { Plus } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { BoardCard } from "@/components/BoardCard";
import { StatusIcon } from "@/components/StatusIcon";
import {
  queryKeys,
  useAgents,
  useProjects,
  useTasks,
  useUpdateTask,
  useUsers,
} from "@/hooks/queries";
import { useProjectStates } from "@/hooks/roomQueries";
import { useTaskFilter } from "@/hooks/useTaskFilter";
import { useFilterStore } from "@/store/useFilterStore";
import { useUIStore } from "@/store/useUIStore";
import { positionBetween } from "@/lib/position";

/**
 * A board column. The board of one project has a column for each state of
 * the project; the board of several projects has a column for each category,
 * because the projects do not share states.
 */
interface BoardColumn {
  key: string;
  label: string;
  category: TaskStatus;
  /** Set when the column is a state of a project. */
  stateId?: string;
}

const CATEGORY_COLUMNS: BoardColumn[] = STATUS_ORDER.map((s) => ({
  key: s,
  label: STATUS_META[s].label,
  category: s,
}));

function stateColumns(states: ProjectState[]): BoardColumn[] {
  return states.map((s) => ({
    key: s.id,
    label: s.name,
    category: s.category,
    stateId: s.id,
  }));
}

function buildColumns(
  tasks: Task[],
  columns: BoardColumn[],
  keyOf: (t: Task) => string,
): Map<string, Task[]> {
  const cols = new Map<string, Task[]>(columns.map((c) => [c.key, []]));
  for (const t of tasks) cols.get(keyOf(t))?.push(t);
  for (const list of cols.values()) list.sort((a, b) => a.position - b.position);
  return cols;
}

function Column({
  column,
  children,
  count,
  onAdd,
}: {
  column: BoardColumn;
  children: React.ReactNode;
  count: number;
  onAdd: () => void;
}) {
  const { setNodeRef, isOver } = useDroppable({
    id: `col:${column.key}`,
    data: { type: "column", key: column.key },
  });
  return (
    <div className="flex h-full w-[284px] shrink-0 flex-col">
      <div className="mb-2 flex items-center gap-2 px-1.5">
        <StatusIcon status={column.category} size={14} />
        <span className="text-[13px] font-semibold text-[var(--color-fg)]">
          {column.label}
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
  const scope = useFilterStore((s) => s.scope);
  const tasks = useTasks(filter);
  const projects = useProjects();
  const users = useUsers();
  const agents = useAgents();
  const updateTask = useUpdateTask();
  const openCreateTask = useUIStore((s) => s.openCreateTask);
  const roomTaskId = useUIStore((s) => s.roomTaskId);
  const toggleRoom = useUIStore((s) => s.toggleRoom);
  const qc = useQueryClient();

  const projectId = scope.kind === "project" ? scope.id : null;
  const states = useProjectStates(projectId);

  const [activeId, setActiveId] = useState<string | null>(null);

  const projectMap = useMemo(
    () => new Map((projects.data ?? []).map((p) => [p.id, p])),
    [projects.data],
  );
  const userMap = useMemo(
    () => new Map((users.data ?? []).map((u) => [u.id, u])),
    [users.data],
  );
  const agentMap = useMemo(
    () => new Map((agents.data ?? []).map((a) => [a.id, a])),
    [agents.data],
  );

  const sensors = useSensors(
    useSensor(MouseSensor, { activationConstraint: { distance: 5 } }),
    // A swipe scrolls the board; a long press takes a card.
    useSensor(TouchSensor, { activationConstraint: { delay: 250, tolerance: 8 } }),
  );

  const byState = !!projectId && !!states.data?.length;
  const columns = useMemo(
    () => (byState ? stateColumns(states.data ?? []) : CATEGORY_COLUMNS),
    [byState, states.data],
  );
  const columnMap = useMemo(
    () => new Map(columns.map((c) => [c.key, c])),
    [columns],
  );
  const keyOf = useMemo(
    () => (t: Task) => (byState ? (t.stateId ?? "") : t.status),
    [byState],
  );

  const allTasks = tasks.data ?? [];
  const grouped = useMemo(
    () => buildColumns(tasks.data ?? [], columns, keyOf),
    [tasks.data, columns, keyOf],
  );
  const activeTask = activeId ? allTasks.find((t) => t.id === activeId) : null;

  function columnOf(id: string): BoardColumn | null {
    if (id.startsWith("col:")) return columnMap.get(id.slice(4)) ?? null;
    const t = allTasks.find((x) => x.id === id);
    return t ? (columnMap.get(keyOf(t)) ?? null) : null;
  }

  // A task as it is after a move into a column.
  function inColumn(t: Task, col: BoardColumn): Task {
    return col.stateId
      ? { ...t, status: col.category, stateId: col.stateId, state: col.label }
      : { ...t, status: col.category };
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
    const from = columnOf(activeIdStr);
    const to = columnOf(String(over.id));
    if (!from || !to || from.key === to.key) return;

    patchCache((prev) =>
      prev.map((t) => (t.id === activeIdStr ? inColumn(t, to) : t)),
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

    const to = columnOf(overIdStr);
    if (!to) return;

    // onDragOver already moved the card into the destination column in the
    // cache, so the column (including the dragged card) comes straight from it.
    const current = qc.getQueryData<Task[]>(queryKeys.tasks(filter)) ?? allTasks;
    const col = current
      .filter((t) => keyOf(t) === to.key)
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
    if (keyOf(dragged) === to.key && dragged.position === newPosition) return;

    // Optimistic local update.
    patchCache((prev) =>
      prev.map((t) =>
        t.id === activeIdStr
          ? { ...inColumn(t, to), position: newPosition }
          : t,
      ),
    );

    try {
      await updateTask.mutateAsync({
        id: activeIdStr,
        input: to.stateId
          ? { stateId: to.stateId, position: newPosition }
          : { status: to.category, position: newPosition },
      });
    } catch {
      void qc.invalidateQueries({ queryKey: ["tasks"] });
    }
  }

  function openTask(t: Task) {
    toggleRoom(t.id);
  }

  function addTo(col: BoardColumn) {
    openCreateTask({
      status: col.category,
      stateId: col.stateId,
      projectId: projectId ?? undefined,
    });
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
        {columns.map((column) => {
          const items = grouped.get(column.key) ?? [];
          return (
            <Column
              key={column.key}
              column={column}
              count={items.length}
              onAdd={() => addTo(column)}
            >
              <SortableContext
                items={items.map((t) => t.id)}
                strategy={verticalListSortingStrategy}
              >
                {items.length === 0 ? (
                  <button
                    onClick={() => addTo(column)}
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
                      assignedAgent={t.assigneeAgentId ? agentMap.get(t.assigneeAgentId) : undefined}
                      selected={t.id === roomTaskId}
                      onClick={() => openTask(t)}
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
            assignedAgent={
              activeTask.assigneeAgentId ? agentMap.get(activeTask.assigneeAgentId) : undefined
            }
            onClick={() => {}}
            overlay
          />
        ) : null}
      </DragOverlay>
    </DndContext>
  );
}
