import { useState } from "react";
import { Trash2 } from "lucide-react";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input } from "@/components/ui/Field";
import { SectionHeader } from "@/components/settings/SettingsSection";
import { useCreateLabel, useDeleteLabel, useLabels } from "@/hooks/queries";
import { cn } from "@/lib/cn";

const SWATCHES = [
  "#2f62f0",
  "#f2704a",
  "#5b8bff",
  "#22b573",
  "#f59e1b",
  "#eab308",
  "#8b5cf6",
  "#14b8a6",
  "#ec4899",
  "#8a92a3",
];

/** The labels of the team, in Settings: add one, or delete one. */
export function LabelsSettings() {
  const labels = useLabels();
  const createLabel = useCreateLabel();
  const deleteLabel = useDeleteLabel();
  const [name, setName] = useState("");
  const [color, setColor] = useState(SWATCHES[0]);
  const [error, setError] = useState<string | null>(null);
  const list = labels.data ?? [];

  async function handleCreate() {
    if (!name.trim()) {
      setError("Name is required");
      return;
    }
    setError(null);
    try {
      await createLabel.mutateAsync({ name: name.trim(), color });
      setName("");
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to create label");
    }
  }

  return (
    <>
      <SectionHeader
        title="Labels"
        description="Labels group issues across projects. Add them to an issue when you create or edit it."
      />

      <div className="max-w-md space-y-2">
        <FieldLabel>New label</FieldLabel>
        <div className="flex items-center gap-2">
          <span
            className="h-3.5 w-3.5 shrink-0 rounded-full"
            style={{ backgroundColor: color }}
            aria-hidden
          />
          <Input
            value={name}
            onChange={(e) => setName(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") void handleCreate();
            }}
            placeholder="Bug"
            aria-label="Name of the new label"
          />
          <Button variant="primary" size="sm" onClick={handleCreate} disabled={createLabel.isPending}>
            Add
          </Button>
        </div>
        <div className="flex flex-wrap gap-1.5 pl-[22px]">
          {SWATCHES.map((c) => (
            <button
              key={c}
              type="button"
              onClick={() => setColor(c)}
              className={cn(
                "h-5 w-5 rounded-full transition-transform hover:scale-110 focus-ring",
                color === c &&
                  "ring-2 ring-[var(--color-fg)]/70 ring-offset-2 ring-offset-[var(--color-panel)]",
              )}
              style={{ backgroundColor: c }}
              aria-label={c}
            />
          ))}
        </div>
        {error && (
          <p className="text-[12.5px] text-[var(--color-danger-fg)]">{error}</p>
        )}
      </div>

      <div className="mt-8">
        <div className="mb-2 text-[12px] font-medium text-[var(--color-muted)]">
          {list.length} {list.length === 1 ? "label" : "labels"}
        </div>
        {list.length === 0 ? (
          <p className="text-[12.5px] text-[var(--color-faint)]">No labels yet.</p>
        ) : (
          <div className="divide-y divide-[var(--color-hairline)] overflow-hidden rounded-[var(--radius-lg)] border border-[var(--color-border)]">
            {list.map((l) => (
              <div key={l.id} className="group flex items-center gap-3 px-4 py-2.5">
                <span
                  className="h-3 w-3 shrink-0 rounded-full"
                  style={{ backgroundColor: l.color || "#8a92a3" }}
                />
                <span className="flex-1 truncate text-[13px] text-[var(--color-fg)]">{l.name}</span>
                <button
                  onClick={() => void deleteLabel.mutateAsync(l.id)}
                  className="rounded-[var(--radius-sm)] p-1 text-[var(--color-faint)] opacity-0 transition group-hover:opacity-100 hover:text-[var(--color-danger)] focus:opacity-100 focus-ring"
                  aria-label={`Delete ${l.name}`}
                >
                  <Trash2 size={13} />
                </button>
              </div>
            ))}
          </div>
        )}
      </div>
    </>
  );
}
