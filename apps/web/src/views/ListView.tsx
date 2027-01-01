import { useCallback, useMemo, useState } from "react";
import {
  STATUS_GROUP_ORDER,
  STATUS_META,
  type Task,
  type TaskStatus,
} from "@cotask/core";
import { ChevronRight, Inbox, Plus } from "lucide-react";
import { TaskRow } from "@/components/TaskRow";
import { StatusIcon } from "@/components/StatusIcon";
import { useAgents, useProjects, useTasks, useUsers } from "@/hooks/queries";
import { useProjectStates } from "@/hooks/roomQueries";
import { useTaskFilter } from "@/hooks/useTaskFilter";
import { useFilterStore } from "@/store/useFilterStore";
import { useUIStore } from "@/store/useUIStore";
import { cn } from "@/lib/cn";

/** Groups that start folded: closed work. */
const FOLDED_BY_DEFAULT: TaskStatus[] = ["done", "canceled"];
const FOLD_KEY = "cotask.list.folded";

/** The folded groups, kept across reloads: a key is a status or a state id. */
function useFoldedGroups() {
  const [state, setState] = useState<Record<string, boolean>>(() => {
    try {
      return JSON.parse(localStorage.getItem(FOLD_KEY) ?? "{}");
    } catch {
      return {};
    }
  });
  const isFolded = useCallback(
    (key: string, category: TaskStatus) =>
      state[key] ?? FOLDED_BY_DEFAULT.includes(category),
    [state],
  );
  const toggle = useCallback((key: string, category: TaskStatus) => {
    setState((prev) => {
      const next = {
        ...prev,
        [key]: !(prev[key] ?? FOLDED_BY_DEFAULT.includes(category)),
      };
      localStorage.setItem(FOLD_KEY, JSON.stringify(next));
      return next;
    });
  }, []);
  return { isFolded, toggle };
}

export function ListView() {
  const filter = useTaskFilter();
  const scope = useFilterStore((s) => s.scope);
  const states = useProjectStates(scope.kind === "project" ? scope.id : null);
  const tasks = useTasks(filter);
  const projects = useProjects();
  const users = useUsers();
  const agents = useAgents();
  const openCreateTask = useUIStore((s) => s.openCreateTask);
  const roomTaskId = useUIStore((s) => s.roomTaskId);
  const toggleRoom = useUIStore((s) => s.toggleRoom);
  const folded = useFoldedGroups();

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

  // The list is always grouped by status, as in Linear; the sort orders the
  // issues inside each group. The list of one project has a group for each
  // state of the project; the list of several projects has a group for each
  // category. Groups follow STATUS_GROUP_ORDER: active work first.
  const groups = useMemo(() => {
    const data = tasks.data ?? [];
    const rank = (c: TaskStatus) => STATUS_GROUP_ORDER.indexOf(c);
    const projectStates = scope.kind === "project" ? (states.data ?? []) : [];
    const defs: { key: string; label: string; category: TaskStatus; stateId?: string }[] =
      projectStates.length > 0
        ? [...projectStates]
            .sort((a, b) => rank(a.category) - rank(b.category) || a.position - b.position)
            .map((s) => ({ key: s.id, label: s.name, category: s.category, stateId: s.id }))
        : STATUS_GROUP_ORDER.map((s) => ({ key: s, label: STATUS_META[s].label, category: s }));
    const byState = projectStates.length > 0;
    const map = new Map<string, Task[]>(defs.map((d) => [d.key, []]));
    for (const t of data) map.get(byState ? (t.stateId ?? "") : t.status)?.push(t);
    return defs
      .map((d) => ({ ...d, items: map.get(d.key) ?? [] }))
      .filter((g) => g.items.length > 0);
  }, [tasks.data, scope.kind, states.data]);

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
        assignedAgent={t.assigneeAgentId ? agentMap.get(t.assigneeAgentId) : undefined}
        selected={t.id === roomTaskId}
        onClick={() => toggleRoom(t.id)}
      />
    );
  }

  let cursor = 0;

  return (
    <div className="h-full overflow-y-auto pb-16">
      {groups.map((g) => {
        const isFolded = folded.isFolded(g.key, g.category);
        return (
          <section key={g.key} aria-label={g.label}>
            <div className="group/header sticky top-0 z-10 flex h-9 items-center gap-2 border-b border-[var(--color-hairline)] bg-[var(--color-elevated)]/70 pl-2 pr-2 backdrop-blur-md sm:pl-3">
              <button
                type="button"
                onClick={() => folded.toggle(g.key, g.category)}
                aria-expanded={!isFolded}
                className="flex min-w-0 flex-1 items-center gap-2 self-stretch rounded-[var(--radius-sm)] pl-1 text-left focus-ring"
              >
                <ChevronRight
                  size={13}
                  className={cn(
                    "shrink-0 text-[var(--color-faint)] transition-transform duration-150",
                    !isFolded && "rotate-90",
                  )}
                />
                <StatusIcon status={g.category} size={14} />
                <span className="truncate text-[13px] font-medium text-[var(--color-fg-strong)]">
                  {g.label}
                </span>
                <span className="text-[12px] tabular-nums text-[var(--color-faint)]">
                  {g.items.length}
                </span>
              </button>
              <button
                type="button"
                onClick={() =>
                  openCreateTask({
                    status: g.category,
                    stateId: g.stateId,
                    projectId: scope.kind === "project" ? scope.id : undefined,
                  })
                }
                title={`New issue in ${g.label}`}
                aria-label={`New issue in ${g.label}`}
                className="flex h-6 w-6 shrink-0 items-center justify-center rounded-[var(--radius-sm)] text-[var(--color-faint)] opacity-100 transition hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring sm:opacity-0 sm:group-hover/header:opacity-100 sm:focus-visible:opacity-100"
              >
                <Plus size={14} />
              </button>
            </div>
            {/* The rows stay mounted so that folding can animate their height
                (grid rows 1fr → 0fr); a folded group is inert. */}
            <div
              inert={isFolded}
              className={cn(
                "grid transition-[grid-template-rows,opacity,visibility] duration-200 ease-out motion-reduce:transition-none",
                isFolded ? "invisible grid-rows-[0fr] opacity-0" : "grid-rows-[1fr] opacity-100",
              )}
            >
              <div className="min-h-0 overflow-hidden">
                {g.items.map((t) => renderRow(t, cursor++))}
              </div>
            </div>
          </section>
        );
      })}
    </div>
  );
}
