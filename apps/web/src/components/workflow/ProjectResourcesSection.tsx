import { useState } from "react";
import { Folder, GitBranch, Plus, Star, Trash2 } from "lucide-react";
import type {
  Project,
  ProjectResource,
  ProjectResourceKind,
  ResourceExecutionMode,
  Runtime,
} from "@cotask/core";
import {
  useCreateProjectResource,
  useDeleteProjectResource,
  useProjectResources,
  useUpdateProjectResource,
} from "@/hooks/roomQueries";
import { useRuntimes } from "@/hooks/queries";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Field";
import { RepoUrlInput } from "@/components/RepoUrlInput";

const sectionTitle =
  "text-[11px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)]";
const selectCls =
  "h-7 min-w-0 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[12.5px] text-[var(--color-fg)] focus-ring";

function uniqueMachines(runtimes: Runtime[]): { daemonId: string; name: string }[] {
  const out = new Map<string, { daemonId: string; name: string }>();
  for (const r of runtimes) {
    if (!out.has(r.daemonId)) {
      out.set(r.daemonId, { daemonId: r.daemonId, name: r.name || r.daemonId });
    }
  }
  return [...out.values()];
}

function parseSparsePaths(raw: string): string[] {
  return raw
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

export function ProjectResourcesSection({
  project,
  canManageTeam,
}: {
  project: Project;
  canManageTeam: boolean;
}) {
  const projectId = project.id;
  const resourcesQuery = useProjectResources(projectId);
  const createResource = useCreateProjectResource(projectId);
  const updateResource = useUpdateProjectResource(projectId);
  const deleteResource = useDeleteProjectResource(projectId);
  const runtimes = useRuntimes();
  const machineList = uniqueMachines(runtimes.data ?? []);

  const [adding, setAdding] = useState(false);
  const [kind, setKind] = useState<ProjectResourceKind>(canManageTeam ? "git_repo" : "local_directory");
  const [name, setName] = useState("");
  const [repoUrl, setRepoUrl] = useState("");
  const [baseBranch, setBaseBranch] = useState("");
  const [sparseText, setSparseText] = useState("");
  const [daemonId, setDaemonId] = useState("");
  const [localPath, setLocalPath] = useState("");
  const [executionMode, setExecutionMode] = useState<ResourceExecutionMode>("worktree");
  const [isPrimary, setIsPrimary] = useState(false);

  const [editingId, setEditingId] = useState<string | null>(null);
  const [editName, setEditName] = useState("");
  const [editBranch, setEditBranch] = useState("");
  const [editSparse, setEditSparse] = useState("");
  const [editMode, setEditMode] = useState<ResourceExecutionMode>("worktree");
  const [editRepoUrl, setEditRepoUrl] = useState("");
  const [editLocalPath, setEditLocalPath] = useState("");

  const resources = resourcesQuery.data ?? [];
  const effectiveDaemonId = daemonId || machineList[0]?.daemonId || "";
  const error = createResource.error ?? updateResource.error ?? deleteResource.error ?? resourcesQuery.error;

  function resetAddForm() {
    setName("");
    setRepoUrl("");
    setBaseBranch("");
    setSparseText("");
    setLocalPath("");
    setExecutionMode("worktree");
    setIsPrimary(false);
    setAdding(false);
  }

  function startEdit(r: ProjectResource) {
    setEditingId(r.id);
    setEditName(r.name);
    setEditBranch(r.baseBranch);
    setEditSparse(r.sparsePaths.join(", "));
    setEditMode(r.executionMode);
    setEditRepoUrl(r.repoUrl);
    setEditLocalPath(r.localPath);
  }

  function handleCreate(e: React.FormEvent) {
    e.preventDefault();
    const sparsePaths = executionMode === "in_place" ? [] : parseSparsePaths(sparseText);
    const primaryField = isPrimary ? { isPrimary: true } : {};
    if (kind === "git_repo") {
      createResource.mutate(
        {
          kind: "git_repo",
          name: name.trim(),
          repoUrl: repoUrl.trim(),
          baseBranch: baseBranch.trim(),
          sparsePaths,
          executionMode: "worktree",
          ...primaryField,
        },
        { onSuccess: resetAddForm },
      );
      return;
    }
    createResource.mutate(
      {
        kind: "local_directory",
        name: name.trim(),
        daemonId: effectiveDaemonId,
        localPath: localPath.trim(),
        baseBranch: baseBranch.trim(),
        sparsePaths,
        executionMode,
        ...primaryField,
      },
      { onSuccess: resetAddForm },
    );
  }

  function handleSaveEdit(r: ProjectResource) {
    const sparsePaths = editMode === "in_place" ? [] : parseSparsePaths(editSparse);
    updateResource.mutate(
      {
        resourceId: r.id,
        input:
          r.kind === "git_repo"
            ? {
                name: editName.trim(),
                repoUrl: editRepoUrl.trim(),
                baseBranch: editBranch.trim(),
                sparsePaths,
              }
            : {
                name: editName.trim(),
                localPath: editLocalPath.trim(),
                baseBranch: editBranch.trim(),
                sparsePaths,
                executionMode: editMode,
              },
      },
      { onSuccess: () => setEditingId(null) },
    );
  }

  return (
    <section className="flex flex-col gap-2">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h2 className={sectionTitle}>Project resources</h2>
        <span className="text-[12.5px] text-[var(--color-muted)]">
          Git repositories (shared across the team) and your private local directories. Supports cone sparse
          checkout paths and worktree or in-place execution.
        </span>
        {!adding && (
          <Button
            type="button"
            variant="secondary"
            size="sm"
            className="ml-auto"
            onClick={() => {
              setKind(canManageTeam ? "git_repo" : "local_directory");
              setAdding(true);
            }}
          >
            <Plus size={14} />
            Add resource
          </Button>
        )}
      </div>

      {resources.length === 0 && !adding ? (
        <div className="panel-raised rounded-[var(--radius-lg)] border border-[var(--color-border)] px-3 py-3 text-[12.5px] text-[var(--color-faint)]">
          No project resources configured yet.
        </div>
      ) : (
        resources.length > 0 && (
          <div className="panel-raised divide-y divide-[var(--color-hairline)] rounded-[var(--radius-lg)] border border-[var(--color-border)]">
            {resources.map((r) => {
              const canEdit = r.kind === "local_directory" || canManageTeam;
              const isEditing = editingId === r.id;
              const machineName =
                r.daemonId ? machineList.find((m) => m.daemonId === r.daemonId)?.name ?? r.daemonId : "";
              return (
                <div key={r.id} className="flex flex-col gap-2 px-3 py-2.5 text-[12.5px]">
                  <div className="flex flex-wrap items-center gap-2">
                    {r.kind === "git_repo" ? (
                      <GitBranch size={14} className="shrink-0 text-[var(--color-accent)]" />
                    ) : (
                      <Folder size={14} className="shrink-0 text-[var(--color-muted)]" />
                    )}
                    <span className="font-medium text-[var(--color-fg-strong)]">{r.name}</span>
                    <span className="rounded bg-[var(--color-elevated)] px-1.5 py-0.5 font-mono text-[10.5px] text-[var(--color-muted)]">
                      {r.kind === "git_repo" ? "git_repo" : "local_directory"}
                    </span>
                    <span className="rounded bg-[var(--color-elevated)] px-1.5 py-0.5 font-mono text-[10.5px] text-[var(--color-muted)]">
                      {r.executionMode}
                    </span>
                    {r.isPrimary && (
                      <span className="inline-flex items-center gap-1 rounded bg-[color-mix(in_srgb,var(--color-accent)_16%,transparent)] px-1.5 py-0.5 text-[10.5px] font-medium text-[var(--color-accent)]">
                        <Star size={10} />
                        primary
                      </span>
                    )}
                    <div className="ml-auto flex items-center gap-1.5">
                      {canEdit && !r.isPrimary && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          disabled={updateResource.isPending}
                          onClick={() =>
                            updateResource.mutate({ resourceId: r.id, input: { isPrimary: true } })
                          }
                        >
                          Make primary
                        </Button>
                      )}
                      {canEdit && !isEditing && (
                        <Button type="button" variant="ghost" size="sm" onClick={() => startEdit(r)}>
                          Edit
                        </Button>
                      )}
                      {canEdit && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          aria-label={`Unlink resource ${r.name}`}
                          disabled={deleteResource.isPending}
                          onClick={() => deleteResource.mutate(r.id)}
                        >
                          <Trash2 size={13} />
                        </Button>
                      )}
                    </div>
                  </div>

                  {!isEditing ? (
                    <div className="flex flex-wrap gap-x-4 gap-y-1 font-mono text-[11.5px] text-[var(--color-muted)]">
                      <span>{r.kind === "git_repo" ? r.repoUrl : `${machineName}: ${r.localPath}`}</span>
                      {r.baseBranch && <span>branch: {r.baseBranch}</span>}
                      {r.sparsePaths.length > 0 && <span>sparse: {r.sparsePaths.join(", ")}</span>}
                    </div>
                  ) : (
                    <div className="grid grid-cols-1 gap-2 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/50 p-2.5 sm:grid-cols-2">
                      <label className="flex flex-col gap-1 text-[11.5px] text-[var(--color-muted)]">
                        Name
                        <Input value={editName} onChange={(e) => setEditName(e.target.value)} />
                      </label>
                      {r.kind === "git_repo" ? (
                        <label className="flex flex-col gap-1 text-[11.5px] text-[var(--color-muted)]">
                          Repository URL
                          <Input value={editRepoUrl} onChange={(e) => setEditRepoUrl(e.target.value)} />
                        </label>
                      ) : (
                        <label className="flex flex-col gap-1 text-[11.5px] text-[var(--color-muted)]">
                          Local path
                          <Input
                            value={editLocalPath}
                            onChange={(e) => setEditLocalPath(e.target.value)}
                            className="font-mono text-[12px]"
                          />
                        </label>
                      )}
                      <label className="flex flex-col gap-1 text-[11.5px] text-[var(--color-muted)]">
                        Base branch
                        <Input
                          value={editBranch}
                          onChange={(e) => setEditBranch(e.target.value)}
                          placeholder="default branch"
                          className="font-mono text-[12px]"
                        />
                      </label>
                      <label className="flex flex-col gap-1 text-[11.5px] text-[var(--color-muted)]">
                        Sparse paths (comma-separated)
                        <Input
                          value={editSparse}
                          disabled={editMode === "in_place"}
                          onChange={(e) => setEditSparse(e.target.value)}
                          placeholder={editMode === "in_place" ? "Not supported in in_place mode" : "services/api, libs/shared"}
                          className="font-mono text-[12px]"
                        />
                      </label>
                      {r.kind === "local_directory" && (
                        <label className="flex flex-col gap-1 text-[11.5px] text-[var(--color-muted)]">
                          Execution mode
                          <select
                            value={editMode}
                            onChange={(e) => {
                              const next = e.target.value as ResourceExecutionMode;
                              setEditMode(next);
                              if (next === "in_place") setEditSparse("");
                            }}
                            className={selectCls}
                          >
                            <option value="worktree">worktree (isolated per task)</option>
                            <option value="in_place">in_place (use directory directly)</option>
                          </select>
                        </label>
                      )}
                      <div className="flex items-end gap-2 sm:col-span-2">
                        <Button
                          type="button"
                          variant="primary"
                          size="sm"
                          disabled={updateResource.isPending || !editName.trim()}
                          onClick={() => handleSaveEdit(r)}
                        >
                          Save
                        </Button>
                        <Button type="button" variant="ghost" size="sm" onClick={() => setEditingId(null)}>
                          Cancel
                        </Button>
                      </div>
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )
      )}

      {adding && (
        <form
          onSubmit={handleCreate}
          className="panel-raised grid grid-cols-1 gap-3 rounded-[var(--radius-lg)] border border-[var(--color-border)] p-3 sm:grid-cols-2"
        >
          <label className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)]">
            Kind
            <select
              aria-label="Resource kind"
              value={kind}
              onChange={(e) => {
                const next = e.target.value as ProjectResourceKind;
                setKind(next);
                if (next === "git_repo") setExecutionMode("worktree");
              }}
              className={selectCls}
            >
              {canManageTeam && <option value="git_repo">Git repository (shared)</option>}
              <option value="local_directory">Local directory (my machine)</option>
            </select>
          </label>
          <label className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)]">
            Name
            <Input
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={kind === "git_repo" ? "e.g. core-monorepo" : "e.g. laptop-checkout"}
              required
            />
          </label>

          {kind === "git_repo" ? (
            <div className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)] sm:col-span-2">
              <span>Repository</span>
              <RepoUrlInput
                savedUrl=""
                value={repoUrl}
                onValueChange={setRepoUrl}
                placeholder="owner/name or git URL"
                aria-label="Resource repository URL"
              />
            </div>
          ) : (
            <>
              <label className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)]">
                Machine
                <select
                  aria-label="Resource machine"
                  value={effectiveDaemonId}
                  onChange={(e) => setDaemonId(e.target.value)}
                  className={selectCls}
                >
                  {machineList.length === 0 && <option value="">No connected machine</option>}
                  {machineList.map((m) => (
                    <option key={m.daemonId} value={m.daemonId}>
                      {m.name}
                    </option>
                  ))}
                </select>
              </label>
              <label className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)]">
                Execution mode
                <select
                  aria-label="Execution mode"
                  value={executionMode}
                  onChange={(e) => {
                    const next = e.target.value as ResourceExecutionMode;
                    setExecutionMode(next);
                    if (next === "in_place") setSparseText("");
                  }}
                  className={selectCls}
                >
                  <option value="worktree">worktree (isolated per task)</option>
                  <option value="in_place">in_place (use directory directly)</option>
                </select>
              </label>
              <label className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)] sm:col-span-2">
                Absolute local directory path
                <Input
                  value={localPath}
                  onChange={(e) => setLocalPath(e.target.value)}
                  placeholder="/Users/you/dev/project"
                  className="font-mono text-[12px]"
                  required
                />
              </label>
            </>
          )}

          <label className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)]">
            Base branch (optional)
            <Input
              value={baseBranch}
              onChange={(e) => setBaseBranch(e.target.value)}
              placeholder="main"
              className="font-mono text-[12px]"
            />
          </label>
          <label className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)]">
            Sparse paths (optional, comma-separated)
            <Input
              value={sparseText}
              disabled={executionMode === "in_place"}
              onChange={(e) => setSparseText(e.target.value)}
              placeholder={executionMode === "in_place" ? "Not supported in in_place mode" : "services/api, libs/shared"}
              className="font-mono text-[12px]"
            />
          </label>

          <label className="inline-flex items-center gap-2 text-[12px] text-[var(--color-fg)] sm:col-span-2">
            <input
              type="checkbox"
              checked={isPrimary}
              onChange={(e) => setIsPrimary(e.target.checked)}
              className="accent-[var(--color-accent)]"
            />
            Set as primary resource in this scope
          </label>

          <div className="flex items-center gap-2 sm:col-span-2">
            <Button
              type="submit"
              variant="primary"
              size="sm"
              disabled={
                createResource.isPending ||
                !name.trim() ||
                (kind === "git_repo" ? !repoUrl.trim() : !effectiveDaemonId || !localPath.trim())
              }
            >
              Add resource
            </Button>
            <Button type="button" variant="ghost" size="sm" onClick={resetAddForm}>
              Cancel
            </Button>
          </div>
        </form>
      )}

      {error && <p className="text-[12px] text-[var(--color-danger-fg)]">{error.message}</p>}
    </section>
  );
}
