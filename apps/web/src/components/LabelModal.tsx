import { useEffect, useState } from "react";
import { Trash2 } from "lucide-react";
import { Modal } from "./ui/Modal";
import { Button } from "./ui/Button";
import { FieldLabel, Input } from "./ui/Field";
import { useCreateLabel, useDeleteLabel, useLabels } from "@/hooks/queries";
import { cn } from "@/lib/cn";

const SWATCHES = [
  "#6e6ad8",
  "#d97757",
  "#5a82d6",
  "#5e9e6e",
  "#e5a04b",
  "#e0c44a",
  "#b06ad8",
  "#4aa3a3",
  "#d85a8a",
  "#8a8f98",
];

export function LabelModal({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const labels = useLabels();
  const createLabel = useCreateLabel();
  const deleteLabel = useDeleteLabel();
  const [name, setName] = useState("");
  const [color, setColor] = useState(SWATCHES[0]);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setName("");
    setColor(SWATCHES[0]);
    setError(null);
  }, [open]);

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
    <Modal open={open} onClose={onClose} width="max-w-md" title="Labels">
      <div className="space-y-4">
        <div className="space-y-2">
          <FieldLabel>New label</FieldLabel>
          <div className="flex items-center gap-2">
            <Input
              value={name}
              onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") void handleCreate();
              }}
              placeholder="Bug"
            />
            <Button
              variant="primary"
              onClick={handleCreate}
              disabled={createLabel.isPending}
            >
              Add
            </Button>
          </div>
          <div className="flex flex-wrap gap-1.5">
            {SWATCHES.map((c) => (
              <button
                key={c}
                type="button"
                onClick={() => setColor(c)}
                className={cn(
                  "h-5 w-5 rounded-full transition-transform hover:scale-110 focus-ring",
                  color === c &&
                    "ring-2 ring-white/80 ring-offset-2 ring-offset-[var(--color-panel)]",
                )}
                style={{ backgroundColor: c }}
                aria-label={c}
              />
            ))}
          </div>
        </div>

        <div className="space-y-1 border-t border-[var(--color-border)] pt-3">
          {(labels.data ?? []).length === 0 ? (
            <p className="text-[13px] text-[var(--color-faint)]">No labels yet.</p>
          ) : (
            (labels.data ?? []).map((l) => (
              <div
                key={l.id}
                className="group flex items-center gap-2 rounded-md px-1.5 py-1 hover:bg-[var(--color-elevated)]"
              >
                <span
                  className="h-3 w-3 rounded-full"
                  style={{ backgroundColor: l.color || "#8a8f98" }}
                />
                <span className="flex-1 text-[13px] text-[var(--color-fg)]">
                  {l.name}
                </span>
                <button
                  onClick={() => void deleteLabel.mutateAsync(l.id)}
                  className="rounded p-1 text-[var(--color-faint)] opacity-0 transition group-hover:opacity-100 hover:text-[#e5675a] focus-ring"
                  aria-label={`Delete ${l.name}`}
                >
                  <Trash2 size={13} />
                </button>
              </div>
            ))
          )}
        </div>

        {error && (
          <div className="rounded-md border border-[#e5675a40] bg-[#e5675a14] px-3 py-2 text-[13px] text-[#e5897e]">
            {error}
          </div>
        )}
      </div>
    </Modal>
  );
}
