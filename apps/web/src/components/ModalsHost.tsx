import { TaskModal } from "./TaskModal";
import { ProjectModal } from "./ProjectModal";
import { useUIStore } from "@/store/useUIStore";

/**
 * Renders the globally-controlled modals (task create/edit, project)
 * driven by the UI store.
 */
export function ModalsHost() {
  const taskModal = useUIStore((s) => s.taskModal);
  const closeTaskModal = useUIStore((s) => s.closeTaskModal);
  const projectModalOpen = useUIStore((s) => s.projectModalOpen);
  const closeProjectModal = useUIStore((s) => s.closeProjectModal);

  return (
    <>
      <TaskModal
        open={taskModal.mode !== "closed"}
        onClose={closeTaskModal}
        task={taskModal.mode === "edit" ? taskModal.task : null}
        defaultStatus={taskModal.mode === "create" ? taskModal.status : undefined}
        defaultProjectId={
          taskModal.mode === "create" ? taskModal.projectId ?? null : null
        }
        defaultStateId={
          taskModal.mode === "create" ? taskModal.stateId ?? null : null
        }
      />
      <ProjectModal open={projectModalOpen} onClose={closeProjectModal} />
    </>
  );
}
