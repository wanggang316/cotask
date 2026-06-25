import { useEffect, useState } from "react";
import { Modal } from "./ui/Modal";
import { Button } from "./ui/Button";
import { FieldLabel, Input, Textarea } from "./ui/Field";
import { useCreateProject } from "@/hooks/queries";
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

function deriveKey(name: string): string {
  const words = name
    .replace(/[^a-zA-Z0-9 ]/g, "")
    .trim()
    .split(/\s+/)
    .filter(Boolean);
  if (words.length === 0) return "";
  // Multi-word names use initials (e.g. "Design System" -> "DS"); single-word
  // names use a 3-letter prefix (e.g. "Engineering" -> "ENG"), matching the
  // backend's derivation and the placeholder convention.
  const raw =
    words.length === 1 ? words[0].slice(0, 3) : words.map((w) => w[0]).join("");
  return raw.slice(0, 4).toUpperCase();
}

export function ProjectModal({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const createProject = useCreateProject();
  const [name, setName] = useState("");
  const [key, setKey] = useState("");
  const [keyTouched, setKeyTouched] = useState(false);
  const [description, setDescription] = useState("");
  const [color, setColor] = useState(SWATCHES[0]);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setName("");
    setKey("");
    setKeyTouched(false);
    setDescription("");
    setColor(SWATCHES[0]);
    setError(null);
  }, [open]);

  function onNameChange(v: string) {
    setName(v);
    if (!keyTouched) setKey(deriveKey(v));
  }

  async function handleSubmit() {
    if (!name.trim()) {
      setError("Name is required");
      return;
    }
    setError(null);
    try {
      await createProject.mutateAsync({
        name: name.trim(),
        key: key.trim() || undefined,
        description: description.trim() || undefined,
        color,
      });
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to create project");
    }
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      width="max-w-md"
      title="New project"
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={createProject.isPending}>
            Cancel
          </Button>
          <Button
            variant="primary"
            onClick={handleSubmit}
            disabled={createProject.isPending}
          >
            Create project
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <div>
          <FieldLabel>Name</FieldLabel>
          <Input
            autoFocus
            value={name}
            onChange={(e) => onNameChange(e.target.value)}
            placeholder="Engineering"
          />
        </div>
        <div>
          <FieldLabel>Key</FieldLabel>
          <Input
            value={key}
            onChange={(e) => {
              setKeyTouched(true);
              setKey(e.target.value.toUpperCase());
            }}
            placeholder="ENG"
            maxLength={6}
          />
          <p className="mt-1 text-[11px] text-[var(--color-faint)]">
            Used in issue identifiers (e.g. {key || "ENG"}-12). Auto-derived if left default.
          </p>
        </div>
        <div>
          <FieldLabel>Description</FieldLabel>
          <Textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="Optional"
            rows={2}
          />
        </div>
        <div>
          <FieldLabel>Color</FieldLabel>
          <div className="flex flex-wrap gap-1.5">
            {SWATCHES.map((c) => (
              <button
                key={c}
                type="button"
                onClick={() => setColor(c)}
                className={cn(
                  "h-6 w-6 rounded-full transition-transform hover:scale-110 focus-ring",
                  color === c && "ring-2 ring-white/80 ring-offset-2 ring-offset-[var(--color-panel)]",
                )}
                style={{ backgroundColor: c }}
                aria-label={c}
              />
            ))}
          </div>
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
