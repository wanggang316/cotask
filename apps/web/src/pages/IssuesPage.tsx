import { Toolbar } from "@/components/Toolbar";
import { RoomPanel } from "@/components/room/RoomPanel";
import { ListView } from "@/views/ListView";
import { BoardView } from "@/views/BoardView";
import { useFilterStore } from "@/store/useFilterStore";
import { useUIStore } from "@/store/useUIStore";

export function IssuesPage() {
  const view = useFilterStore((s) => s.view);
  const roomTaskId = useUIStore((s) => s.roomTaskId);
  return (
    <div className="flex h-full">
      <div className="flex h-full min-w-0 flex-1 flex-col">
        <Toolbar />
        <div className="min-h-0 flex-1">
          {view === "list" ? <ListView /> : <BoardView />}
        </div>
      </div>
      {roomTaskId && <RoomPanel taskId={roomTaskId} />}
    </div>
  );
}
