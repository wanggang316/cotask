import { useEffect, useRef, useState, type CSSProperties } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { ArrowUp, ChevronRight, PanelRightClose, Paperclip, Pencil, X } from "lucide-react";
import { DrawerTab } from "@/components/ui/Drawer";
import type { ProjectState, Room, Task } from "@cotask/core";
import { api } from "@/lib/api";
import { queryKeys, useTasks, useUpdateTask } from "@/hooks/queries";
import {
  roomKeys,
  useAttachments,
  usePostRoomMessage,
  useProjectStates,
  useRoom,
  useRoomEvents,
  useRoomStream,
  useUploadAttachments,
} from "@/hooks/roomQueries";
import { useUIStore } from "@/store/useUIStore";
import { useResizableWidth } from "@/hooks/useResizableWidth";
import { SCROLL_FADE, useScrollFade } from "@/hooks/useScrollFade";
import { useVisualViewport } from "@/hooks/useVisualViewport";
import { useParentWidth, useWindowWidth } from "@/hooks/useElementWidth";
import { ROOM_WIDTH, roomLimits } from "@/lib/panelWidths";
import { ResizeHandle } from "@/components/ui/ResizeHandle";
import { RoomStatus } from "@/components/RoomStatus";
import { StatePicker } from "@/components/pickers";
import { cn } from "@/lib/cn";
import { RoomDecision } from "./RoomDecision";
import { RoomFiles } from "./RoomFiles";
import { RoomPullRequests } from "./RoomPullRequests";
import { RoomWakeups } from "./RoomWakeups";
import { RoomTimeline } from "./RoomTimeline";
import { TurnDetail } from "./TurnDetail";
import { OWNER_ROLE, roleColor } from "./roles";
import { useTeamPath } from "@/team/TeamScope";

/**
 * The room of one task, in a panel on the right of the issues view. It shows
 * the timeline of the task, the decision that waits for the person, and a
 * composer. A click on a turn opens the detail of that turn in the panel.
 */
