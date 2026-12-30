import { useState } from "react";
import { Check, Plus, Trash2 } from "lucide-react";
import type { CreateLarkBindingInput } from "@cotask/core";
import {
  useAgents,
  useCreateLarkBinding,
  useDeleteLarkBinding,
  useLarkBindings,
  useProjects,
  useUpdateLarkBinding,
} from "@/hooks/queries";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input } from "@/components/ui/Field";
import { usePermissions } from "@/hooks/teamQueries";
import { CopyButton } from "@/components/ui/CopyButton";
import { cn } from "@/lib/cn";
import { useAuth } from "@/auth/AuthContext";
import { ownAgents } from "@/lib/agents";

const REGION_LABELS: Record<"feishu" | "lark", string> = {
  feishu: "Feishu (China)",
  lark: "Lark (International)",
};

const CONSOLE_STEPS = [
  "Create a custom app in the Feishu/Lark developer console.",
  "Enable the bot capability and add it to the target chats.",
  "Grant message scopes (im:message, im:message:send_as_bot).",
  "Under Event Subscriptions, set the Request URL to the webhook below.",
  "Copy the App ID, App Secret, Verification Token (and Encrypt Key if enabled).",
];

const selectClass =
  "h-8 w-full rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2.5 text-[13px] text-[var(--color-fg)] shadow-[inset_0_1px_2px_#00000033] outline-none transition-[border-color,box-shadow] focus:border-[var(--color-accent)] focus:shadow-[inset_0_1px_2px_#00000033,0_0_0_3px_color-mix(in_srgb,var(--color-accent)_22%,transparent)]";

function StatusBadge({ status }: { status: "active" | "revoked" }) {
  const active = status === "active";
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-full border px-1.5 py-px text-[10.5px] font-medium uppercase tracking-wide",
        active
          ? "border-[color-mix(in_srgb,var(--color-status-done)_45%,transparent)] text-[var(--color-status-done)]"
          : "border-[var(--color-border)] text-[var(--color-faint)]",
      )}
    >
      {status}
    </span>
  );
}

const EMPTY_FORM = {
  name: "",
  appId: "",
  appSecret: "",
  verificationToken: "",
  encryptKey: "",
  defaultChatId: "",
  region: "feishu" as "feishu" | "lark",
  agentId: "",
  projectId: "",
};

