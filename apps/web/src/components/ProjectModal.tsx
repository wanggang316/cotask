import { useEffect, useState } from "react";
import { Modal } from "./ui/Modal";
import { Button } from "./ui/Button";
import { FieldLabel, Input, Textarea } from "./ui/Field";
import { useQueryClient } from "@tanstack/react-query";
import { useAgents, useCreateProject } from "@/hooks/queries";
import { usePermissions } from "@/hooks/teamQueries";
import { agentLabel, bindableAgents, defaultAgent } from "@/lib/agents";
import { api } from "@/lib/api";
import { cn } from "@/lib/cn";
import { RepoUrlInput } from "./RepoUrlInput";
import {
  PROJECT_SWATCHES,
  ProjectColorPicker,
  ProjectIcon,
  ProjectIconPicker,
} from "./ProjectIcon";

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
  const [color, setColor] = useState(PROJECT_SWATCHES[0]);
  const [icon, setIcon] = useState("");
  const [error, setError] = useState<string | null>(null);
  // Agents: one decision here sets up the state table of the project.
  const qc = useQueryClient();
  const agents = useAgents();
  // Only the agents that the user may bind set up the project.
  const agentList = bindableAgents(agents.data ?? []);
  const [useAgentsHere, setUseAgentsHere] = useState(true);
  const [agentId, setAgentId] = useState("");
  const [repoRoot, setRepoRoot] = useState("");
  // Where the code is: a git repository by URL, which each machine clones,
  // or a folder on the machine of the agent.
  const [codeFrom, setCodeFrom] = useState<"github" | "local">("github");
  const [repoUrl, setRepoUrl] = useState("");
  const [working, setWorking] = useState(false);
  // The state table is a setting of the project: a member cannot set it up.
  const { canManageTeam } = usePermissions();
  const chosenAgent = agentList.find((a) => a.id === agentId) ?? defaultAgent(agentList);

  useEffect(() => {
    if (!open) return;
    setUseAgentsHere(true);
    setAgentId("");
    setRepoRoot("");
    setCodeFrom("github");
    setRepoUrl("");
    setName("");
    setKey("");
    setKeyTouched(false);
    setDescription("");
    setColor(PROJECT_SWATCHES[0]);
    setIcon("");
    setError(null);
  }, [open]);

  const wantsAgents = canManageTeam && useAgentsHere && !!chosenAgent;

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
    setWorking(true);
    try {
      const project = await createProject.mutateAsync({
        name: name.trim(),
        key: key.trim() || undefined,
        description: description.trim() || undefined,
        color,
        icon: icon || undefined,
        repoUrl: wantsAgents && codeFrom === "github" ? repoUrl.trim() || undefined : undefined,
      });
      // The project exists from here on. A failure of the agent setup is
      // reported, and the Workflow page of the project can repeat it.
      if (wantsAgents && chosenAgent) {
        await api.projects.installTable(project.id, chosenAgent.id);
        if (codeFrom === "local" && repoRoot.trim()) {
          await api.projects.setRepo(project.id, {
            daemonId: chosenAgent.daemonId,
            root: repoRoot.trim(),
          });
        }
        void qc.invalidateQueries({ queryKey: ["project-workflows", project.id] });
        void qc.invalidateQueries({ queryKey: ["project-states", project.id] });
        void qc.invalidateQueries({ queryKey: ["workflows"] });
        // The install also sets the owner of the project.
        void qc.invalidateQueries({ queryKey: ["projects"] });
      }
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to create project");
    } finally {
      setWorking(false);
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
          <Button variant="ghost" onClick={onClose} disabled={working}>
            Cancel
          </Button>
          <Button variant="primary" onClick={handleSubmit} disabled={working}>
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
          <ProjectColorPicker value={color} onChange={setColor} />
        </div>
        <div>
          <FieldLabel>
            <span className="inline-flex items-center gap-1.5">
              Icon
              <ProjectIcon project={{ color, icon }} size={13} />
            </span>
          </FieldLabel>
          <ProjectIconPicker value={icon} color={color} onChange={setIcon} />
        </div>
        {canManageTeam && agentList.length > 0 && (
          <div className="rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-surface)] p-3">
            <label className="flex items-start gap-2.5 text-[13px] text-[var(--color-fg)]">
              <input
                type="checkbox"
                checked={useAgentsHere}
                onChange={(e) => setUseAgentsHere(e.target.checked)}
                className="mt-0.5 accent-[var(--color-accent)]"
              />
              <span>
                Let agents work on this project
                <span className="mt-0.5 block text-[11.5px] leading-relaxed text-[var(--color-faint)]">
                  Adds the standard process: the owner makes the request clear in Backlog, then an
                  agent builds, an agent reviews, the owner accepts, and an agent merges. You can
                  change it on the Workflow page.
                </span>
              </span>
            </label>
            {useAgentsHere && (
              <div className="mt-3 space-y-2.5">
                <div>
                  <FieldLabel>Agent for the owner and every state</FieldLabel>
                  <select
                    value={chosenAgent?.id ?? ""}
                    onChange={(e) => setAgentId(e.target.value)}
                    className="h-8 w-full rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-panel)] px-2 text-[13px] text-[var(--color-fg)] focus-ring"
                  >
                    {agentList.map((a) => (
                      <option key={a.id} value={a.id}>
                        {agentLabel(a)}
                      </option>
                    ))}
                  </select>
                </div>
                <div>
                  <FieldLabel>Code</FieldLabel>
                  <div
                    role="radiogroup"
                    aria-label="Where the code is"
                    className="mb-1.5 inline-flex rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-panel)] p-0.5"
                  >
                    {(
                      [
                        ["github", "GitHub repository"],
                        ["local", "Local folder"],
                      ] as const
                    ).map(([value, label]) => (
                      <button
                        key={value}
                        type="button"
                        role="radio"
                        aria-checked={codeFrom === value}
                        onClick={() => setCodeFrom(value)}
                        className={cn(
                          "h-6 rounded-[calc(var(--radius-md)-2px)] px-2.5 text-[12px] focus-ring",
                          codeFrom === value
                            ? "bg-[var(--color-surface)] text-[var(--color-fg)] shadow-sm"
                            : "text-[var(--color-muted)] hover:text-[var(--color-fg)]",
                        )}
                      >
                        {label}
                      </button>
                    ))}
                  </div>
                  {codeFrom === "github" ? (
                    <>
                      <RepoUrlInput
                        value={repoUrl}
                        onChange={(e) => setRepoUrl(e.target.value)}
                        placeholder="owner/name or a git URL (optional)"
                        aria-label="GitHub repository"
                      />
                      <p className="mt-1 text-[11px] text-[var(--color-faint)]">
                        The machine of the agent clones it with its own git credentials, and each
                        issue gets a git worktree of it. Without a repository, agents work in an
                        empty directory.
                      </p>
                    </>
                  ) : (
                    <>
                      <Input
                        value={repoRoot}
                        onChange={(e) => setRepoRoot(e.target.value)}
                        placeholder="/path/to/the/repository (optional)"
                        aria-label="Repository path on that machine"
                        className="font-mono text-[12px]"
                        spellCheck={false}
                      />
                      <p className="mt-1 text-[11px] text-[var(--color-faint)]">
                        A git repository on the machine of the agent. Each issue gets a git worktree
                        of it. Without a path, agents work in an empty directory.
                      </p>
                    </>
                  )}
                </div>
              </div>
            )}
          </div>
        )}
        {error && (
          <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
            {error}
          </div>
        )}
      </div>
    </Modal>
  );
}
