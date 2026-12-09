import { PRIORITY_LIST, STATUS_LIST, type TaskSortBy } from "@cotask/core";
import {
  ArrowDown,
  ArrowDownUp,
  ArrowUp,
  BarChart3,
  Bot,
  CalendarPlus,
  GripVertical,
  History,
  Type,
  LayoutGrid,
  List as ListIcon,
  Plus,
  Search,
  SlidersHorizontal,
  Workflow as WorkflowIcon,
  X,
} from "lucide-react";
import { Link } from "react-router-dom";
import { Dropdown, DropdownItem } from "./ui/Dropdown";
import { StatusIcon } from "./StatusIcon";
import { PriorityIcon } from "./PriorityIcon";
import { Button } from "./ui/Button";
import { useFilterStore } from "@/store/useFilterStore";
import { useUIStore } from "@/store/useUIStore";
import { useProjects } from "@/hooks/queries";
import { cn } from "@/lib/cn";
import { useTeamPath } from "@/team/TeamScope";
import { ProjectIcon } from "@/components/ProjectIcon";

const SORT_LABELS: Record<TaskSortBy, string> = {
  position: "Manual",
  created: "Created",
  updated: "Updated",
  priority: "Priority",
  title: "Title",
};

const SORT_ICONS: Record<TaskSortBy, React.ReactNode> = {
  position: <GripVertical size={13} />,
  created: <CalendarPlus size={13} />,
  updated: <History size={13} />,
  priority: <BarChart3 size={13} />,
  title: <Type size={13} />,
};

function scopeTitle(): string {
  const scope = useFilterStore.getState().scope;
  if (scope.kind === "all") return "All Issues";
  if (scope.kind === "noProject") return "No project";
  return "Project";
}

/**
 * The header of the issues: the title, the view switch, New issue, and the
 * filters. Embedded in the page of a project, it leaves out the title, the
 * links of the project and the project filter, which the page shows itself.
 */
