import { useMemo, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { ChevronDown, ChevronRight, Plus, Workflow as WorkflowIcon } from "lucide-react";
import type { Agent, PRMergePolicy, Project, ProjectWorkflow, Runtime, Workflow } from "@cotask/core";
import { useAgents, useProjects, useRuntimes, useUpdateProject } from "@/hooks/queries";
import { useAuth } from "@/auth/AuthContext";
import { usePermissions } from "@/hooks/teamQueries";
import { agentLabel, bindableAgents, defaultAgent } from "@/lib/agents";
import {
  useInstallTable,
  useProjectRepos,
  useProjectResources,
  useProjectStates,
  useProjectWorkflows,
  useRemoveProjectWorkflow,
  useSaveDefinition,
  useSetProjectRepo,
  useSetProjectWorkflow,
  useSkills,
  useWorkflows,
} from "@/hooks/roomQueries";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Field";
import { StepList } from "@/components/workflow/StepList";
import { ImportWorkflowModal } from "@/components/workflow/ImportWorkflowModal";
import { DefinitionModal } from "@/components/workflow/DefinitionModal";
import { SetupChecklist } from "@/components/workflow/SetupChecklist";
import { ProjectResourcesSection } from "@/components/workflow/ProjectResourcesSection";
import { StateLane } from "@/components/workflow/StateLane";
import { StateTable } from "@/components/workflow/StateTable";
import { roleColor } from "@/components/room/roles";
import { cn } from "@/lib/cn";
import { hasHandlers, triggersByState } from "@/lib/workflow";
import { useSettingsLink } from "@/components/settings/SettingsSection";
import { useTeamPath } from "@/team/TeamScope";
import { ProjectColorPicker, ProjectIcon, ProjectIconPicker } from "@/components/ProjectIcon";
import { BotProfileModal } from "@/components/project/BotProfileModal";
import {
  useBotSettings,
  useBotWork,
  useLookAround,
  useRunLookAround,
  useUpdateBotSettings,
  useUpdateLookAround,
} from "@/hooks/botQueries";
import { RepoUrlInput } from "@/components/RepoUrlInput";

const sectionTitle =
  "text-[11px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)]";
const selectCls =
  "h-7 min-w-0 flex-1 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[12.5px] text-[var(--color-fg)] focus-ring";

export function WorkflowPage() {
  const path = useTeamPath();
  const settingsLink = useSettingsLink();
  const { projectId = "" } = useParams();
  const projects = useProjects();
  const states = useProjectStates(projectId);
  const library = useWorkflows();
  const enabled = useProjectWorkflows(projectId);
  const agents = useAgents();
  const skills = useSkills();
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  const [editing, setEditing] = useState<Workflow | null>(null);
  const runtimes = useRuntimes();
  const repos = useProjectRepos(projectId);
  const resources = useProjectResources(projectId);
  // The settings of a project belong to the owners and the admins of the team.
  const { canManageTeam } = usePermissions();
  const readOnly = !canManageTeam;

  const project = (projects.data ?? []).find((p) => p.id === projectId);
  const enabledList = enabled.data ?? [];
  const libraryList = library.data ?? [];
  const triggers = useMemo(() => triggersByState(enabledList, libraryList), [enabledList, libraryList]);
  const enabledIds = new Set(enabledList.map((pw) => pw.workflowId));
  const selected =
    libraryList.find((w) => w.id === selectedId) ??
    libraryList.find((w) => enabledIds.has(w.id)) ??
    null;
  const binding = selected ? enabledList.find((pw) => pw.workflowId === selected.id) : undefined;
  const loading = states.isLoading || library.isLoading || enabled.isLoading;
  const stateList = states.data ?? [];
  const usesTable = hasHandlers(stateList);
  // A project that still runs on library workflows works without the table.
  const usesLibrary = enabledList.length > 0;

  return (
    <div className="flex h-full flex-col">
      <div className="relative z-30 flex items-center justify-between gap-3 border-b border-[var(--color-border)] bg-[var(--color-surface)]/80 px-4 py-3 backdrop-blur-sm">
        <div className="flex min-w-0 items-center gap-2.5">
          {project && (
            <ProjectIcon project={project} size={17} dotClassName="h-3 w-3 rounded-[4px]" glow />
          )}
          <Link
            to={path()}
            className="truncate text-[15px] font-semibold tracking-tight text-[var(--color-muted)] transition-colors hover:text-[var(--color-fg)] focus-ring"
          >
            {project?.name ?? "Project"}
          </Link>
          <span className="text-[var(--color-faint)]">/</span>
          <h1 className="text-[15px] font-semibold tracking-tight text-[var(--color-fg-strong)]">Workflow</h1>
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto flex max-w-5xl flex-col gap-7 px-4 py-5 sm:px-6 sm:py-6">
          {loading ? (
            <div className="flex h-40 items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
              <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
              Loading the workflow…
            </div>
          ) : (
            <>
              <SetupChecklist
                steps={[
                  {
                    label: "Connect a machine",
                    hint: "Run `cotask daemon start` on the machine that has the agent CLIs and the code.",
                    done: (runtimes.data ?? []).some((r) => r.status === "online"),
                  },
                  {
                    label: "Give a state a handler",
                    hint: "Use the standard process below, or choose a handler for a state in the table.",
                    done: usesTable || usesLibrary,
                  },
                  {
                    label: "Choose an owner",
                    hint: "The owner answers your comments on the issue and takes over when an agent is blocked.",
                    done: !!project?.ownerAgentId,
                    optional: usesLibrary && !usesTable,
                  },
                  {
                    label: "Set the repository",
                    hint: "A GitHub repository or a local folder. Without one, agents work in an empty directory and not in a git worktree of your code.",
                    done: !!project?.repoUrl || (repos.data ?? []).length > 0 || (resources.data ?? []).length > 0,
                    optional: true,
                  },
                ]}
              />

              {project && <LookSettings project={project} />}

              {readOnly && (
                <p
                  role="note"
                  className="rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)]/60 px-3 py-2 text-[12.5px] text-[var(--color-muted)]"
                >
                  You can read the workflow of this project. An owner or an admin of the team changes it.
                </p>
              )}

              <fieldset disabled={readOnly} className="m-0 flex min-w-0 flex-col gap-7 border-0 p-0">
                {!usesTable && !readOnly && (
                  <StartCard projectId={projectId} agents={agents.data ?? []} replacesLibrary={usesLibrary} />
                )}

                {project && <OwnerSettings project={project} agents={agents.data ?? []} />}
                {project && <PRMergePolicySettings project={project} />}
                {project && <BotSettings project={project} agents={agents.data ?? []} />}

                <section className="flex flex-col gap-2">
                  <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                    <h2 className={sectionTitle}>States</h2>
                    <span className="text-[12.5px] text-[var(--color-muted)]">
                      Who works on an issue in each state. A state with no handler waits for you.
                    </span>
                    <Link
                      {...settingsLink("skills")}
                      className="ml-auto text-[12px] text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
                    >
                      Edit skills
                    </Link>
                  </div>
                  <StateTable
                    projectId={projectId}
                    states={stateList}
                    agents={agents.data ?? []}
                    skills={skills.data ?? []}
                  />
                </section>

                {project && <Repos project={project} />}
              </fieldset>

              {project && <ProjectResourcesSection project={project} canManageTeam={canManageTeam} />}

              {usesLibrary && (
                <section className="flex flex-col gap-4">
                  <button
                    onClick={() => setAdvancedOpen((v) => !v)}
                    aria-expanded={advancedOpen}
                    className={cn(
                      sectionTitle,
                      "flex items-center gap-1 self-start transition-colors hover:text-[var(--color-muted)] focus-ring",
                    )}
                  >
                    {advancedOpen ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                    Advanced: workflow library
                  </button>
                  {advancedOpen && (
                    <>
                      <div className="flex flex-col gap-2">
                        <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                          <span className="text-[12.5px] text-[var(--color-muted)]">
                            A workflow starts when an issue enters its state. A state with no workflow waits
                            for you.
                          </span>
                          {!readOnly && (
                            <Button
                              variant="secondary"
                              size="sm"
                              className="ml-auto"
                              onClick={() => setImportOpen(true)}
                            >
                              <Plus size={14} />
                              New workflow
                            </Button>
                          )}
                        </div>
                        <StateLane
                          projectId={projectId}
                          states={stateList}
                          triggers={triggers}
                          selectedId={selected?.id ?? null}
                          onSelect={setSelectedId}
                        />
                      </div>

                      {selected && (
                        <div className="flex flex-col gap-4 lg:flex-row lg:items-start">
                          <div className="flex min-w-0 flex-1 flex-col gap-2">
                            <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                              <h2 className="font-mono text-[13px] font-medium text-[var(--color-fg-strong)]">
                                {selected.slug}
                              </h2>
                              <span className="text-[12.5px] text-[var(--color-muted)]">
                                {selected.definition.description || selected.name}
                              </span>
                              <span className="font-mono text-[11px] text-[var(--color-faint)]">
                                v{selected.version}
                              </span>
                              {!readOnly && (
                                <button
                                  onClick={() => setEditing(selected)}
                                  className="ml-auto text-[12px] text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
                                >
                                  Edit definition
                                </button>
                              )}
                            </div>
                            <StepList definition={selected.definition} />
                          </div>
                          <fieldset disabled={readOnly} className="m-0 min-w-0 border-0 p-0">
                            <BindingPanel
                              key={selected.id}
                              projectId={projectId}
                              workflow={selected}
                              binding={binding}
                              agents={agents.data ?? []}
                            />
                          </fieldset>
                        </div>
                      )}

                      <Library
                        workflows={libraryList.filter((w) => !enabledIds.has(w.id))}
                        selectedId={selected?.id ?? null}
                        onSelect={setSelectedId}
                      />
                    </>
                  )}
                </section>
              )}
            </>
          )}
        </div>
      </div>
      <ImportWorkflowModal open={importOpen} onClose={() => setImportOpen(false)} />
      <DefinitionModal workflow={editing} onClose={() => setEditing(null)} />
    </div>
  );
}

function StartCard({
  projectId,
  agents: all,
  replacesLibrary,
}: {
  projectId: string;
  agents: Agent[];
  replacesLibrary: boolean;
}) {
  const agents = bindableAgents(all);
  const install = useInstallTable(projectId);
  const settingsLink = useSettingsLink();
  const [agentId, setAgentId] = useState("");
  const chosen = agentId || defaultAgent(agents)?.id || "";
  return (
    <div className="panel-raised rounded-[var(--radius-xl)] border border-[var(--color-border)] p-5">
      <div className="flex items-start gap-3">
        <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-elevated)] text-[var(--color-accent)]">
          <WorkflowIcon size={17} />
        </div>
        <div className="min-w-0 flex-1">
          <h3 className="text-[14px] font-semibold text-[var(--color-fg-strong)]">
            No state of this project has a handler
          </h3>
          <p className="mt-1 text-[13px] leading-relaxed text-[var(--color-muted)]">
            In the standard process, the owner makes the request clear with you in Backlog. Then an agent
            builds, an agent reviews, the owner accepts, and an agent merges.
            {replacesLibrary && " It replaces the workflows that this project uses now."}
          </p>
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <select
              value={chosen}
              onChange={(e) => setAgentId(e.target.value)}
              aria-label="Agent for the standard process"
              className={cn(selectCls, "max-w-[240px] flex-none")}
            >
              {agents.length === 0 && <option value="">No agent yet</option>}
              {agents.map((a) => (
                <option key={a.id} value={a.id}>
                  {agentLabel(a)}
                </option>
              ))}
            </select>
            <Button
              variant="primary"
              size="sm"
              disabled={install.isPending || !chosen}
              onClick={() => install.mutate(chosen)}
            >
              Use the standard process
            </Button>
          </div>
          {agents.length === 0 && (
            <p className="mt-2 text-[12px] text-[var(--color-faint)]">
              The standard process needs an agent.{" "}
              <Link
                {...settingsLink("agents")}
                className="text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
              >
                Add an agent
              </Link>
            </p>
          )}
          {install.error && (
            <p className="mt-2 text-[12px] text-[var(--color-danger-fg)]">{install.error.message}</p>
          )}
        </div>
      </div>
    </div>
  );
}

