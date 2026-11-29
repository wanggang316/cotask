import { useState } from "react";
import type { Agent, ProjectState, Skill, UpdateStateInput } from "@cotask/core";
import { OWNER_SKILL_SLUG } from "@cotask/core";
import { ChevronDown, ChevronUp, MoreHorizontal, Pencil, Plus, Trash2 } from "lucide-react";
import { StatusIcon } from "@/components/StatusIcon";
import { Dropdown, DropdownItem } from "@/components/ui/Dropdown";
import { useDeleteState, useUpdateState } from "@/hooks/roomQueries";
import { agentLabel, bindableAgents } from "@/lib/agents";
import { positionBetween } from "@/lib/position";
import { cn } from "@/lib/cn";
import { AddState } from "./StateLane";

const selectCls =
  "h-7 w-full min-w-0 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[12.5px] text-[var(--color-fg)] focus-ring disabled:opacity-50";
// A wide screen shows a state as one line of five cells. A narrow screen
// shows the name on its own line and the four selections below it, two in a
// line, each with its label.
const rowCls =
  "grid grid-cols-2 items-center gap-2 px-3 py-2.5 md:grid-cols-[minmax(150px,1.1fr)_minmax(0,1.5fr)_minmax(0,1.1fr)_minmax(0,1fr)_minmax(0,1fr)] md:py-2";
const nameCls = "col-span-2 md:col-span-1";
const cellLabelCls =
  "mb-1 block text-[10.5px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)] md:hidden";

/** The value of the handler selection: "", "owner", or "agent:<id>". */
function handlerValue(handler: string, agentId: string | null): string {
  return handler === "agent" ? `agent:${agentId ?? ""}` : handler;
}

/**
 * The state table of a project: one line for each state in board order, with
 * its handler, its skill, its next state and its back state. The states can
 * be renamed, moved, removed and added here.
 */
