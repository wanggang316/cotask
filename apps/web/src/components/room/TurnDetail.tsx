import { useEffect, useRef } from "react";
import { ChevronLeft } from "lucide-react";
import { TimelineItem } from "@/components/chat/TaskTimeline";
import { Button } from "@/components/ui/Button";
import { useCancelTurn, useTurnMessages } from "@/hooks/roomQueries";

/**
 * The detail of one turn: the thinking, tool calls and text of the agent.
 * The room shows a turn as one row; this is where its work is visible.
 */
export function TurnDetail({
  taskId,
  jobId,
  live,
  onBack,
}: {
  taskId: string;
  jobId: string;
  live: boolean;
  onBack: () => void;
}) {
  const messages = useTurnMessages(jobId, live);
  const cancel = useCancelTurn(taskId);
  const list = messages.data ?? [];
  const endRef = useRef<HTMLDivElement>(null);
  const count = list.length;
  useEffect(() => {
    if (live) endRef.current?.scrollIntoView({ block: "end" });
  }, [count, live]);

  return (
    <>
      <div className="flex items-center gap-2 border-b border-[var(--color-border)] px-3 py-2">
        <button
          onClick={onBack}
          className="inline-flex h-7 items-center gap-1 rounded-[var(--radius-md)] pl-1 pr-2 text-[12.5px] text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
        >
          <ChevronLeft size={14} />
          Activity
        </button>
        {live && (
          <span className="inline-flex items-center gap-1.5 text-[11px] font-medium uppercase tracking-[0.06em] text-[var(--color-faint)]">
            <span className="h-2 w-2 animate-pulse rounded-full bg-[var(--color-accent)]" />
            Working
          </span>
        )}
        {live && (
          <Button
            variant="danger"
            size="sm"
            className="ml-auto"
            disabled={cancel.isPending}
            onClick={() => cancel.mutate(jobId)}
          >
            Stop turn
          </Button>
        )}
      </div>
      <div className="min-h-0 flex-1 space-y-2.5 overflow-y-auto px-4 py-4">
        {list.length === 0 ? (
          <div className="text-[12.5px] text-[var(--color-faint)]">
            {live ? "Waiting for the agent…" : "This turn has no recorded output."}
          </div>
        ) : (
          list.map((m) => <TimelineItem key={`${m.taskId}-${m.seq}`} msg={m} />)
        )}
        <div ref={endRef} />
      </div>
    </>
  );
}
