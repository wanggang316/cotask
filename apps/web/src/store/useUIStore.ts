import { create } from "zustand";
import type { Task, TaskStatus } from "@cotask/core";

interface UIState {
  taskModal:
    | { mode: "closed" }
    | { mode: "create"; status?: TaskStatus; projectId?: string | null; stateId?: string }
    | { mode: "edit"; task: Task };
  projectModalOpen: boolean;
  labelModalOpen: boolean;
  /** The task whose room is open in the panel on the right, if any. */
  roomTaskId: string | null;
  /** On a small screen the navigation is a drawer; this says if it is open. */
  navOpen: boolean;

  openCreateTask: (opts?: {
    status?: TaskStatus;
    projectId?: string | null;
    stateId?: string;
  }) => void;
  openEditTask: (task: Task) => void;
  closeTaskModal: () => void;
  openProjectModal: () => void;
  closeProjectModal: () => void;
  openLabelModal: () => void;
  closeLabelModal: () => void;
  /** Opens the room of a task, or closes it when it is the open one. */
  toggleRoom: (taskId: string) => void;
  openRoom: (taskId: string) => void;
  closeRoom: () => void;
  openNav: () => void;
  closeNav: () => void;
}

export const useUIStore = create<UIState>((set) => ({
  taskModal: { mode: "closed" },
  projectModalOpen: false,
  labelModalOpen: false,
  roomTaskId: null,
  navOpen: false,

  openCreateTask: (opts) =>
    set({
      taskModal: {
        mode: "create",
        status: opts?.status,
        projectId: opts?.projectId,
        stateId: opts?.stateId,
      },
    }),
  openEditTask: (task) => set({ taskModal: { mode: "edit", task } }),
  closeTaskModal: () => set({ taskModal: { mode: "closed" } }),
  openProjectModal: () => set({ projectModalOpen: true }),
  closeProjectModal: () => set({ projectModalOpen: false }),
  openLabelModal: () => set({ labelModalOpen: true }),
  closeLabelModal: () => set({ labelModalOpen: false }),
  toggleRoom: (taskId) =>
    set((st) => ({ roomTaskId: st.roomTaskId === taskId ? null : taskId })),
  openRoom: (taskId) => set({ roomTaskId: taskId }),
  closeRoom: () => set({ roomTaskId: null }),
  openNav: () => set({ navOpen: true }),
  closeNav: () => set({ navOpen: false }),
}));
