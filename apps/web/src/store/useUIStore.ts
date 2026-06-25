import { create } from "zustand";
import type { Task, TaskStatus } from "@cotask/core";

interface UIState {
  taskModal:
    | { mode: "closed" }
    | { mode: "create"; status?: TaskStatus; projectId?: string | null }
    | { mode: "edit"; task: Task };
  projectModalOpen: boolean;
  labelModalOpen: boolean;

  openCreateTask: (opts?: { status?: TaskStatus; projectId?: string | null }) => void;
  openEditTask: (task: Task) => void;
  closeTaskModal: () => void;
  openProjectModal: () => void;
  closeProjectModal: () => void;
  openLabelModal: () => void;
  closeLabelModal: () => void;
}

export const useUIStore = create<UIState>((set) => ({
  taskModal: { mode: "closed" },
  projectModalOpen: false,
  labelModalOpen: false,

  openCreateTask: (opts) =>
    set({ taskModal: { mode: "create", status: opts?.status, projectId: opts?.projectId } }),
  openEditTask: (task) => set({ taskModal: { mode: "edit", task } }),
  closeTaskModal: () => set({ taskModal: { mode: "closed" } }),
  openProjectModal: () => set({ projectModalOpen: true }),
  closeProjectModal: () => set({ projectModalOpen: false }),
  openLabelModal: () => set({ labelModalOpen: true }),
  closeLabelModal: () => set({ labelModalOpen: false }),
}));
