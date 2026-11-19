import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { ArrowUp, Pencil, X } from "lucide-react";
import type { ProjectState, Room } from "@cotask/core";
import { api } from "@/lib/api";
import { queryKeys, useUpdateTask } from "@/hooks/queries";
import {
  roomKeys,
  usePostRoomMessage,
  useProjectStates,
  useRoom,
  useRoomEvents,
  useRoomStream,
} from "@/hooks/roomQueries";
import { useUIStore } from "@/store/useUIStore";
import { RoomStatus } from "@/components/RoomStatus";
import { StatePicker } from "@/components/pickers";
import { cn } from "@/lib/cn";
import { RoomDecision } from "./RoomDecision";
import { RoomTimeline } from "./RoomTimeline";
import { TurnDetail } from "./TurnDetail";
import { roleColor } from "./roles";

/**
 * The room of one task, in a panel on the right of the issues view. It shows
 * the timeline of the task, the decision that waits for the person, and a
 * composer. A click on a turn opens the detail of that turn in the panel.
 */
export function RoomPanel({ taskId }: { taskId: string }) {
  const qc = useQueryClient();
  const closeRoom = useUIStore((s) => s.closeRoom);
  const openEditTask = useUIStore((s) => s.openEditTask);
  const [turnJobId, setTurnJobId] = useState<string | null>(null);

  const task = useQuery({
    queryKey: queryKeys.task(taskId),
    queryFn: () => api.tasks.get(taskId),
  });
  const room = useRoom(taskId);
  const events = useRoomEvents(taskId);
  const states = useProjectStates(task.data?.projectId);
  const updateTask = useUpdateTask();
  useRoomStream(taskId);

  // A workflow can move the task; read it again when the room changes.
  const lastSeq = room.data?.lastSeq;
  useEffect(() => {
    void qc.invalidateQueries({ queryKey: queryKeys.task(taskId) });
  }, [qc, taskId, lastSeq, room.data?.status]);

  // The detail of a turn belongs to one task.
  useEffect(() => setTurnJobId(null), [taskId]);

  function moveTo(state: ProjectState) {
    updateTask.mutate(
      { id: taskId, input: { stateId: state.id } },
      {
        onSuccess: () => {
          void qc.invalidateQueries({ queryKey: roomKeys.room(taskId) });
          void qc.invalidateQueries({ queryKey: roomKeys.events(taskId) });
        },
      },
    );
  }

  const t = task.data;
  const r = room.data;

  return (
    <aside
      aria-label={t ? `Room of ${t.identifier}` : "Room"}
      className="flex h-full w-[560px] max-w-[62vw] shrink-0 animate-fade flex-col border-l border-[var(--color-line-strong)] bg-[var(--color-surface)] shadow-[-18px_0_40px_-24px_#000000cc]"
    >
      <header className="flex flex-col gap-2.5 border-b border-[var(--color-border)] px-4 py-3">
        <div className="flex items-center gap-2">
          <span className="font-mono text-[12px] tracking-tight text-[var(--color-muted)]">
            {t?.identifier ?? "…"}
          </span>
          {r && <RoomStatus status={r.status} detail={r.detail} />}
          {r && r.status === "working" && r.detail && (
            <span className="truncate text-[11px] text-[var(--color-faint)]">{r.detail}</span>
          )}
          <div className="ml-auto flex items-center gap-1">
            {t && states.data && states.data.length > 0 && (
              <StatePicker value={t.stateId} states={states.data} onChange={moveTo} align="right" />
            )}
            {t && (
              <button
                onClick={() => openEditTask(t)}
                className="rounded-[var(--radius-sm)] p-1.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
                aria-label="Edit issue"
                title="Edit issue"
              >
                <Pencil size={14} />
              </button>
            )}
            <button
              onClick={closeRoom}
              className="rounded-[var(--radius-sm)] p-1.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
              aria-label="Close room"
              title="Close"
            >
              <X size={15} />
            </button>
          </div>
        </div>
        <h2 className="text-[16px] font-semibold leading-snug tracking-tight text-[var(--color-fg-strong)]">
          {t?.title ?? ""}
        </h2>
        {r && r.roles.length > 0 && <Roles room={r} />}
        {r?.run?.waiting && (
          <p className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-warm)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-warm)_8%,transparent)] px-2.5 py-1.5 text-[12px] text-[var(--color-fg)]">
            {r.run.waiting}
          </p>
        )}
      </header>

      {turnJobId ? (
        <TurnDetail
          taskId={taskId}
          jobId={turnJobId}
          live={r?.run?.waitKind === "turn" && r.run.jobId === turnJobId}
          onBack={() => setTurnJobId(null)}
        />
      ) : (
        <>
          <RoomTimeline
            events={events.data ?? []}
            loading={events.isLoading}
            room={r}
            task={t}
            onOpenTurn={setTurnJobId}
          />
          <footer className="flex flex-col gap-2.5 border-t border-[var(--color-border)] px-4 py-3">
            {r && t && (
              <RoomDecision room={r} task={t} states={states.data ?? []} onMove={moveTo} />
            )}
            <RoomComposer taskId={taskId} room={r} projectId={t?.projectId ?? null} />
          </footer>
        </>
      )}
    </aside>
  );
}

