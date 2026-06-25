import { useMemo } from "react";
import type { TaskFilter } from "@cotask/core";
import { useFilterStore } from "@/store/useFilterStore";

/**
 * Derive the API TaskFilter from the sidebar scope + filter store.
 */
export function useTaskFilter(): TaskFilter {
  const scope = useFilterStore((s) => s.scope);
  const status = useFilterStore((s) => s.status);
  const priority = useFilterStore((s) => s.priority);
  const labels = useFilterStore((s) => s.labels);
  const search = useFilterStore((s) => s.search);
  const sortBy = useFilterStore((s) => s.sortBy);
  const sortDir = useFilterStore((s) => s.sortDir);

  return useMemo<TaskFilter>(() => {
    const filter: TaskFilter = { sortBy, sortDir };
    if (status.length) filter.status = status;
    if (priority.length) filter.priority = priority;
    if (labels.length) filter.label = labels;
    if (search.trim()) filter.search = search.trim();

    if (scope.kind === "noProject") filter.noProject = true;
    else if (scope.kind === "project") filter.projectId = scope.id;

    return filter;
  }, [scope, status, priority, labels, search, sortBy, sortDir]);
}
