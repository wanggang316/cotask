import { useState } from "react";
import type { ProjectState, Room, RoomResolveAction, RoomWorkerQuestion, Task } from "@cotask/core";
import { ChoiceCard, StructuredAskCard } from "@/components/chat/ChoiceCard";
import { Button } from "@/components/ui/Button";
import { useAnswerOwnerAsk, useReplyWorker, useResolveRoom } from "@/hooks/roomQueries";
import { SCROLL_FADE, useScrollFade } from "@/hooks/useScrollFade";
import { cn } from "@/lib/cn";
import { hasHandlers } from "@/lib/workflow";
import { api } from "@/lib/api";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { roomKeys } from "@/hooks/roomQueries";
import { roleInfo } from "./roles";

const ACTION_LABEL: Record<string, string> = {
  retry: "Try again",
  accept: "Accept",
  skip: "Skip step",
  cancel: "Cancel run",
  restart: "Run again",
};

/**
 * The decision that waits for the person, if there is one: a question of the
 * owner, a run that needs attention, a run that ended without moving the
 * task, or a gate.
 */
export function RoomDecision({
  room,
  task,
  states,
  onMove,
}: {
  room: Room;
  task: Task;
  states: ProjectState[];
  onMove: (state: ProjectState) => void;
}) {
  const resolve = useResolveRoom(room.taskId);
  const answerOwner = useAnswerOwnerAsk(room.taskId);
  const replyWorker = useReplyWorker(room.taskId);
  const [activeQuestionId, setActiveQuestionId] = useState<string | null>(null);
  const qc = useQueryClient();
  const postReply = useMutation({
    mutationFn: (text: string) => api.rooms.postMessage(room.taskId, text),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: roomKeys.room(room.taskId) });
      void qc.invalidateQueries({ queryKey: roomKeys.events(room.taskId) });
    },
  });
  const attention = room.run?.attention ?? null;
  const [verdict, setVerdict] = useState("");

  function act(action: RoomResolveAction) {
    resolve.mutate({ action, verdict: action === "accept" ? verdict : undefined });
  }

  // In a project with a state table, the line of the state says where the
  // issue goes next and where it goes back.
  const line = hasHandlers(states) ? states.find((s) => s.id === task.stateId) : undefined;
  const lineMoves = line && (
    <MoveButtons
      next={states.find((s) => s.id === line.nextStateId)}
      back={states.find((s) => s.id === line.backStateId)}
      onMove={onMove}
    />
  );

  const ask = room.owner?.ask ?? null;
  const askQuestions = ask?.questions ?? [];
  const askOptions = ask?.options ?? [];
  const askTitle = ask?.status === "escalate" ? "The owner needs your decision" : "The owner asks you";
  const ownerCard = ask && (
    <Card
      title={askTitle}
      text={ask.text}
      note={askQuestions.length === 0 && askOptions.length === 0 ? "Reply in the box below." : undefined}
      error={answerOwner.error ?? postReply.error}
    >
      {askQuestions.length > 0 ? (
        <StructuredAskCard
          title="Answer to continue"
          questions={askQuestions}
          enabled={!answerOwner.isPending}
          submitting={answerOwner.isPending}
          onSubmit={(answers) => answerOwner.mutate(answers)}
          error={answerOwner.error?.message}
        />
      ) : askOptions.length > 0 ? (
        <ChoiceCard
          title="Choose an option"
          options={askOptions}
          recommended={ask.recommended ?? -1}
          chosen={undefined}
          enabled={!postReply.isPending}
          onChoose={(o) => postReply.mutate(o)}
          error={postReply.error?.message}
        />
      ) : null}
      {lineMoves}
    </Card>
  );

  const roles = roleInfo(room.roles);
  const pendingQuestions = room.pendingWorkerQuestions ?? [];
  const ownerWorking = room.owner?.working ?? false;
  const workerQuestionCards = pendingQuestions.map((q) => {
    const roleLabel = roles.get(q.role)?.name || q.role || "Worker";
    return (
      <WorkerQuestionCard
        key={q.id}
        question={q}
        roleLabel={roleLabel}
        ownerWorking={ownerWorking}
        pending={replyWorker.isPending}
        error={activeQuestionId === q.id ? replyWorker.error : null}
        onSubmit={(answer, onSuccess) => {
          setActiveQuestionId(q.id);
          replyWorker.mutate({ questionId: q.id, answer }, { onSuccess });
        }}
      />
    );
  });

  if (attention) {
    const needsVerdict = attention.verdicts.length > 0 && attention.actions.includes("accept");
    return (
      <>
        {ownerCard}
        {workerQuestionCards}
        <Card title="Needs your decision" text={attention.reason} error={resolve.error}>
          {needsVerdict && (
            <label className="flex items-center gap-2 text-[12px] text-[var(--color-muted)]">
              Verdict
              <select
                value={verdict}
                onChange={(e) => setVerdict(e.target.value)}
                className="h-7 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[12.5px] text-[var(--color-fg)] focus-ring"
              >
                <option value="">As delivered</option>
                {attention.verdicts.map((v) => (
                  <option key={v} value={v}>
                    {v}
                  </option>
                ))}
              </select>
            </label>
          )}
          <div className="flex flex-wrap gap-2">
            {attention.actions.map((action, i) => (
              <Button
                key={action}
                size="sm"
                variant={i === 0 && action !== "cancel" ? "primary" : action === "cancel" ? "ghost" : "secondary"}
                disabled={resolve.isPending}
                onClick={() => act(action as RoomResolveAction)}
              >
                {ACTION_LABEL[action] ?? action}
              </Button>
            ))}
          </div>
        </Card>
      </>
    );
  }

  if (ownerCard || pendingQuestions.length > 0) {
    return (
      <>
        {ownerCard}
        {workerQuestionCards}
      </>
    );
  }

  if (room.parked === "failed" || room.parked === "finished") {
    return (
      <Card
        title={room.parked === "failed" ? "The last run failed" : "The workflow finished"}
        text={room.detail || `The issue is still in ${task.state}.`}
        error={resolve.error}
      >
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="primary" disabled={resolve.isPending} onClick={() => act("retry")}>
            Run again
          </Button>
        </div>
      </Card>
    );
  }

  // A state with no handler in a state table: a gate for a person.
  if (
    line &&
    line.handler === "" &&
    !room.run &&
    (room.status === "needs_input" || line.category === "in_progress")
  ) {
    return (
      <Card
        title={`Waits for you in ${task.state}`}
        text="Nobody handles this state. The issue continues when you move it."
        error={null}
      >
        {lineMoves}
      </Card>
    );
  }

  // The room of a state table project needs the person for another reason,
  // for example a turn of the owner that failed.
  if (line && room.status === "needs_input" && !room.run) {
    return (
      <Card title="Needs your decision" text={room.detail} error={null}>
        {lineMoves}
      </Card>
    );
  }

  if (!line && room.status === "needs_input" && !room.run) {
    // A gate. The usual decision is to let the issue continue to the state
    // that follows; any other state is in the state menu of the header.
    const index = states.findIndex((s) => s.id === task.stateId);
    const next = index >= 0 ? states[index + 1] : undefined;
    return (
      <Card
        title={`Waits for you in ${task.state}`}
        text="No workflow starts in this state. The issue continues when you move it."
        error={null}
      >
        {next && (
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="primary" onClick={() => onMove(next)}>
              Move to {next.name}
            </Button>
          </div>
        )}
      </Card>
    );
  }

  // An agent waits for a reply. The person can answer, or decide that the
  // discussion is over and let the issue continue.
  if (room.run?.waitKind === "input" && room.status === "needs_input") {
    const index = states.findIndex((s) => s.id === task.stateId);
    const next = index >= 0 ? states[index + 1] : undefined;
    if (!next) return null;
    return (
      <div className="flex items-center justify-between gap-2 rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-panel)] px-3 py-2">
        <span className="text-[12.5px] text-[var(--color-muted)]">
          Reply below, or continue when the issue is ready.
        </span>
        <Button size="sm" variant="primary" onClick={() => onMove(next)}>
          Move to {next.name}
        </Button>
      </div>
    );
  }

  return null;
}

