import {
  PRIORITY_LIST,
  STATUS_LIST,
  type TaskSortBy,
} from "@cotask/core";
import {
  ArrowDownUp,
  LayoutGrid,
  List as ListIcon,
  Plus,
  Search,
  SlidersHorizontal,
  X,
} from "lucide-react";
import { Dropdown, DropdownItem } from "./ui/Dropdown";
import { StatusIcon } from "./StatusIcon";
import { PriorityIcon } from "./PriorityIcon";
import { Button } from "./ui/Button";
import { useFilterStore } from "@/store/useFilterStore";
import { useUIStore } from "@/store/useUIStore";
import { useProjects } from "@/hooks/queries";
import { cn } from "@/lib/cn";

const SORT_LABELS: Record<TaskSortBy, string> = {
  position: "Manual",
  created: "Created",
  updated: "Updated",
  priority: "Priority",
  title: "Title",
};

function scopeTitle(): string {
  const scope = useFilterStore.getState().scope;
  if (scope.kind === "all") return "All Issues";
  if (scope.kind === "noProject") return "Inbox";
  return "Project";
}

export function Toolbar() {
  const view = useFilterStore((s) => s.view);
  const setView = useFilterStore((s) => s.setView);
  const scope = useFilterStore((s) => s.scope);
  const status = useFilterStore((s) => s.status);
  const priority = useFilterStore((s) => s.priority);
  const toggleStatus = useFilterStore((s) => s.toggleStatus);
  const togglePriority = useFilterStore((s) => s.togglePriority);
  const search = useFilterStore((s) => s.search);
  const setSearch = useFilterStore((s) => s.setSearch);
  const sortBy = useFilterStore((s) => s.sortBy);
  const sortDir = useFilterStore((s) => s.sortDir);
  const setSort = useFilterStore((s) => s.setSort);
  const setScope = useFilterStore((s) => s.setScope);
  const clearFilters = useFilterStore((s) => s.clearFilters);
  const openCreateTask = useUIStore((s) => s.openCreateTask);

  const projects = useProjects();
  const activeProjects = (projects.data ?? []).filter((p) => p.status === "active");
  const currentProject =
    scope.kind === "project"
      ? activeProjects.find((p) => p.id === scope.id) ?? null
      : null;

  const title = currentProject ? currentProject.name : scopeTitle();
  const hasFilters =
    status.length > 0 || priority.length > 0 || search.trim().length > 0;

  const pill =
    "inline-flex h-7 items-center gap-1.5 rounded-md border border-[var(--color-border)] px-2 text-[13px] transition-colors focus-ring";

  return (
    <div className="flex flex-col gap-2 border-b border-[var(--color-border)] bg-[var(--color-surface)] px-4 py-2.5">
      <div className="flex items-center justify-between gap-3">
        <div className="flex items-center gap-2 min-w-0">
          {currentProject && (
            <span
              className="h-2.5 w-2.5 rounded-full"
              style={{ backgroundColor: currentProject.color || "#8a8f98" }}
            />
          )}
          <h1 className="truncate text-[14px] font-semibold text-[var(--color-fg-strong)]">
            {title}
          </h1>
        </div>

        <div className="flex items-center gap-2">
          {/* View switch */}
          <div className="flex items-center rounded-md border border-[var(--color-border)] p-0.5">
            <button
              onClick={() => setView("list")}
              className={cn(
                "flex h-6 w-7 items-center justify-center rounded transition-colors",
                view === "list"
                  ? "bg-[var(--color-elevated)] text-[var(--color-fg)]"
                  : "text-[var(--color-faint)] hover:text-[var(--color-fg)]",
              )}
              title="List view"
            >
              <ListIcon size={15} />
            </button>
            <button
              onClick={() => setView("board")}
              className={cn(
                "flex h-6 w-7 items-center justify-center rounded transition-colors",
                view === "board"
                  ? "bg-[var(--color-elevated)] text-[var(--color-fg)]"
                  : "text-[var(--color-faint)] hover:text-[var(--color-fg)]",
              )}
              title="Board view"
            >
              <LayoutGrid size={15} />
            </button>
          </div>

          <Button
            variant="primary"
            size="sm"
            onClick={() =>
              openCreateTask({
                projectId: scope.kind === "project" ? scope.id : null,
              })
            }
          >
            <Plus size={14} />
            New issue
          </Button>
        </div>
      </div>

      {/* Filter row */}
      <div className="flex flex-wrap items-center gap-2">
        {/* Status multiselect */}
        <Dropdown
          trigger={
            <button
              className={cn(
                pill,
                status.length
                  ? "border-[var(--color-accent)] text-[var(--color-fg)]"
                  : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)]",
              )}
            >
              <SlidersHorizontal size={13} />
              Status
              {status.length > 0 && (
                <span className="rounded bg-[var(--color-accent)] px-1 text-[10px] text-white">
                  {status.length}
                </span>
              )}
            </button>
          }
        >
          {() =>
            STATUS_LIST.map((s) => (
              <DropdownItem
                key={s.value}
                selected={status.includes(s.value)}
                onClick={() => toggleStatus(s.value)}
              >
                <span className="flex items-center gap-2">
                  <StatusIcon status={s.value} />
                  {s.label}
                </span>
              </DropdownItem>
            ))
          }
        </Dropdown>

        {/* Priority multiselect */}
        <Dropdown
          trigger={
            <button
              className={cn(
                pill,
                priority.length
                  ? "border-[var(--color-accent)] text-[var(--color-fg)]"
                  : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)]",
              )}
            >
              <PriorityIcon priority={3} size={13} />
              Priority
              {priority.length > 0 && (
                <span className="rounded bg-[var(--color-accent)] px-1 text-[10px] text-white">
                  {priority.length}
                </span>
              )}
            </button>
          }
        >
          {() =>
            PRIORITY_LIST.map((p) => (
              <DropdownItem
                key={p.value}
                selected={priority.includes(p.value)}
                onClick={() => togglePriority(p.value)}
              >
                <span className="flex items-center gap-2">
                  <PriorityIcon priority={p.value} />
                  {p.label}
                </span>
              </DropdownItem>
            ))
          }
        </Dropdown>

        {/* Project select */}
        <Dropdown
          trigger={
            <button
              className={cn(
                pill,
                scope.kind === "project"
                  ? "border-[var(--color-accent)] text-[var(--color-fg)]"
                  : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)]",
              )}
            >
              {currentProject ? (
                <span
                  className="h-2.5 w-2.5 rounded-full"
                  style={{ backgroundColor: currentProject.color || "#8a8f98" }}
                />
              ) : (
                <span className="h-2.5 w-2.5 rounded-full border border-[var(--color-faint)]" />
              )}
              {currentProject ? currentProject.name : "Project"}
            </button>
          }
        >
          {(close) => (
            <>
              <DropdownItem
                selected={scope.kind === "all"}
                onClick={() => {
                  setScope({ kind: "all" });
                  close();
                }}
              >
                All projects
              </DropdownItem>
              <DropdownItem
                selected={scope.kind === "noProject"}
                onClick={() => {
                  setScope({ kind: "noProject" });
                  close();
                }}
              >
                No project (Inbox)
              </DropdownItem>
              {activeProjects.map((p) => (
                <DropdownItem
                  key={p.id}
                  selected={scope.kind === "project" && scope.id === p.id}
                  onClick={() => {
                    setScope({ kind: "project", id: p.id });
                    close();
                  }}
                >
                  <span className="flex items-center gap-2">
                    <span
                      className="h-2.5 w-2.5 rounded-full"
                      style={{ backgroundColor: p.color || "#8a8f98" }}
                    />
                    {p.name}
                  </span>
                </DropdownItem>
              ))}
            </>
          )}
        </Dropdown>

        {/* Sort */}
        <Dropdown
          align="right"
          trigger={
            <button className={cn(pill, "text-[var(--color-muted)] hover:bg-[var(--color-elevated)]")}>
              <ArrowDownUp size={13} />
              {SORT_LABELS[sortBy]}
              <span className="text-[var(--color-faint)]">
                {sortDir === "asc" ? "↑" : "↓"}
              </span>
            </button>
          }
        >
          {() => (
            <>
              {(Object.keys(SORT_LABELS) as TaskSortBy[]).map((key) => (
                <DropdownItem
                  key={key}
                  selected={sortBy === key}
                  onClick={() => setSort(key, sortDir)}
                >
                  {SORT_LABELS[key]}
                </DropdownItem>
              ))}
              <div className="my-1 border-t border-[var(--color-border)]" />
              <DropdownItem
                selected={sortDir === "asc"}
                onClick={() => setSort(sortBy, "asc")}
              >
                Ascending
              </DropdownItem>
              <DropdownItem
                selected={sortDir === "desc"}
                onClick={() => setSort(sortBy, "desc")}
              >
                Descending
              </DropdownItem>
            </>
          )}
        </Dropdown>

        {/* Search */}
        <div className="relative ml-auto">
          <Search
            size={13}
            className="pointer-events-none absolute left-2 top-1/2 -translate-y-1/2 text-[var(--color-faint)]"
          />
          <input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search…"
            className="h-7 w-48 rounded-md border border-[var(--color-border)] bg-[var(--color-surface)] pl-7 pr-2 text-[13px] text-[var(--color-fg)] placeholder:text-[var(--color-faint)] focus-ring"
          />
        </div>

        {hasFilters && (
          <button
            onClick={clearFilters}
            className="inline-flex h-7 items-center gap-1 rounded-md px-2 text-[12px] text-[var(--color-faint)] transition-colors hover:text-[var(--color-fg)] focus-ring"
          >
            <X size={12} /> Clear
          </button>
        )}
      </div>
    </div>
  );
}