export function Toolbar({ embedded = false }: { embedded?: boolean } = {}) {
  const path = useTeamPath();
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
  const activeProjects = (projects.data ?? []).filter(
    (p) => p.status === "active",
  );
  const currentProject =
    scope.kind === "project"
      ? (activeProjects.find((p) => p.id === scope.id) ?? null)
      : null;

  const title = currentProject ? currentProject.name : scopeTitle();
  const hasFilters =
    status.length > 0 || priority.length > 0 || search.trim().length > 0;

  const pill =
    "inline-flex h-7 items-center gap-1.5 rounded-[var(--radius-md)] border px-2.5 text-[13px] transition-colors focus-ring";
  const pillIdle =
    "border-[var(--color-border)] text-[var(--color-muted)] hover:border-[var(--color-line-strong)] hover:bg-[var(--color-elevated)]/60 hover:text-[var(--color-fg)]";
  const pillActive =
    "border-[color-mix(in_srgb,var(--color-accent)_55%,transparent)] bg-[color-mix(in_srgb,var(--color-accent)_14%,transparent)] text-[var(--color-fg-strong)]";
  const countBadge =
    "rounded-full bg-[var(--color-accent)] px-1.5 text-[10px] font-semibold leading-[15px] text-white";

  function segBtn(target: "list" | "board", label: string, icon: React.ReactNode) {
    const on = view === target;
    return (
      <button
        onClick={() => setView(target)}
        className={cn(
          "flex h-6 w-7 items-center justify-center rounded-[var(--radius-sm)] transition-colors",
          on
            ? "bg-[var(--color-elevated)] text-[var(--color-fg-strong)] shadow-sm"
            : "text-[var(--color-faint)] hover:text-[var(--color-fg)]",
        )}
        title={label}
      >
        {icon}
      </button>
    );
  }

  // The view switch and New issue: in the title row, or at the end of the
  // filter row when the page of a project embeds the toolbar.
  const actions = (
    <>
      {/* View switch */}
      <div className="flex items-center rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/40 p-0.5">
        {segBtn("list", "List view", <ListIcon size={15} />)}
        {segBtn("board", "Board view", <LayoutGrid size={15} />)}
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
        <span className={embedded ? "hidden" : "hidden sm:inline"}>New issue</span>
        <span className={embedded ? undefined : "sm:hidden"}>New</span>
      </Button>
    </>
  );

  return (
    <div className="relative z-30 flex flex-col gap-2.5 border-b border-[var(--color-border)] bg-[var(--color-surface)]/80 px-4 py-3 backdrop-blur-sm">
      {!embedded && (
        <div className="flex items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2.5">
          {currentProject && (
            <ProjectIcon project={currentProject} size={17} dotClassName="h-3 w-3 rounded-[4px]" glow />
          )}
          <h1 className="truncate text-[15px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
            {title}
          </h1>
        </div>

        <div className="flex items-center gap-2">
          {currentProject && (
            <Link
              to={path(`/projects/${currentProject.id}/bot`)}
              className={cn(pill, pillIdle, "text-[12px]")}
              title="The channel of this project, where you talk to its bot"
              aria-label="Bot"
            >
              <Bot size={13} />
              <span className="hidden sm:inline">Bot</span>
            </Link>
          )}
          {currentProject && (
            <Link
              to={path(`/projects/${currentProject.id}/workflow`)}
              className={cn(pill, pillIdle, "text-[12px]")}
              title="The workflow of this project"
              aria-label="Workflow"
            >
              <WorkflowIcon size={13} />
              <span className="hidden sm:inline">Workflow</span>
            </Link>
          )}
          {actions}
        </div>
      </div>
      )}

      {/* Filter row */}
      <div className="flex flex-wrap items-center gap-2">
        {/* Status multiselect */}
        <Dropdown
          trigger={
            <button className={cn(pill, status.length ? pillActive : pillIdle)}>
              <SlidersHorizontal size={13} />
              Status
              {status.length > 0 && (
                <span className={countBadge}>{status.length}</span>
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
            <button className={cn(pill, priority.length ? pillActive : pillIdle)}>
              <PriorityIcon priority={3} size={13} />
              Priority
              {priority.length > 0 && (
                <span className={countBadge}>{priority.length}</span>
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
        {!embedded && (
        <Dropdown
          trigger={
            <button
              className={cn(
                pill,
                scope.kind === "project" ? pillActive : pillIdle,
              )}
            >
              {currentProject ? (
                <ProjectIcon project={currentProject} size={13} />
              ) : (
                <span className="h-2.5 w-2.5 rounded-[3px] border border-[var(--color-faint)]" />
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
                No project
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
                    <ProjectIcon project={p} size={13} />
                    {p.name}
                  </span>
                </DropdownItem>
              ))}
            </>
          )}
        </Dropdown>
        )}

        {/* Sort */}
        <Dropdown
          align="right"
          trigger={
            <button className={cn(pill, pillIdle)}>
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
                  <span className="text-[var(--color-muted)]">{SORT_ICONS[key]}</span>
                  {SORT_LABELS[key]}
                </DropdownItem>
              ))}
              <div className="my-1 border-t border-[var(--color-hairline)]" />
              <DropdownItem
                selected={sortDir === "asc"}
                onClick={() => setSort(sortBy, "asc")}
              >
                <ArrowUp size={13} className="text-[var(--color-muted)]" />
                Ascending
              </DropdownItem>
              <DropdownItem
                selected={sortDir === "desc"}
                onClick={() => setSort(sortBy, "desc")}
              >
                <ArrowDown size={13} className="text-[var(--color-muted)]" />
                Descending
              </DropdownItem>
            </>
          )}
        </Dropdown>

        {/* Search */}
        <div className={cn("relative", embedded ? "ml-auto" : "w-full sm:ml-auto sm:w-auto")}>
          <Search
            size={13}
            className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-[var(--color-faint)]"
          />
          <input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search…"
            className={cn(
              "h-7 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/40 pl-7 pr-2 text-[13px] text-[var(--color-fg)] placeholder:text-[var(--color-faint)] outline-none transition-[border-color,box-shadow,width] duration-150 focus:border-[var(--color-accent)] focus:shadow-[0_0_0_3px_color-mix(in_srgb,var(--color-accent)_18%,transparent)]",
              embedded ? "w-32 focus:w-44" : "w-full sm:w-48 sm:focus:w-56",
            )}
          />
        </div>

        {hasFilters && (
          <button
            onClick={clearFilters}
            className="inline-flex h-7 items-center gap-1 rounded-[var(--radius-md)] px-2 text-[12px] text-[var(--color-faint)] transition-colors hover:text-[var(--color-fg)] focus-ring"
          >
            <X size={12} /> Clear
          </button>
        )}

        {embedded && <div className="flex items-center gap-2">{actions}</div>}
      </div>
    </div>
  );
}
