import { useEffect } from "react";
import { useUIStore } from "@/store/useUIStore";

/**
 * Global keyboard shortcuts. `c` opens the create-issue modal when not typing
 * into a field and no modal is already open.
 */
export function useShortcuts() {
  const openCreateTask = useUIStore((s) => s.openCreateTask);
  const taskModalMode = useUIStore((s) => s.taskModal.mode);

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.isContentEditable)
      ) {
        return;
      }
      if (e.key === "c" && taskModalMode === "closed") {
        e.preventDefault();
        openCreateTask();
      }
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [openCreateTask, taskModalMode]);
}