export function RoomPanel({
  taskId,
  floating = false,
}: {
  taskId: string;
  /** Floats over the page from the right edge, like a drawer, instead of
   * taking a column of the page. */
  floating?: boolean;
}) {
  const qc = useQueryClient();
  const closeRoom = useUIStore((s) => s.closeRoom);
  const openEditTask = useUIStore((s) => s.openEditTask);
  const [turnJobId, setTurnJobId] = useState<string | null>(null);
  // A floating room can be collapsed to a tab on the edge; it keeps what was
  // typed in it.
  const [collapsed, setCollapsed] = useState(false);

  const task = useQuery({
    queryKey: queryKeys.task(taskId),
    queryFn: () => api.tasks.get(taskId),
  });
  const room = useRoom(taskId);
  const events = useRoomEvents(taskId);
  const states = useProjectStates(task.data?.projectId);
  const updateTask = useUpdateTask();
  const files = useAttachments(taskId);
  const upload = useUploadAttachments(taskId);
  const [dropping, setDropping] = useState(false);
  const panel = useRef<HTMLElement>(null);
  const windowWidth = useWindowWidth();
  // A docked room shares the page with the board; a floating room covers it.
  const pageWidth = useParentWidth(panel, !floating);
  const resizable = useResizableWidth({
    storageKey: "cotask.width.room",
    initial: ROOM_WIDTH.initial,
    ...roomLimits(windowWidth, pageWidth),
  });
  const viewport = useVisualViewport();
  const decisions = useScrollFade<HTMLDivElement>();
  useRoomStream(taskId);

  function attach(list: FileList | File[] | null | undefined) {
    const picked = Array.from(list ?? []);
    if (picked.length > 0 && !upload.isPending) upload.mutate(picked);
  }

  // A workflow can move the task; read it again when the room changes.
  const lastSeq = room.data?.lastSeq;
  useEffect(() => {
    void qc.invalidateQueries({ queryKey: queryKeys.task(taskId) });
  }, [qc, taskId, lastSeq, room.data?.status]);

  // The detail of a turn belongs to one task, and another task opens the room.
  useEffect(() => {
    setTurnJobId(null);
    setCollapsed(false);
  }, [taskId]);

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

  const hidden = floating && collapsed;

  return (
    <>
    {hidden && <DrawerTab label={t ? t.identifier : "Room"} onOpen={() => setCollapsed(false)} />}
    <aside
      ref={panel}
      aria-label={t ? `Room of ${t.identifier}` : "Room"}
      hidden={hidden}
      className={cn(
        "fixed inset-x-0 top-[var(--room-top,0px)] z-40 flex h-[var(--room-h,100dvh)] w-full flex-col bg-[var(--color-surface)] md:w-[var(--room-w)] md:max-w-[62vw] md:border-l md:border-[var(--color-line-strong)]",
        floating
          ? "animate-drawer-md md:inset-x-auto md:right-0 md:top-0 md:h-dvh md:shadow-[var(--shadow-lg)]"
          : "animate-fade md:relative md:inset-auto md:z-auto md:h-full md:shrink-0",
        hidden && "!hidden",
      )}
      style={
        {
          "--room-w": `${resizable.width}px`,
          // On a phone the room fills the visible part of the page, so the
          // on-screen keyboard does not cover the composer.
          ...(viewport && {
            "--room-h": `${viewport.height}px`,
            "--room-top": `${viewport.offsetTop}px`,
          }),
        } as CSSProperties
      }
      onPaste={(e) => {
        // Pasted text stays with the field that has the focus.
        if (e.clipboardData.files.length === 0) return;
        e.preventDefault();
        attach(e.clipboardData.files);
      }}
      onDragOver={(e) => {
        if (!e.dataTransfer.types.includes("Files")) return;
        e.preventDefault();
        setDropping(true);
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDropping(false);
      }}
      onDrop={(e) => {
        if (!e.dataTransfer.types.includes("Files")) return;
        e.preventDefault();
        setDropping(false);
        attach(e.dataTransfer.files);
      }}
    >
      <ResizeHandle label="Resize the room" edge="left" resizable={resizable} />
      {dropping && (
        <div className="pointer-events-none absolute inset-2 z-10 flex items-center justify-center rounded-[var(--radius-lg)] border border-dashed border-[var(--color-accent)] bg-[color-mix(in_srgb,var(--color-accent)_10%,var(--color-surface))] text-[13px] text-[var(--color-fg)]">
          Drop the files to add them to this issue
        </div>
      )}
      {/* The header and the footer each take at most 30% of the room, so the
          timeline always keeps the rest. Their content scrolls inside. */}
      <header className="flex max-h-[30%] shrink-0 flex-col gap-2.5 border-b border-[var(--color-border)] px-4 py-3">
        <div className="flex items-center gap-2">
          <span className="shrink-0 whitespace-nowrap font-mono text-[12px] tracking-tight text-[var(--color-muted)]">
            {t?.identifier ?? "…"}
          </span>
          {r && <RoomStatus status={r.status} detail={r.detail} />}
          {r && r.status === "working" && r.detail && (
            <span className="hidden min-w-0 truncate text-[11px] text-[var(--color-faint)] sm:inline">{r.detail}</span>
          )}
          <div className="ml-auto flex shrink-0 items-center gap-1">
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
            {floating && (
              <button
                onClick={() => setCollapsed(true)}
                className="rounded-[var(--radius-sm)] p-1.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
                aria-label="Collapse room"
                title="Collapse"
              >
                <PanelRightClose size={15} />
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
        <div className="-mx-4 flex min-h-0 flex-col gap-2.5 overflow-y-auto px-4">
          <h2 className="text-[16px] font-semibold leading-snug tracking-tight text-[var(--color-fg-strong)]">
            {t?.title ?? ""}
          </h2>
          {t?.parentId && <ParentLink parentId={t.parentId} />}
          {r && r.roles.length > 0 && <Roles room={r} />}
          {t && <SubTasks taskId={t.id} />}
          <RoomFiles taskId={taskId} files={files.data ?? []} />
          {t?.projectId && <RoomPullRequests taskId={taskId} pullRequests={t.pullRequests} />}
          {t?.projectId && t.status !== "done" && t.status !== "canceled" && <RoomWakeups taskId={taskId} />}
          {r?.run?.waiting && (
            <p className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-warm)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-warm)_8%,transparent)] px-2.5 py-1.5 text-[12px] text-[var(--color-fg)]">
              {r.run.waiting}
            </p>
          )}
        </div>
      </header>

      {turnJobId ? (
        <TurnDetail
          taskId={taskId}
          jobId={turnJobId}
          live={
            (r?.run?.waitKind === "turn" && r.run.jobId === turnJobId) ||
            (!!r?.owner?.working && r.owner.jobId === turnJobId)
          }
          onBack={() => setTurnJobId(null)}
        />
      ) : (
        <>
          <RoomTimeline
            events={events.data ?? []}
            loading={events.isLoading}
            room={r}
            task={t}
            files={files.data}
            onOpenTurn={setTurnJobId}
          />
          <footer className="flex max-h-[30%] shrink-0 flex-col gap-2.5 overflow-y-auto border-t border-[var(--color-border)] px-4 py-3">
            {r && t && (
              <div
                ref={decisions.ref}
                data-testid="decisions"
                onScroll={decisions.onScroll}
                className={cn(
                  "-mx-4 flex min-h-0 flex-col gap-2.5 overflow-y-auto px-4 empty:hidden",
                  decisions.more && SCROLL_FADE,
                )}
              >
                <RoomDecision room={r} task={t} states={states.data ?? []} onMove={moveTo} />
              </div>
            )}
            <RoomComposer
              taskId={taskId}
              room={r}
              projectId={t?.projectId ?? null}
              onAttach={attach}
              uploading={upload.isPending}
              uploadError={upload.error}
            />
          </footer>
        </>
      )}
    </aside>
    </>
  );
}

