import { Toolbar } from "@/components/Toolbar";
import { ListView } from "@/views/ListView";
import { BoardView } from "@/views/BoardView";
import { useFilterStore } from "@/store/useFilterStore";

export function IssuesPage() {
  const view = useFilterStore((s) => s.view);
  return (
    <div className="flex h-full flex-col">
      <Toolbar />
      <div className="min-h-0 flex-1">
        {view === "list" ? <ListView /> : <BoardView />}
      </div>
    </div>
  );
}