function Roles({ room }: { room: Room }) {
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {room.roles.map((role) => (
        <span
          key={role.role}
          className="inline-flex items-center gap-1.5 rounded-full border border-[var(--color-hairline)] bg-[var(--color-bg)]/40 py-0.5 pl-1.5 pr-2 text-[11px] text-[var(--color-muted)]"
          title={role.agentName ? `${role.role}: ${role.agentName}` : `${role.role} has no agent`}
        >
          <span
            className="h-1.5 w-1.5 rounded-full"
            style={{ backgroundColor: roleColor(role.role) }}
          />
          {role.role}
          <span className={role.agentName ? "text-[var(--color-faint)]" : "text-[var(--color-warm)]"}>
            {role.agentName || "no agent"}
          </span>
        </span>
      ))}
    </div>
  );
}

function RoomComposer({
  taskId,
  room,
  projectId,
}: {
  taskId: string;
  room: Room | undefined;
  projectId: string | null;
}) {
  const [draft, setDraft] = useState("");
  const post = usePostRoomMessage(taskId);
  const ref = useRef<HTMLTextAreaElement>(null);

  // Auto-grow the textarea up to a cap.
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [draft]);

  function submit() {
    const text = draft.trim();
    if (!text || post.isPending) return;
    post.mutate(text, { onSuccess: () => setDraft("") });
  }

  const waitsForReply = room?.run?.waitKind === "input";
  const hasWorkflow = (room?.roles.length ?? 0) > 0;

  if (room && !hasWorkflow) {
    return <NoWorkflow projectId={projectId} />;
  }

  return (
    <div>
      <div className="flex items-end gap-2 rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-panel)] px-3 py-2 shadow-[inset_0_1px_2px_#00000026] focus-within:border-[var(--color-accent)] focus-within:shadow-[inset_0_1px_2px_#00000026,0_0_0_3px_color-mix(in_srgb,var(--color-accent)_18%,transparent)]">
        <textarea
          ref={ref}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              submit();
            }
          }}
          rows={1}
          aria-label="Message the room"
          placeholder={waitsForReply ? "Reply…" : "Write to the room…"}
          className="max-h-[160px] min-h-[24px] flex-1 resize-none bg-transparent text-[13px] leading-relaxed text-[var(--color-fg)] placeholder:text-[var(--color-faint)] outline-none"
        />
        <button
          onClick={submit}
          disabled={!draft.trim() || post.isPending}
          title="Send"
          aria-label="Send"
          className={cn(
            "flex h-7 w-7 shrink-0 items-center justify-center rounded-[var(--radius-md)] text-white transition-[filter,opacity] focus-ring",
            "bg-gradient-to-b from-[var(--color-accent-hover)] to-[var(--color-accent)] shadow-[var(--shadow-sm),inset_0_1px_0_0_#ffffff33] hover:brightness-110",
            "disabled:pointer-events-none disabled:opacity-40",
          )}
        >
          <ArrowUp size={16} />
        </button>
      </div>
      <div className="mt-1.5 px-1 text-[11px] text-[var(--color-faint)]">
        {waitsForReply
          ? "An agent waits for your reply."
          : "The next agent turn receives your message."}
      </div>
    </div>
  );
}

function NoWorkflow({ projectId }: { projectId: string | null }) {
  return (
    <div className="rounded-[var(--radius-lg)] border border-dashed border-[var(--color-border)] px-3 py-2.5 text-[12.5px] leading-relaxed text-[var(--color-muted)]">
      This project has no workflow, so no agent works in this room.{" "}
      {projectId && (
        <Link
          to={`/projects/${projectId}/workflow`}
          className="text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
        >
          Set up the workflow
        </Link>
      )}
    </div>
  );
}