function Roles({ room }: { room: Room }) {
  // The owner is first: it is the party that the person talks to.
  const roles = [
    ...room.roles.filter((r) => r.role === OWNER_ROLE),
    ...room.roles.filter((r) => r.role !== OWNER_ROLE),
  ];
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {roles.map((role) => {
        const name = role.label || role.role;
        const working = role.role === OWNER_ROLE && !!room.owner?.working;
        return (
          <span
            key={role.role}
            className="inline-flex items-center gap-1.5 rounded-full border border-[var(--color-hairline)] bg-[var(--color-bg)]/40 py-0.5 pl-1.5 pr-2 text-[11px] text-[var(--color-muted)]"
            title={
              role.agentName
                ? `${name}: ${role.agentName}${working ? ", working" : ""}`
                : `${name} has no agent`
            }
          >
            <span
              className={cn("h-1.5 w-1.5 rounded-full", working && "animate-pulse")}
              style={{ backgroundColor: roleColor(role.role) }}
            />
            {name}
            <span className={role.agentName ? "text-[var(--color-faint)]" : "text-[var(--color-warm)]"}>
              {role.agentName || "no agent"}
            </span>
            {working && <span className="text-[var(--color-accent)]">working</span>}
          </span>
        );
      })}
    </div>
  );
}

/** For a sub-task: a link to the room of its parent. */
function ParentLink({ parentId }: { parentId: string }) {
  const openRoom = useUIStore((s) => s.openRoom);
  const parent = useQuery({
    queryKey: queryKeys.task(parentId),
    queryFn: () => api.tasks.get(parentId),
  });
  return (
    <button
      onClick={() => openRoom(parentId)}
      title={parent.data?.title}
      className="self-start text-[12px] text-[var(--color-muted)] underline-offset-2 transition-colors hover:text-[var(--color-fg)] hover:underline focus-ring"
    >
      Sub-task of{" "}
      <span className="font-mono text-[11.5px] tracking-tight">{parent.data?.identifier ?? "…"}</span>
    </button>
  );
}

/**
 * The sub-tasks of the task, if it has any. The list is folded at first, so
 * that it does not push the timeline down, most of all on a phone. A click on
 * the summary unfolds it; a click on a sub-task opens its room.
 */