export function StateTable({
  projectId,
  states,
  agents,
  skills,
}: {
  projectId: string;
  states: ProjectState[];
  agents: Agent[];
  skills: Skill[];
}) {
  const update = useUpdateState(projectId);
  const remove = useDeleteState(projectId);
  const [renaming, setRenaming] = useState<string | null>(null);
  const [draft, setDraft] = useState("");
  const [adding, setAdding] = useState(false);
  // A handler that waits for its skill: the server refuses a line with a
  // handler and no skill, so the line is sent when the skill is chosen.
  const [pending, setPending] = useState<{ stateId: string; handler: string } | null>(null);
  const error = update.error ?? remove.error;
  const lineSkills = skills.filter((s) => s.slug !== OWNER_SKILL_SLUG);

  function save(id: string, input: UpdateStateInput) {
    update.mutate({ id, input });
  }

  // Moving a state puts it between the neighbours of its new place.
  function move(index: number, by: -1 | 1) {
    const target = index + by;
    if (target < 0 || target >= states.length) return;
    const before = by < 0 ? states[target - 1]?.position : states[target].position;
    const after = by < 0 ? states[target].position : states[target + 1]?.position;
    save(states[index].id, { position: positionBetween(before, after) });
  }

  function commitRename(state: ProjectState) {
    const name = draft.trim();
    setRenaming(null);
    if (name && name !== state.name) save(state.id, { name });
  }

  // The handler, the agent and the skill go in one request, so that the
  // server checks a complete line.
  function saveLine(state: ProjectState, value: string, skillId: string) {
    const agentId = value.startsWith("agent:") ? value.slice("agent:".length) : "";
    save(state.id, { handler: agentId ? "agent" : value, agentId, skillId });
  }

  function setHandler(state: ProjectState, value: string) {
    if (value === "") {
      setPending(null);
      saveLine(state, "", "");
    } else if (state.skillId) {
      setPending(null);
      saveLine(state, value, state.skillId);
    } else {
      setPending({ stateId: state.id, handler: value });
    }
  }

  function setSkill(state: ProjectState, skillId: string) {
    const waiting = pending?.stateId === state.id ? pending.handler : null;
    setPending(null);
    saveLine(state, waiting ?? handlerValue(state.handler, state.agentId), skillId);
  }

  return (
    <div className="flex flex-col gap-2">
      <div>
        <div className="panel-raised divide-y divide-[var(--color-hairline)] rounded-[var(--radius-lg)] border border-[var(--color-border)]">
          <div
            className={cn(
              rowCls,
              "hidden py-1.5 text-[10.5px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)] md:grid md:py-1.5",
            )}
          >
            <span>State</span>
            <span>Handler</span>
            <span>Skill</span>
            <span>Next</span>
            <span>Back</span>
          </div>
          {states.map((state, i) => {
            const terminal = state.category === "done" || state.category === "canceled";
            const waiting = pending?.stateId === state.id ? pending.handler : null;
            const handler = waiting ?? handlerValue(state.handler, state.agentId);
            const others = states.filter((s) => s.id !== state.id);
            const knownAgent = !state.agentId || agents.some((a) => a.id === state.agentId);
            const knownSkill = !state.skillId || lineSkills.some((s) => s.id === state.skillId);
            return (
              <div key={state.id} className={rowCls}>
                <div className={cn(nameCls, "flex min-w-0 items-center gap-1.5 text-[12.5px] text-[var(--color-fg)]")}>
                  <StatusIcon status={state.category} size={13} />
                  {renaming === state.id ? (
                    <input
                      autoFocus
                      value={draft}
                      onChange={(e) => setDraft(e.target.value)}
                      onBlur={() => commitRename(state)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter") commitRename(state);
                        if (e.key === "Escape") setRenaming(null);
                      }}
                      aria-label={`New name of ${state.name}`}
                      className="min-w-0 flex-1 bg-transparent text-[12.5px] text-[var(--color-fg)] outline-none"
                    />
                  ) : (
                    <span className="min-w-0 flex-1 truncate">{state.name}</span>
                  )}
                  <Dropdown
                    contentClassName="min-w-[160px]"
                    trigger={
                      <button
                        aria-label={`Edit the state ${state.name}`}
                        className="rounded-[var(--radius-sm)] p-1 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
                      >
                        <MoreHorizontal size={13} />
                      </button>
                    }
                  >
                    {(close) => (
                      <>
                        <DropdownItem
                          onClick={() => {
                            setDraft(state.name);
                            setRenaming(state.id);
                            close();
                          }}
                        >
                          <span className="flex items-center gap-2">
                            <Pencil size={13} /> Rename
                          </span>
                        </DropdownItem>
                        {i > 0 && (
                          <DropdownItem
                            onClick={() => {
                              move(i, -1);
                              close();
                            }}
                          >
                            <span className="flex items-center gap-2">
                              <ChevronUp size={13} /> Move up
                            </span>
                          </DropdownItem>
                        )}
                        {i < states.length - 1 && (
                          <DropdownItem
                            onClick={() => {
                              move(i, 1);
                              close();
                            }}
                          >
                            <span className="flex items-center gap-2">
                              <ChevronDown size={13} /> Move down
                            </span>
                          </DropdownItem>
                        )}
                        <DropdownItem
                          onClick={() => {
                            remove.mutate(state.id);
                            close();
                          }}
                        >
                          <span className="flex items-center gap-2 text-[var(--color-danger-fg)]">
                            <Trash2 size={13} /> Remove
                          </span>
                        </DropdownItem>
                      </>
                    )}
                  </Dropdown>
                </div>
                {terminal ? (
                  <span className="col-span-2 text-[11.5px] text-[var(--color-faint)] md:col-span-4">End</span>
                ) : (
                  <>
                    <div className="min-w-0">
                      <span className={cellLabelCls} aria-hidden>Handler</span>
                      <select
                        value={handler}
                        onChange={(e) => setHandler(state, e.target.value)}
                        aria-label={`Handler of ${state.name}`}
                        className={selectCls}
                      >
                        <option value="">Nobody — a person decides</option>
                        <option value="owner">Owner</option>
                        {!knownAgent && <option value={`agent:${state.agentId}`}>An agent that is not available</option>}
                        {bindableAgents(agents, state.agentId).map((a) => (
                          <option key={a.id} value={`agent:${a.id}`}>
                            {agentLabel(a)}
                          </option>
                        ))}
                      </select>
                    </div>
                    <div className="min-w-0">
                      <span className={cellLabelCls} aria-hidden>Skill</span>
                      <select
                        value={handler === "" ? "" : (state.skillId ?? "")}
                        disabled={handler === ""}
                        onChange={(e) => setSkill(state, e.target.value)}
                        aria-label={`Skill of ${state.name}`}
                        className={cn(
                          selectCls,
                          waiting && "border-[color-mix(in_srgb,var(--color-warm)_55%,transparent)]",
                        )}
                      >
                        <option value="" disabled={handler !== ""}>
                          {handler === "" ? "—" : "Choose a skill"}
                        </option>
                        {!knownSkill && <option value={state.skillId ?? ""}>A skill that is not available</option>}
                        {lineSkills.map((s) => (
                          <option key={s.id} value={s.id}>
                            {s.name}
                          </option>
                        ))}
                      </select>
                    </div>
                    <div className="min-w-0">
                      <span className={cellLabelCls} aria-hidden>Next</span>
                      <select
                        value={state.nextStateId ?? ""}
                        onChange={(e) => save(state.id, { nextStateId: e.target.value })}
                        aria-label={`Next state of ${state.name}`}
                        className={selectCls}
                      >
                        <option value="">—</option>
                        {others.map((s) => (
                          <option key={s.id} value={s.id}>
                            {s.name}
                          </option>
                        ))}
                      </select>
                    </div>
                    <div className="min-w-0">
                      <span className={cellLabelCls} aria-hidden>Back</span>
                      <select
                        value={state.backStateId ?? ""}
                        onChange={(e) => save(state.id, { backStateId: e.target.value })}
                        aria-label={`Back state of ${state.name}`}
                        className={selectCls}
                      >
                        <option value="">—</option>
                        {others.map((s) => (
                          <option key={s.id} value={s.id}>
                            {s.name}
                          </option>
                        ))}
                      </select>
                    </div>
                  </>
                )}
              </div>
            );
          })}
          <div className="px-3 py-2">
            {adding ? (
              <div className="w-[220px]">
                <AddState projectId={projectId} onDone={() => setAdding(false)} />
              </div>
            ) : (
              <button
                onClick={() => setAdding(true)}
                className="flex items-center gap-1.5 text-[12.5px] text-[var(--color-faint)] transition-colors hover:text-[var(--color-fg)] focus-ring"
              >
                <Plus size={13} /> Add state
              </button>
            )}
          </div>
        </div>
      </div>
      {error && <p className="text-[12px] text-[var(--color-danger-fg)]">{error.message}</p>}
    </div>
  );
}