/** The icon and the color of the project, shown wherever the project is. */
function LookSettings({ project }: { project: Project }) {
  const update = useUpdateProject();
  const set = (input: { icon?: string; color?: string }) => update.mutate({ id: project.id, input });
  return (
    <section className="flex flex-col gap-2">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h2 className={sectionTitle}>Icon and color</h2>
        <span className="text-[12.5px] text-[var(--color-muted)]">
          Shown with the name of the project in the sidebar, the lists and the board.
        </span>
      </div>
      <div className="panel-raised flex flex-col gap-3 rounded-[var(--radius-lg)] border border-[var(--color-border)] px-3 py-3">
        <div className="max-w-[360px]">
          <ProjectIconPicker value={project.icon} color={project.color} onChange={(icon) => set({ icon })} />
        </div>
        <ProjectColorPicker value={project.color} onChange={(color) => set({ color })} />
      </div>
      {update.error && <p className="text-[12px] text-[var(--color-danger-fg)]">{update.error.message}</p>}
    </section>
  );
}

/** The bot of the project, its operating mode, and its active dispatches. */
function BotSettings({ project, agents }: { project: Project; agents: Agent[] }) {
  const path = useTeamPath();
  const update = useUpdateProject();
  const botSettings = useBotSettings(project.id);
  const updateBotSettings = useUpdateBotSettings(project.id);
  const lookAround = useLookAround(project.id);
  const updateLookAround = useUpdateLookAround(project.id);
  const runLookAround = useRunLookAround(project.id);
  const botWork = useBotWork(project.id, false);
  const [profileOpen, setProfileOpen] = useState(false);
  const botId = project.botAgentId ?? "";
  const known = !botId || agents.some((a) => a.id === botId);
  const s = botSettings.data;
  const la = lookAround.data;
  const workItems = botWork.data ?? [];
  return (
    <section className="flex flex-col gap-2">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h2 className={sectionTitle}>Bot</h2>
        <span className="text-[12.5px] text-[var(--color-muted)]">
          The agent that manages the project from its channel, tracks issues, and proposes changes of these
          settings.
        </span>
        <div className="ml-auto flex items-center gap-3">
          <button
            type="button"
            onClick={() => setProfileOpen(true)}
            className="text-[12px] text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
          >
            Charter &amp; memory
          </button>
          <Link
            to={path(`/projects/${project.id}/bot`)}
            className="text-[12px] text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
          >
            Open channel
          </Link>
        </div>
      </div>
      <div className="panel-raised divide-y divide-[var(--color-hairline)] rounded-[var(--radius-lg)] border border-[var(--color-border)]">
        <div className="px-3 py-2.5">
          <select
            value={botId}
            disabled={update.isPending}
            onChange={(e) => update.mutate({ id: project.id, input: { botAgentId: e.target.value } })}
            aria-label="Bot"
            className={cn(selectCls, "w-full max-w-[320px] flex-none")}
          >
            <option value="">No bot</option>
            {!known && <option value={botId}>An agent that is not available</option>}
            {bindableAgents(agents, botId).map((a) => (
              <option key={a.id} value={a.id}>
                {agentLabel(a)}
              </option>
            ))}
          </select>
        </div>
        {s && (
          <div className="grid grid-cols-1 gap-3 px-3 py-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)]">
              Code work mode
              <select
                aria-label="Code work mode"
                value={s.codeWorkMode}
                disabled={updateBotSettings.isPending}
                onChange={(e) =>
                  updateBotSettings.mutate({ codeWorkMode: e.target.value as "delegate" | "direct" })
                }
                className={selectCls}
              >
                <option value="delegate">Delegate to task workers (recommended)</option>
                <option value="direct">Direct in project workspace</option>
              </select>
            </label>
            <label className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)]">
              Question style
              <select
                aria-label="Question style"
                value={s.askMode}
                disabled={updateBotSettings.isPending}
                onChange={(e) =>
                  updateBotSettings.mutate({ askMode: e.target.value as "structured" | "chat" })
                }
                className={selectCls}
              >
                <option value="structured">Structured Needs you cards</option>
                <option value="chat">Plain chat replies</option>
              </select>
            </label>
            <label className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)]">
              Default model override
              <Input
                defaultValue={s.defaultModel}
                placeholder="Use agent default"
                onBlur={(e) => {
                  const v = e.target.value.trim();
                  if (v !== s.defaultModel) updateBotSettings.mutate({ defaultModel: v });
                }}
              />
            </label>
            <label className="flex flex-col gap-1 text-[12px] text-[var(--color-muted)]">
              Default thinking level
              <Input
                defaultValue={s.defaultThinkingLevel}
                placeholder="Use agent default (e.g. medium, high)"
                onBlur={(e) => {
                  const v = e.target.value.trim();
                  if (v !== s.defaultThinkingLevel) updateBotSettings.mutate({ defaultThinkingLevel: v });
                }}
              />
            </label>
          </div>
        )}
        {la && (
          <div className="flex flex-col gap-2.5 px-3 py-3 text-[12px]">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label className="inline-flex items-center gap-2 font-medium text-[var(--color-fg)]">
                <input
                  type="checkbox"
                  checked={la.enabled}
                  disabled={updateLookAround.isPending}
                  onChange={(e) => updateLookAround.mutate({ enabled: e.target.checked })}
                  className="accent-[var(--color-accent)]"
                />
                Proactive Look-Around (read-only periodic scan)
              </label>
              <Button
                type="button"
                size="sm"
                variant="secondary"
                disabled={!botId || runLookAround.isPending}
                onClick={() => runLookAround.mutate(undefined)}
              >
                Run scan now
              </Button>
            </div>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="flex flex-col gap-1 text-[var(--color-muted)]">
                Interval (minutes, min 30)
                <Input
                  type="number"
                  min={30}
                  defaultValue={String(la.intervalMin)}
                  onBlur={(e) => {
                    const n = Number(e.target.value);
                    if (Number.isFinite(n) && n >= 30 && n !== la.intervalMin) {
                      updateLookAround.mutate({ intervalMin: n });
                    }
                  }}
                />
              </label>
              <label className="flex flex-col gap-1 text-[var(--color-muted)]">
                Scan focus
                <Input
                  defaultValue={la.focus}
                  placeholder="e.g. flaky tests, stale PRs, docs drift"
                  onBlur={(e) => {
                    const v = e.target.value.trim();
                    if (v !== la.focus) updateLookAround.mutate({ focus: v });
                  }}
                />
              </label>
            </div>
          </div>
        )}
        {workItems.length > 0 && (
          <div className="px-3 py-2.5 text-[12px]">
            <div className="mb-1.5 font-medium text-[var(--color-muted)]">
              Active worker dispatches ({workItems.length})
            </div>
            <ul className="flex flex-col gap-1">
              {workItems.slice(0, 6).map((w) => (
                <li key={w.taskId} className="flex items-center gap-2 text-[var(--color-fg)]">
                  <span className="font-mono text-[11px] text-[var(--color-muted)]">{w.identifier}</span>
                  <span className="min-w-0 flex-1 truncate">{w.title}</span>
                  <span className="text-[11px] text-[var(--color-faint)]">
                    {w.role || w.status}
                    {w.jobStatus ? ` · ${w.jobStatus}` : ""}
                  </span>
                </li>
              ))}
            </ul>
          </div>
        )}
      </div>
      {(update.error ?? updateBotSettings.error) && (
        <p className="text-[12px] text-[var(--color-danger-fg)]">
          {(update.error ?? updateBotSettings.error)?.message}
        </p>
      )}
      {profileOpen && <BotProfileModal projectId={project.id} onClose={() => setProfileOpen(false)} />}
    </section>
  );
}

