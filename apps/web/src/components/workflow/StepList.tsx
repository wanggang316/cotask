import type { WorkflowDefinition, WorkflowStep } from "@cotask/core";
import { roleColor } from "@/components/room/roles";
import { cn } from "@/lib/cn";

function Mono({ children }: { children: React.ReactNode }) {
  // No ligatures: an expression must show the characters as they are typed.
  return (
    <span className="font-mono text-[12px] text-[var(--color-fg)] [font-variant-ligatures:none]">
      {children}
    </span>
  );
}

function Role({ name }: { name: string }) {
  return (
    <span className="font-medium" style={{ color: roleColor(name) }}>
      {name}
    </span>
  );
}

function promptName(step: WorkflowStep): string {
  return step.promptRef ? step.promptRef.replace(/^prompts\//, "") : "an inline prompt";
}

/** What one step does, in a sentence. */
function Summary({ step }: { step: WorkflowStep }) {
  const muted = "text-[var(--color-muted)]";
  switch (step.kind) {
    case "launch":
      return (
        <span>
          <span className={muted}>Launch</span> <Role name={step.role ?? ""} />{" "}
          <span className={muted}>with</span> <Mono>{promptName(step)}</Mono>
        </span>
      );
    case "message":
      return (
        <span>
          <span className={muted}>Message</span> <Role name={step.role ?? ""} />{" "}
          <span className={muted}>with</span> <Mono>{promptName(step)}</Mono>
          <span className={muted}>, same session</span>
        </span>
      );
    case "run":
      return (
        <span>
          <span className={muted}>Run</span> <Mono>{(step.run ?? "").trim().split("\n")[0]}</Mono>
        </span>
      );
    case "wait":
      return (
        <span>
          <span className={muted}>Wait until</span> <Mono>{step.until}</Mono>
        </span>
      );
    case "input":
      return (
        <span>
          <span className={muted}>Wait for a message from a person</span>
          {step.text ? <span className={muted}>: {step.text}</span> : null}
        </span>
      );
    case "set":
      return (
        <span>
          <span className={muted}>Set</span>{" "}
          <Mono>
            {Object.entries(step.set ?? {})
              .map(([k, v]) => `${k} = ${String(v)}`)
              .join(", ")}
          </Mono>
        </span>
      );
    case "while":
      return (
        <span>
          <span className={muted}>Repeat while</span> <Mono>{step.while}</Mono>
          <span className={muted}>, up to {step.maxIterations || 10} times</span>
        </span>
      );
    case "transition":
      return (
        <span>
          {step.state ? (
            <>
              <span className={muted}>Move the issue to</span>{" "}
              <span className="font-medium text-[var(--color-fg)]">{step.state}</span>
            </>
          ) : (
            <span className={muted}>Comment on the issue</span>
          )}
        </span>
      );
    case "attention":
      return (
        <span>
          <span className="font-medium text-[var(--color-warm)]">Ask for attention</span>
          <span className={muted}>: {step.text}</span>
        </span>
      );
    case "note":
      return <span className={muted}>Add a note to the next turn</span>;
    case "close":
      return (
        <span className={muted}>
          End the task context{step.close === "cleanup" ? " and remove the workspace" : ""}
        </span>
      );
    default:
      return <Mono>{step.kind}</Mono>;
  }
}

function StepRow({ step, index }: { step: WorkflowStep; index: string }) {
  const expect = step.expect;
  return (
    <li
      className={cn(
        "rounded-[var(--radius-lg)] border px-3 py-2.5",
        step.kind === "attention"
          ? "border-dashed border-[color-mix(in_srgb,var(--color-warm)_45%,transparent)] bg-[color-mix(in_srgb,var(--color-warm)_6%,transparent)]"
          : "border-[var(--color-border)] bg-[var(--color-panel)]",
      )}
    >
      <div className="flex gap-3">
        <span className="w-6 shrink-0 pt-0.5 font-mono text-[11px] text-[var(--color-faint)]">{index}</span>
        <div className="min-w-0 flex-1 text-[13px]">
          {step.if && (
            <div className="mb-0.5 text-[12px] text-[var(--color-status-in_progress)]">
              If <span className="font-mono text-[11.5px] [font-variant-ligatures:none]">{step.if}</span>
            </div>
          )}
          <div className="[overflow-wrap:anywhere]">
            <Summary step={step} />
          </div>
          {expect && (
            <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-[12px] text-[var(--color-muted)]">
              Must deliver <Mono>{expect.delivery}</Mono>
              {(expect.verdicts ?? []).length > 0 && "with verdict"}
              {(expect.verdicts ?? []).map((v) => (
                <span
                  key={v}
                  className="rounded-full bg-[var(--color-elevated)] px-1.5 py-px text-[11px] text-[var(--color-fg)]"
                >
                  {v}
                </span>
              ))}
            </div>
          )}
          {step.steps && step.steps.length > 0 && (
            <ol className="mt-2 flex flex-col gap-1.5">
              {step.steps.map((child, i) => (
                <StepRow key={child.id} step={child} index={`${index}.${i + 1}`} />
              ))}
            </ol>
          )}
        </div>
      </div>
    </li>
  );
}

/** The step tree of a workflow version, as a numbered list. */
export function StepList({ definition }: { definition: WorkflowDefinition }) {
  return (
    <ol className="flex flex-col gap-2">
      {definition.steps.map((step, i) => (
        <StepRow key={step.id} step={step} index={String(i + 1)} />
      ))}
    </ol>
  );
}