function SubTasks({ taskId }: { taskId: string }) {
  const openRoom = useUIStore((s) => s.openRoom);
  const subs = useTasks({ parentId: taskId });
  const [open, setOpen] = useState(false);
  useEffect(() => setOpen(false), [taskId]);
  const list: Task[] = subs.data ?? [];
  if (list.length === 0) return null;
  const done = list.filter((sub) => sub.status === "done").length;
  return (
    <section aria-label="Sub-tasks" className="flex flex-col gap-1">
      <button
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        className="inline-flex items-center gap-1.5 self-start rounded-[var(--radius-sm)] text-[var(--color-faint)] transition-colors hover:text-[var(--color-fg)] focus-ring"
      >
        <ChevronRight size={12} className={cn("transition-transform", open && "rotate-90")} />
        <span className="text-[10.5px] font-semibold uppercase tracking-[0.07em]">Sub-tasks</span>
        <span className="font-mono text-[11px] tracking-tight text-[var(--color-muted)]">
          {done}/{list.length} done
        </span>
      </button>
      {open && (
        <ul className="max-h-[132px] divide-y divide-[var(--color-hairline)] overflow-y-auto rounded-[var(--radius-md)] border border-[var(--color-hairline)]">
          {list.map((sub) => (
            <li key={sub.id}>
              <button
                onClick={() => openRoom(sub.id)}
                className="flex w-full items-center gap-2 px-2.5 py-1.5 text-left text-[12px] transition-colors hover:bg-[var(--color-elevated)]/60 focus-ring"
              >
                <span className="shrink-0 font-mono text-[11px] tracking-tight text-[var(--color-muted)]">
                  {sub.identifier}
                </span>
                <span className="min-w-0 flex-1 truncate text-[var(--color-fg)]">{sub.title}</span>
                <span className="shrink-0 text-[11px] text-[var(--color-faint)]">{sub.state}</span>
                <RoomStatus status={sub.roomStatus} detail={sub.roomDetail} />
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function RoomComposer({
  taskId,
  room,
  projectId,
  onAttach,
  uploading,
  uploadError,
}: {
  taskId: string;
  room: Room | undefined;
  projectId: string | null;
  onAttach: (files: FileList | null) => void;
  uploading: boolean;
  uploadError: Error | null;
}) {
  const [draft, setDraft] = useState("");
  const fileInput = useRef<HTMLInputElement>(null);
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
  const hasWorkflow = (room?.roles.length ?? 0) > 0 || !!room?.owner;

  if (room && !hasWorkflow) {
    return <NoWorkflow projectId={projectId} />;
  }

  return (
    <div className="shrink-0">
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
          className="max-h-[min(160px,20dvh)] min-h-[24px] flex-1 resize-none bg-transparent text-[13px] leading-relaxed text-[var(--color-fg)] placeholder:text-[var(--color-faint)] outline-none"
        />
        <input
          ref={fileInput}
          type="file"
          multiple
          hidden
          aria-label="Files to attach"
          onChange={(e) => {
            onAttach(e.target.files);
            // The same file can be chosen again.
            e.target.value = "";
          }}
        />
        <button
          onClick={() => fileInput.current?.click()}
          disabled={uploading}
          title="Attach files"
          aria-label="Attach files"
          className="flex h-7 w-7 shrink-0 items-center justify-center rounded-[var(--radius-md)] text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring disabled:pointer-events-none disabled:opacity-40"
        >
          {uploading ? (
            <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
          ) : (
            <Paperclip size={15} />
          )}
        </button>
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
        {uploading ? (
          "Uploading…"
        ) : uploadError ? (
          <span className="text-[var(--color-danger-fg)]">{uploadError.message}</span>
        ) : room?.owner
          ? "The owner reads your message."
          : waitsForReply
            ? "An agent waits for your reply."
            : "The next agent turn receives your message."}
      </div>
    </div>
  );
}

function NoWorkflow({ projectId }: { projectId: string | null }) {
  const path = useTeamPath();
  return (
    <div className="shrink-0 rounded-[var(--radius-lg)] border border-dashed border-[var(--color-border)] px-3 py-2.5 text-[12.5px] leading-relaxed text-[var(--color-muted)]">
      This project has no workflow, so no agent works in this room.{" "}
      {projectId && (
        <Link
          to={path(`/projects/${projectId}/workflow`)}
          className="text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
        >
          Set up the workflow
        </Link>
      )}
    </div>
  );
}