function OwnerSettings({ project, agents }: { project: Project; agents: Agent[] }) {
  const update = useUpdateProject();
  const ownerId = project.ownerAgentId ?? "";
  const known = !ownerId || agents.some((a) => a.id === ownerId);
  return (
    <section className="flex flex-col gap-2">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h2 className={sectionTitle}>Owner</h2>
        <span className="text-[12.5px] text-[var(--color-muted)]">
          The agent that answers you in the room and takes over when a handler is blocked.
        </span>
      </div>
      <div className="panel-raised divide-y divide-[var(--color-hairline)] rounded-[var(--radius-lg)] border border-[var(--color-border)]">
        <div className="px-3 py-2.5">
          <select
            value={ownerId}
            disabled={update.isPending}
            onChange={(e) => update.mutate({ id: project.id, input: { ownerAgentId: e.target.value } })}
            aria-label="Owner"
            className={cn(selectCls, "w-full max-w-[320px] flex-none")}
          >
            <option value="">No owner</option>
            {!known && <option value={ownerId}>An agent that is not available</option>}
            {bindableAgents(agents, ownerId).map((a) => (
              <option key={a.id} value={a.id}>
                {agentLabel(a)}
              </option>
            ))}
          </select>
        </div>
        <label className="flex items-start gap-2.5 px-3 py-2.5 text-[12.5px] text-[var(--color-fg)]">
          <input
            type="checkbox"
            checked={project.ownerMayMerge}
            disabled={update.isPending}
            onChange={(e) => update.mutate({ id: project.id, input: { ownerMayMerge: e.target.checked } })}
            className="mt-0.5 accent-[var(--color-accent)]"
          />
          <span>
            The owner can approve and move a task by itself
            <span className="mt-0.5 block text-[11.5px] leading-relaxed text-[var(--color-faint)]">
              Without this, a task in a state that the owner handles waits for you to move it.
            </span>
          </span>
        </label>
      </div>
      {update.error && <p className="text-[12px] text-[var(--color-danger-fg)]">{update.error.message}</p>}
    </section>
  );
}

