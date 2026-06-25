import { create } from "zustand";
import type { Priority, TaskSortBy, SortDir, TaskStatus } from "@cotask/core";

export type ViewMode = "list" | "board";

/**
 * A "scope" is a sidebar selection that constrains the project dimension:
 *  - { kind: "all" }            → every issue
 *  - { kind: "noProject" }      → inbox (tasks with no project)
 *  - { kind: "project", id }    → a single project
 */
export type Scope =
  | { kind: "all" }
  | { kind: "noProject" }
  | { kind: "project"; id: string };

interface FilterState {
  view: ViewMode;
  scope: Scope;
  status: TaskStatus[];
  priority: Priority[];
  labels: string[];
  search: string;
  sortBy: TaskSortBy;
  sortDir: SortDir;

  setView: (view: ViewMode) => void;
  setScope: (scope: Scope) => void;
  toggleStatus: (s: TaskStatus) => void;
  togglePriority: (p: Priority) => void;
  toggleLabel: (id: string) => void;
  setSearch: (q: string) => void;
  setSort: (sortBy: TaskSortBy, sortDir: SortDir) => void;
  clearFilters: () => void;
}

export const useFilterStore = create<FilterState>((set) => ({
  view: "list",
  scope: { kind: "all" },
  status: [],
  priority: [],
  labels: [],
  search: "",
  sortBy: "position",
  sortDir: "asc",

  setView: (view) => set({ view }),
  setScope: (scope) => set({ scope }),
  toggleStatus: (s) =>
    set((st) => ({
      status: st.status.includes(s)
        ? st.status.filter((x) => x !== s)
        : [...st.status, s],
    })),
  togglePriority: (p) =>
    set((st) => ({
      priority: st.priority.includes(p)
        ? st.priority.filter((x) => x !== p)
        : [...st.priority, p],
    })),
  toggleLabel: (id) =>
    set((st) => ({
      labels: st.labels.includes(id)
        ? st.labels.filter((x) => x !== id)
        : [...st.labels, id],
    })),
  setSearch: (search) => set({ search }),
  setSort: (sortBy, sortDir) => set({ sortBy, sortDir }),
  clearFilters: () => set({ status: [], priority: [], labels: [], search: "" }),
}));