function WorkerQuestionCard({
  question,
  roleLabel,
  ownerWorking,
  pending,
  error,
  onSubmit,
}: {
  question: RoomWorkerQuestion;
  roleLabel: string;
  ownerWorking: boolean;
  pending: boolean;
  error: Error | null;
  onSubmit: (answer: string, onSuccess: () => void) => void;
}) {
  const [answer, setAnswer] = useState("");
  const trimmed = answer.trim();

  return (
    <Card
      title={`${roleLabel} asks you`}
      text={question.question}
      note={ownerWorking ? "The owner is reviewing this question, or you can answer directly." : undefined}
      error={error}
    >
      <form
        className="flex items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          if (!trimmed || pending) return;
          onSubmit(trimmed, () => setAnswer(""));
        }}
      >
        <input
          type="text"
          value={answer}
          onChange={(e) => setAnswer(e.target.value)}
          disabled={pending}
          placeholder="Answer this worker…"
          aria-label={`Answer ${roleLabel}`}
          className="h-8 min-w-0 flex-1 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2.5 text-[12.5px] text-[var(--color-fg)] placeholder:text-[var(--color-faint)] focus-ring"
        />
        <Button size="sm" variant="primary" type="submit" disabled={pending || !trimmed}>
          Reply
        </Button>
      </form>
    </Card>
  );
}