export function LarkIntegration() {
  const bindings = useLarkBindings();
  const agents = useAgents();
  const projects = useProjects();
  const { user } = useAuth();
  const createBinding = useCreateLarkBinding();
  const updateBinding = useUpdateLarkBinding();
  const deleteBinding = useDeleteLarkBinding();
  const { canManageTeam } = usePermissions();

  const [showForm, setShowForm] = useState(false);
  const [form, setForm] = useState({ ...EMPTY_FORM });
  const [error, setError] = useState<string | null>(null);

  // A message from Lark goes to a chat of the user with the agent.
  const agentList = ownAgents(agents.data ?? [], user?.id);
  const activeProjects = (projects.data ?? []).filter((p) => p.status === "active");
  const projectsForAgent = (agentId: string | null) =>
    agentId ? activeProjects.filter((p) => p.botAgentId === agentId) : [];
  const formProjects = projectsForAgent(form.agentId || null);
  const list = bindings.data ?? [];

  function set<K extends keyof typeof form>(key: K, value: (typeof form)[K]) {
    setForm((f) => ({ ...f, [key]: value }));
  }

  async function submit() {
    if (!form.appId.trim() || !form.appSecret.trim() || !form.verificationToken.trim()) {
      setError("App ID, App Secret and Verification Token are required.");
      return;
    }
    setError(null);
    const input: CreateLarkBindingInput = {
      name: form.name.trim() || undefined,
      appId: form.appId.trim(),
      appSecret: form.appSecret.trim(),
      verificationToken: form.verificationToken.trim(),
      encryptKey: form.encryptKey.trim() || undefined,
      defaultChatId: form.defaultChatId.trim() || undefined,
      region: form.region,
      agentId: form.agentId || null,
      projectId: form.projectId || null,
    };
    try {
      await createBinding.mutateAsync(input);
      setForm({ ...EMPTY_FORM });
      setShowForm(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to create binding");
    }
  }

  return (
    <div className="space-y-4">
      {/* Existing bindings */}
      {list.length > 0 && (
        <div className="panel-raised divide-y divide-[var(--color-hairline)] overflow-hidden rounded-[var(--radius-xl)] border border-[var(--color-border)]">
          {list.map((b) => (
            <div key={b.id} className="px-4 py-3">
              <div className="flex items-center gap-2">
                <span className="truncate text-[13px] font-medium text-[var(--color-fg)]">
                  {b.name || b.appId}
                </span>
                <span className="rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] text-[var(--color-muted)]">
                  {REGION_LABELS[b.region]}
                </span>
                <StatusBadge status={b.status} />
                {canManageTeam && (
                <button
                  onClick={() => deleteBinding.mutate(b.id)}
                  className="ml-auto rounded-[var(--radius-sm)] p-1 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-danger)] focus-ring"
                  aria-label="Delete binding"
                  title="Delete binding"
                >
                  <Trash2 size={14} />
                </button>
                )}
              </div>
              <div className="mt-1 font-mono text-[11.5px] text-[var(--color-faint)]">
                App ID: {b.appId}
              </div>
              {(() => {
                const eligible = projectsForAgent(b.agentId);
                const pinned = b.projectId ? activeProjects.find((p) => p.id === b.projectId) : null;
                const stalePin = !!b.projectId && (!pinned || pinned.botAgentId !== b.agentId);
                const ambiguous = !b.projectId && eligible.length > 1;
                return (
                  <div className="mt-2 space-y-1.5">
                    {stalePin && (
                      <div className="rounded-[var(--radius-sm)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_10%,transparent)] px-2 py-1 text-[11.5px] text-[var(--color-danger-fg)]">
                        Pinned project no longer uses this bot agent; inbound messages fail closed until reassigned.
                      </div>
                    )}
                    {ambiguous && (
                      <div className="rounded-[var(--radius-sm)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 py-1 text-[11.5px] text-[var(--color-muted)]">
                        This agent serves multiple projects. Pin a project so muted threads can unmute cleanly.
                      </div>
                    )}
                    {canManageTeam && b.agentId && eligible.length > 0 && (
                      <div className="flex items-center gap-2">
                        <span className="text-[11.5px] text-[var(--color-muted)]">Project:</span>
                        <select
                          aria-label={`Project for ${b.name || b.appId}`}
                          className={cn(selectClass, "max-w-[260px]")}
                          value={b.projectId ?? ""}
                          disabled={updateBinding.isPending}
                          onChange={(e) =>
                            updateBinding.mutate({
                              id: b.id,
                              input: { projectId: e.target.value || null },
                            })
                          }
                        >
                          <option value="">Unpinned</option>
                          {eligible.map((p) => (
                            <option key={p.id} value={p.id}>
                              {p.name} ({p.key})
                            </option>
                          ))}
                          {stalePin && b.projectId && (
                            <option value={b.projectId}>{pinned ? `${pinned.name} (stale)` : b.projectId}</option>
                          )}
                        </select>
                      </div>
                    )}
                  </div>
                );
              })()}
              {b.webhookUrl && (
                <div className="mt-2 flex items-center gap-2">
                  <code className="min-w-0 flex-1 truncate rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/60 px-2.5 py-1.5 font-mono text-[12px] text-[var(--color-muted)]">
                    {b.webhookUrl}
                  </code>
                  <CopyButton value={b.webhookUrl} />
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      {/* Add / form */}
      {!canManageTeam ? (
        <p className="text-[12px] text-[var(--color-muted)]">An owner or an admin of the team connects Feishu.</p>
      ) : !showForm ? (
        <Button variant="secondary" size="sm" onClick={() => setShowForm(true)}>
          <Plus size={14} /> Connect Feishu
        </Button>
      ) : (
        <div className="panel-raised space-y-3 rounded-[var(--radius-xl)] border border-[var(--color-border)] p-4">
          <div className="grid grid-cols-2 gap-3">
            <div className="col-span-2">
              <FieldLabel>Name</FieldLabel>
              <Input
                value={form.name}
                onChange={(e) => set("name", e.target.value)}
                placeholder="Team bot"
              />
            </div>
            <div>
              <FieldLabel>App ID</FieldLabel>
              <Input
                value={form.appId}
                onChange={(e) => set("appId", e.target.value)}
                placeholder="cli_xxx"
              />
            </div>
            <div>
              <FieldLabel>App Secret</FieldLabel>
              <Input
                type="password"
                value={form.appSecret}
                onChange={(e) => set("appSecret", e.target.value)}
                placeholder="••••••••"
              />
            </div>
            <div>
              <FieldLabel>Verification Token</FieldLabel>
              <Input
                value={form.verificationToken}
                onChange={(e) => set("verificationToken", e.target.value)}
                placeholder="v_xxx"
              />
            </div>
            <div>
              <FieldLabel>Encrypt Key (optional)</FieldLabel>
              <Input
                value={form.encryptKey}
                onChange={(e) => set("encryptKey", e.target.value)}
                placeholder="Leave blank if unused"
              />
            </div>
            <div>
              <FieldLabel>Default Chat ID (optional)</FieldLabel>
              <Input
                value={form.defaultChatId}
                onChange={(e) => set("defaultChatId", e.target.value)}
                placeholder="oc_xxx"
              />
            </div>
            <div>
              <FieldLabel>Region</FieldLabel>
              <select
                className={selectClass}
                value={form.region}
                onChange={(e) => set("region", e.target.value as "feishu" | "lark")}
              >
                <option value="feishu">{REGION_LABELS.feishu}</option>
                <option value="lark">{REGION_LABELS.lark}</option>
              </select>
            </div>
            <div className="col-span-2">
              <FieldLabel>Agent</FieldLabel>
              <select
                className={selectClass}
                value={form.agentId}
                onChange={(e) => setForm((f) => ({ ...f, agentId: e.target.value, projectId: "" }))}
              >
                <option value="">No agent (route manually)</option>
                {agentList.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.name} · {a.provider}
                  </option>
                ))}
              </select>
            </div>
            {form.agentId && formProjects.length > 0 && (
              <div className="col-span-2">
                <FieldLabel>Project (optional)</FieldLabel>
                <select
                  aria-label="Project"
                  className={selectClass}
                  value={form.projectId}
                  onChange={(e) => set("projectId", e.target.value)}
                >
                  <option value="">Auto (single project using this bot)</option>
                  {formProjects.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name} ({p.key})
                    </option>
                  ))}
                </select>
              </div>
            )}
          </div>

          {error && (
            <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
              {error}
            </div>
          )}

          <div className="flex items-center justify-end gap-2">
            <Button
              variant="ghost"
              size="sm"
              onClick={() => {
                setShowForm(false);
                setError(null);
              }}
              disabled={createBinding.isPending}
            >
              Cancel
            </Button>
            <Button
              variant="primary"
              size="sm"
              onClick={submit}
              disabled={createBinding.isPending}
            >
              {createBinding.isPending ? "Connecting…" : "Connect"}
            </Button>
          </div>
        </div>
      )}

      {/* Console checklist */}
      <div className="rounded-[var(--radius-xl)] border border-[var(--color-border)] bg-[var(--color-surface)]/50 p-4">
        <div className="mb-2 text-[11px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)]">
          Feishu console setup
        </div>
        <ol className="space-y-1.5">
          {CONSOLE_STEPS.map((step, i) => (
            <li key={i} className="flex items-start gap-2 text-[12.5px] text-[var(--color-muted)]">
              <Check size={13} className="mt-0.5 shrink-0 text-[var(--color-status-done)]" />
              <span>{step}</span>
            </li>
          ))}
        </ol>
      </div>
    </div>
  );
}