function PRMergePolicySettings({ project }: { project: Project }) {
  const update = useUpdateProject();
  return (
    <section className="flex flex-col gap-2">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h2 className={sectionTitle}>PR merge policy</h2>
        <span className="text-[12.5px] text-[var(--color-muted)]">
          What happens when the linked pull request of an issue merges. Individual issues can override this.
        </span>
      </div>
      <div className="panel-raised rounded-[var(--radius-lg)] border border-[var(--color-border)] px-3 py-2.5">
        <select
          value={project.prMergePolicy}
          disabled={update.isPending}
          onChange={(e) =>
            update.mutate({
              id: project.id,
              input: { prMergePolicy: e.target.value as PRMergePolicy },
            })
          }
          aria-label="PR merge policy"
          className={cn(selectCls, "w-full max-w-[320px] flex-none")}
        >
          <option value="done">Move issue to Done (default)</option>
          <option value="wake_owner">Wake project owner</option>
          <option value="none">Keep issue open (do nothing)</option>
        </select>
      </div>
      {update.error && <p className="text-[12px] text-[var(--color-danger-fg)]">{update.error.message}</p>}
    </section>
  );
}

function BindingPanel({
  projectId,
  workflow,
  binding,
  agents,
}: {
  projectId: string;
  workflow: Workflow;
  binding: ProjectWorkflow | undefined;
  agents: Agent[];
}) {
  const setBinding = useSetProjectWorkflow(projectId);
  const remove = useRemoveProjectWorkflow(projectId);
  const def = workflow.definition;
  const roles = Object.keys(def.roles ?? {}).sort();
  const inputs = Object.entries(def.inputs ?? {});
  const prompts = Object.keys(def.prompts ?? {}).sort();
  const [openPrompt, setOpenPrompt] = useState<string | null>(null);
  const [promptDraft, setPromptDraft] = useState("");
  const saveDefinition = useSaveDefinition();

  function togglePrompt(ref: string) {
    saveDefinition.reset();
    setPromptDraft(def.prompts?.[ref] ?? "");
    setOpenPrompt(openPrompt === ref ? null : ref);
  }

  function savePrompt(ref: string) {
    saveDefinition.mutate({
      id: workflow.id,
      definition: { ...def, prompts: { ...(def.prompts ?? {}), [ref]: promptDraft } },
    });
  }
  const roleAgents = binding?.roleAgents ?? {};
  const inputValues = binding?.inputs ?? {};

  function save(next: { roleAgents?: Record<string, string>; inputs?: Record<string, unknown> }) {
    setBinding.mutate({
      workflowId: workflow.id,
      input: {
        roleAgents: next.roleAgents ?? roleAgents,
        inputs: next.inputs ?? inputValues,
      },
    });
  }

  const error = setBinding.error ?? remove.error;

  return (
    <div className="flex w-full shrink-0 flex-col gap-4 lg:w-[320px]">
      <div className="flex items-center justify-between gap-2">
        <span className={sectionTitle}>{binding ? "Enabled in this project" : "Not enabled"}</span>
        {binding ? (
          <Button variant="ghost" size="sm" disabled={remove.isPending} onClick={() => remove.mutate(workflow.id)}>
            Disable
          </Button>
        ) : (
          <Button variant="primary" size="sm" disabled={setBinding.isPending} onClick={() => save({})}>
            Enable
          </Button>
        )}
      </div>
      {error && <p className="text-[12px] text-[var(--color-danger-fg)]">{error.message}</p>}

      {roles.length > 0 && (
        <div className="flex flex-col gap-2">
          <h3 className={sectionTitle}>Roles</h3>
          <div className="panel-raised divide-y divide-[var(--color-hairline)] rounded-[var(--radius-lg)] border border-[var(--color-border)]">
            {roles.map((role) => (
              <label key={role} className="flex items-center gap-2 px-3 py-2 text-[12.5px]">
                <span className="w-[92px] shrink-0 truncate font-medium" style={{ color: roleColor(role) }}>
                  {role}
                </span>
                <select
                  value={roleAgents[role] ?? ""}
                  disabled={!binding || setBinding.isPending}
                  onChange={(e) => save({ roleAgents: { ...roleAgents, [role]: e.target.value } })}
                  className={selectCls}
                >
                  <option value="">No agent</option>
                  {bindableAgents(agents, roleAgents[role]).map((a) => (
                    <option key={a.id} value={a.id}>
                      {agentLabel(a)}
                    </option>
                  ))}
                </select>
              </label>
            ))}
          </div>
        </div>
      )}

      {inputs.length > 0 && (
        <div className="flex flex-col gap-2">
          <h3 className={sectionTitle}>Inputs</h3>
          <div className="panel-raised divide-y divide-[var(--color-hairline)] rounded-[var(--radius-lg)] border border-[var(--color-border)]">
            {inputs.map(([name, input]) => (
              <label key={name} className="flex items-center justify-between gap-2 px-3 py-2 text-[12.5px]">
                <span className="truncate font-mono text-[12px] text-[var(--color-muted)]">{name}</span>
                <input
                  type={input.type === "number" ? "number" : "text"}
                  min={input.min}
                  max={input.max}
                  disabled={!binding || setBinding.isPending}
                  defaultValue={String(inputValues[name] ?? input.default ?? "")}
                  onBlur={(e) => {
                    const raw = e.target.value;
                    const value = input.type === "number" ? Number(raw) : raw;
                    if (value !== (inputValues[name] ?? input.default)) {
                      save({ inputs: { ...inputValues, [name]: value } });
                    }
                  }}
                  className="h-7 w-24 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[12.5px] text-[var(--color-fg)] focus-ring"
                />
              </label>
            ))}
          </div>
        </div>
      )}

      {prompts.length > 0 && (
        <div className="flex flex-col gap-2">
          <h3 className={sectionTitle}>Prompts</h3>
          <div className="panel-raised divide-y divide-[var(--color-hairline)] rounded-[var(--radius-lg)] border border-[var(--color-border)]">
            {prompts.map((ref) => (
              <div key={ref}>
                <button
                  onClick={() => togglePrompt(ref)}
                  aria-expanded={openPrompt === ref}
                  className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left font-mono text-[12px] text-[var(--color-fg)] transition-colors hover:bg-[var(--color-elevated)]/60 focus-ring"
                >
                  {ref.replace(/^prompts\//, "")}
                  <span className="font-sans text-[11.5px] text-[var(--color-accent)]">
                    {openPrompt === ref ? "Close" : "Edit"}
                  </span>
                </button>
                {openPrompt === ref && (
                  <div className="flex flex-col gap-2 border-t border-[var(--color-hairline)] bg-[var(--color-bg)]/60 p-2">
                    <textarea
                      value={promptDraft}
                      onChange={(e) => setPromptDraft(e.target.value)}
                      rows={12}
                      aria-label={`Prompt ${ref}`}
                      spellCheck={false}
                      className="w-full resize-y rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2.5 py-2 font-mono text-[11.5px] leading-relaxed text-[var(--color-fg)] outline-none focus:border-[var(--color-accent)]"
                    />
                    <div className="flex items-center gap-2">
                      <Button
                        variant="primary"
                        size="sm"
                        disabled={saveDefinition.isPending || promptDraft === (def.prompts?.[ref] ?? "")}
                        onClick={() => savePrompt(ref)}
                      >
                        Save as version {workflow.version + 1}
                      </Button>
                      {saveDefinition.error && (
                        <span className="text-[11.5px] text-[var(--color-danger-fg)]">
                          {saveDefinition.error.message}
                        </span>
                      )}
                    </div>
                  </div>
                )}
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}

function Library({
  workflows,
  selectedId,
  onSelect,
}: {
  workflows: Workflow[];
  selectedId: string | null;
  onSelect: (id: string) => void;
}) {
  if (workflows.length === 0) return null;
  return (
    <section className="flex flex-col gap-2">
      <div className="flex items-baseline gap-3">
        <h2 className={sectionTitle}>Library</h2>
        <span className="text-[12.5px] text-[var(--color-muted)]">Workflows that this project does not enable.</span>
      </div>
      <div className="flex flex-wrap gap-2">
        {workflows.map((w) => (
          <button
            key={w.id}
            onClick={() => onSelect(w.id)}
            aria-pressed={w.id === selectedId}
            className={cn(
              "rounded-[var(--radius-md)] border px-2.5 py-1.5 text-left transition-colors focus-ring",
              w.id === selectedId
                ? "border-[color-mix(in_srgb,var(--color-accent)_55%,transparent)] bg-[color-mix(in_srgb,var(--color-accent)_14%,transparent)]"
                : "border-[var(--color-border)] bg-[var(--color-panel)] hover:border-[var(--color-line-strong)]",
            )}
          >
            <span className="font-mono text-[12px] text-[var(--color-fg)]">{w.slug}</span>
            <span className="ml-2 text-[11.5px] text-[var(--color-faint)]">
              on {w.definition.on.states.join(", ")}
            </span>
          </button>
        ))}
      </div>
    </section>
  );
}

/** One machine: the daemons report one runtime for each agent CLI. */
function machines(runtimes: Runtime[]): { daemonId: string; name: string; online: boolean }[] {
  const out = new Map<string, { daemonId: string; name: string; online: boolean }>();
  for (const r of runtimes) {
    const cur = out.get(r.daemonId);
    out.set(r.daemonId, {
      daemonId: r.daemonId,
      name: r.name || r.daemonId,
      online: (cur?.online ?? false) || r.status === "online",
    });
  }
  return [...out.values()];
}

function Repos({ project }: { project: Project }) {
  const projectId = project.id;
  const runtimes = useRuntimes();
  const repos = useProjectRepos(projectId);
  const setRepo = useSetProjectRepo(projectId);
  const updateProject = useUpdateProject();
  const { user } = useAuth();
  const list = machines(runtimes.data ?? []);
  // The machines are those of the caller; another user can send the same daemon id.
  const byDaemon = new Map((repos.data ?? []).filter((r) => r.userId === user?.id).map((r) => [r.daemonId, r]));

  return (
    <section className="flex flex-col gap-2">
      <div className="flex items-baseline gap-3">
        <h2 className={sectionTitle}>Repository</h2>
        <span className="text-[12.5px] text-[var(--color-muted)]">
          The code of this project. Each issue gets a git worktree of it.
        </span>
      </div>
      <form
        key={`${project.repoUrl}:${project.repoBranch}`}
        className="panel-raised flex flex-wrap items-center gap-2 rounded-[var(--radius-lg)] border border-[var(--color-border)] px-3 py-2.5"
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          updateProject.mutate({
            id: projectId,
            input: {
              repoUrl: String(data.get("repoUrl") ?? ""),
              repoBranch: String(data.get("repoBranch") ?? ""),
            },
          });
        }}
      >
        <span className="w-[140px] shrink-0 text-[12.5px] text-[var(--color-fg)]">GitHub repository</span>
        <RepoUrlField
          defaultValue={project.repoUrl ?? ""}
          placeholder="Pick a repo or type owner/name"
          aria-label="GitHub repository"
          className="min-w-[200px] flex-1"
        />
        <Input
          name="repoBranch"
          defaultValue={project.repoBranch}
          placeholder="base branch"
          aria-label="Base branch of the GitHub repository"
          className="w-32 font-mono text-[12px]"
        />
        <Button type="submit" variant="secondary" size="sm" disabled={updateProject.isPending}>
          Save
        </Button>
        <p className="basis-full text-[11.5px] leading-relaxed text-[var(--color-faint)]">
          A machine clones it into <span className="font-mono">~/cotask_workspaces/.repos</span> with its own
          git credentials (ssh keys or <span className="font-mono">gh auth login</span>). A local folder below
          wins on its machine.
        </p>
      </form>
      {updateProject.error && (
        <p className="text-[12px] text-[var(--color-danger-fg)]">{updateProject.error.message}</p>
      )}
      <div className="mt-1 text-[12px] text-[var(--color-muted)]">Local folder on each machine (optional)</div>
      {list.length === 0 ? (
        <p className="text-[12.5px] text-[var(--color-faint)]">
          No machine is connected. Start the daemon with{" "}
          <span className="font-mono text-[12px] text-[var(--color-fg)]">cotask daemon start</span>.
        </p>
      ) : (
        <div className="panel-raised divide-y divide-[var(--color-hairline)] rounded-[var(--radius-lg)] border border-[var(--color-border)]">
          {list.map((m) => {
            const repo = byDaemon.get(m.daemonId);
            return (
              <form
                key={`${m.daemonId}:${repo?.root ?? ""}:${repo?.baseBranch ?? ""}`}
                className="flex flex-wrap items-center gap-2 px-3 py-2.5"
                onSubmit={(e) => {
                  e.preventDefault();
                  const data = new FormData(e.currentTarget);
                  setRepo.mutate({
                    daemonId: m.daemonId,
                    root: String(data.get("root") ?? ""),
                    baseBranch: String(data.get("base") ?? ""),
                  });
                }}
              >
                <span className="w-[140px] shrink-0 truncate text-[12.5px] text-[var(--color-fg)]" title={m.daemonId}>
                  {m.name}
                </span>
                <Input
                  name="root"
                  defaultValue={repo?.root ?? ""}
                  placeholder="/path/to/the/repository"
                  aria-label={`Repository path on ${m.name}`}
                  className="min-w-[200px] flex-1 font-mono text-[12px]"
                />
                <Input
                  name="base"
                  defaultValue={repo?.baseBranch ?? ""}
                  placeholder="base branch"
                  aria-label={`Base branch on ${m.name}`}
                  className="w-32 font-mono text-[12px]"
                />
                <Button type="submit" variant="secondary" size="sm" disabled={setRepo.isPending}>
                  Save
                </Button>
              </form>
            );
          })}
        </div>
      )}
      {setRepo.error && <p className="text-[12px] text-[var(--color-danger-fg)]">{setRepo.error.message}</p>}
    </section>
  );
}

/** The repository field of the repository form: a named, uncontrolled value for FormData. */
function RepoUrlField({
  defaultValue,
  ...props
}: {
  defaultValue: string;
  placeholder: string;
  className?: string;
  "aria-label": string;
}) {
  const [value, setValue] = useState(defaultValue);
  return (
    <>
      <RepoUrlInput {...props} savedUrl={defaultValue} value={value} onValueChange={setValue} />
      <input type="hidden" name="repoUrl" value={value} />
    </>
  );
}