/** The moves that the line of a state offers: to its next and its back state. */
function MoveButtons({
  next,
  back,
  onMove,
}: {
  next: ProjectState | undefined;
  back: ProjectState | undefined;
  onMove: (state: ProjectState) => void;
}) {
  if (!next && !back) return null;
  return (
    <div className="flex flex-wrap gap-2">
      {next && (
        <Button size="sm" variant="primary" onClick={() => onMove(next)}>
          Move to {next.name}
        </Button>
      )}
      {back && (
        <Button size="sm" variant="secondary" onClick={() => onMove(back)}>
          Send back to {back.name}
        </Button>
      )}
    </div>
  );
}

function Card({
  title,
  text,
  note,
  error,
  children,
}: {
  title: string;
  text: string;
  note?: string;
  error: Error | null;
  children?: React.ReactNode;
}) {
  // On a phone the footer of the room is capped, so the card can be shorter
  // than its content. Only the body shrinks and scrolls; the title and the
  // actions stay in view. A fade shows that more text is below. When two
  // cards show, each keeps its height, and the decision area scrolls.
  const body = useScrollFade<HTMLDivElement>();

  return (
    <section
      aria-label="Decision"
      className="flex min-h-0 flex-col gap-2 rounded-[var(--radius-lg)] [&:not(:only-child)]:shrink-0 border border-[color-mix(in_srgb,var(--color-warm)_45%,transparent)] bg-[color-mix(in_srgb,var(--color-warm)_8%,transparent)] px-3 py-2.5"
    >
      <div className="flex min-h-0 flex-col">
        <h3 className="shrink-0 text-[13px] font-semibold text-[var(--color-fg-strong)]">{title}</h3>
        <div
          ref={body.ref}
          data-testid="decision-body"
          onScroll={body.onScroll}
          className={cn("mt-0.5 flex min-h-5 flex-col gap-2 overflow-y-auto", body.more && SCROLL_FADE)}
        >
          <p className="text-[12.5px] leading-relaxed text-[var(--color-muted)] [overflow-wrap:anywhere]">{text}</p>
          {note && <p className="text-[12px] text-[var(--color-faint)]">{note}</p>}
        </div>
      </div>
      {children && <div className="flex shrink-0 flex-col gap-2">{children}</div>}
      {error && <p className="shrink-0 text-[12px] text-[var(--color-danger-fg)]">{error.message}</p>}
    </section>
  );
}
