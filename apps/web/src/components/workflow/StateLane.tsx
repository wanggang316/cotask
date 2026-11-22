import { useState } from "react";
import { STATUS_LIST, type ProjectState, type TaskStatus, type Workflow } from "@cotask/core";
import { ChevronLeft, ChevronRight, MoreHorizontal, Pencil, Plus, Trash2 } from "lucide-react";
import { StatusIcon } from "@/components/StatusIcon";
import { Dropdown, DropdownItem } from "@/components/ui/Dropdown";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Field";
import { useCreateState, useDeleteState, useUpdateState } from "@/hooks/roomQueries";
import { positionBetween } from "@/lib/position";
import { cn } from "@/lib/cn";

/**
 * The states of a project in board order. Under each state is the workflow
 * that starts there, or a note that the state waits for a person. The states
 * can be renamed, moved, removed and added here.
 */
export function StateLane({
  projectId,
  states,
  triggers,
  selectedId,
  onSelect,
}: {
  projectId: string;
  states: ProjectState[];
  triggers: Map<string, Workflow>;
  selectedId: string | null;
  onSelect: (id: string) => void;
}) {
  const update = useUpdateState(projectId);
  const remove = useDeleteState(projectId);
  const [renaming, setRenaming] = useState<string | null>(null);
  const [draft, setDraft] = useState("");
  const [adding, setAdding] = useState(false);
  const error = update.error ?? remove.error;

  // Moving a state puts it between the neighbours of its new place.
  function move(index: number, by: -1 | 1) {
    const target = index + by;
    if (target < 0 || target >= states.length) return;
    const before = by < 0 ? states[target - 1]?.position : states[target].position;
    const after = by < 0 ? states[target].position : states[target + 1]?.position;
    update.mutate({ id: states[index].id, input: { position: positionBetween(before, after) } });
  }

  function commitRename(state: ProjectState) {
    const name = draft.trim();
    setRenaming(null);
    if (name && name !== state.name) update.mutate({ id: state.id, input: { name } });
  }

  return (
    <div className="flex flex-col gap-2">
      <div className="overflow-x-auto pb-1">
        <div className="flex gap-2">
          {states.map((state, i) => {
            const w = triggers.get(state.name.toLowerCase());
            const terminal = state.category === "done" || state.category === "canceled";
            return (
              <div key={state.id} className="flex w-[136px] shrink-0 flex-col gap-2">
                <div className="group flex items-center gap-1.5 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-panel)] py-1.5 pl-2.5 pr-1 text-[12.5px]">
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
                    align={i > states.length - 3 ? "right" : "left"}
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
                              <ChevronLeft size={13} /> Move left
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
                              <ChevronRight size={13} /> Move right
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
                {w ? (
                  <button
                    onClick={() => onSelect(w.id)}
                    aria-pressed={w.id === selectedId}
                    className={cn(
                      "rounded-[var(--radius-md)] border px-2.5 py-2 text-left transition-colors focus-ring",
                      w.id === selectedId
                        ? "border-[color-mix(in_srgb,var(--color-accent)_55%,transparent)] bg-[color-mix(in_srgb,var(--color-accent)_14%,transparent)]"
                        : "border-[var(--color-border)] bg-[var(--color-elevated)] hover:border-[var(--color-line-strong)]",
                    )}
                  >
                    <div className="truncate font-mono text-[12px] font-medium text-[var(--color-fg-strong)]">
                      {w.slug}
                    </div>
                    <div className="text-[11px] text-[var(--color-faint)]">starts here</div>
                  </button>
                ) : terminal ? (
                  <div className="rounded-[var(--radius-md)] border border-[var(--color-hairline)] px-2.5 py-2 text-[11.5px] text-[var(--color-faint)]">
                    End
                  </div>
                ) : (
                  <div className="rounded-[var(--radius-md)] border border-dashed border-[color-mix(in_srgb,var(--color-warm)_45%,transparent)] px-2.5 py-2 text-[11.5px] font-medium text-[var(--color-warm)]">
                    Waits for you
                  </div>
                )}
              </div>
            );
          })}
          <div className="w-[136px] shrink-0">
            {adding ? (
              <AddState projectId={projectId} onDone={() => setAdding(false)} />
            ) : (
              <button
                onClick={() => setAdding(true)}
                className="flex w-full items-center gap-1.5 rounded-[var(--radius-md)] border border-dashed border-[var(--color-border)] px-2.5 py-2 text-[12.5px] text-[var(--color-faint)] transition-colors hover:border-[var(--color-line-strong)] hover:text-[var(--color-fg)] focus-ring"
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

export function AddState({ projectId, onDone }: { projectId: string; onDone: () => void }) {
  const create = useCreateState(projectId);
  const [name, setName] = useState("");
  const [category, setCategory] = useState<TaskStatus>("in_progress");

  function submit() {
    if (!name.trim()) return;
    create.mutate({ name: name.trim(), category }, { onSuccess: onDone });
  }

  return (
    <form
      className="flex flex-col gap-1.5"
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
    >
      <Input
        autoFocus
        value={name}
        onChange={(e) => setName(e.target.value)}
        placeholder="Name"
        aria-label="Name of the new state"
        className="h-7 text-[12.5px]"
      />
      <select
        value={category}
        onChange={(e) => setCategory(e.target.value as TaskStatus)}
        aria-label="Category of the new state"
        className="h-7 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-1.5 text-[12px] text-[var(--color-fg)] focus-ring"
      >
        {STATUS_LIST.map((s) => (
          <option key={s.value} value={s.value}>
            {s.label}
          </option>
        ))}
      </select>
      <div className="flex gap-1.5">
        <Button type="submit" variant="primary" size="sm" disabled={create.isPending || !name.trim()}>
          Add
        </Button>
        <Button type="button" variant="ghost" size="sm" onClick={onDone}>
          Cancel
        </Button>
      </div>
      {create.error && <p className="text-[11.5px] text-[var(--color-danger-fg)]">{create.error.message}</p>}
    </form>
  );
}
