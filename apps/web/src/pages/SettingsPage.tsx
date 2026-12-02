import { useEffect, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import {
  AlertTriangle,
  Bell,
  Bot,
  Check,
  MessageSquare,
  Monitor,
  Moon,
  Palette,
  Plug,
  Sun,
  User as UserIcon,
  Users,
} from "lucide-react";
import type { Theme } from "@cotask/core";
import { useSettings, useUpdateSettings } from "@/hooks/queries";
import { useTheme } from "@/hooks/useTheme";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input, Textarea } from "@/components/ui/Field";
import { GitHubIntegration } from "@/components/settings/GitHubIntegration";
import { LarkIntegration } from "@/components/settings/LarkIntegration";
import { TeamMembers } from "@/components/settings/TeamMembers";
import { cn } from "@/lib/cn";
import { useTeamPath } from "@/team/TeamScope";

type TabId =
  | "profile"
  | "members"
  | "appearance"
  | "notifications"
  | "agents"
  | "chat"
  | "integrations"
  | "danger";

const TABS: { id: TabId; label: string; icon: ReactNode }[] = [
  { id: "profile", label: "Profile", icon: <UserIcon size={15} /> },
  { id: "members", label: "Members", icon: <Users size={15} /> },
  { id: "appearance", label: "Appearance", icon: <Palette size={15} /> },
  { id: "notifications", label: "Notifications", icon: <Bell size={15} /> },
  { id: "agents", label: "Agents", icon: <Bot size={15} /> },
  { id: "chat", label: "Chat", icon: <MessageSquare size={15} /> },
  { id: "integrations", label: "Integrations", icon: <Plug size={15} /> },
  { id: "danger", label: "Danger zone", icon: <AlertTriangle size={15} /> },
];

const DEFAULT_TAB: TabId = "profile";

function isTab(v: string | null): v is TabId {
  return TABS.some((t) => t.id === v);
}

function prefBool(
  prefs: Record<string, unknown>,
  key: string,
  fallback: boolean,
): boolean {
  const v = prefs[key];
  return typeof v === "boolean" ? v : fallback;
}

// ── Shared bits ───────────────────────────────────────────────────────────────
function Section({
  title,
  description,
  children,
}: {
  title: string;
  description?: string;
  children: ReactNode;
}) {
  return (
    <section>
      <h2 className="text-[17px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
        {title}
      </h2>
      {description && (
        <p className="mt-1 text-[13px] leading-relaxed text-[var(--color-muted)]">
          {description}
        </p>
      )}
      <div className="mt-4">{children}</div>
    </section>
  );
}

function Toggle({
  checked,
  onChange,
  disabled,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={cn(
        "relative inline-flex h-[22px] w-[38px] shrink-0 items-center rounded-full border transition-colors focus-ring disabled:opacity-50",
        checked
          ? "border-[var(--color-accent)] bg-[var(--color-accent)]"
          : "border-[var(--color-border)] bg-[var(--color-elevated)]",
      )}
    >
      <span
        className={cn(
          "inline-block h-[16px] w-[16px] transform rounded-full bg-white shadow-sm transition-transform",
          checked ? "translate-x-[18px]" : "translate-x-[3px]",
        )}
      />
    </button>
  );
}

function SettingRow({
  title,
  description,
  control,
}: {
  title: string;
  description?: string;
  control: ReactNode;
}) {
  return (
    <div className="flex items-center justify-between gap-4 border-b border-[var(--color-hairline)] py-3 last:border-0">
      <div className="min-w-0">
        <div className="text-[13px] font-medium text-[var(--color-fg)]">{title}</div>
        {description && (
          <div className="mt-0.5 text-[12px] leading-relaxed text-[var(--color-muted)]">
            {description}
          </div>
        )}
      </div>
      <div className="shrink-0">{control}</div>
    </div>
  );
}

function SavedHint({ show }: { show: boolean }) {
  if (!show) return null;
  return (
    <span className="inline-flex items-center gap-1 text-[12px] text-[var(--color-status-done)]">
      <Check size={13} /> Saved
    </span>
  );
}

// ── Sections ──────────────────────────────────────────────────────────────────
function ProfileSection() {
  const settings = useSettings();
  const update = useUpdateSettings();
  const [displayName, setDisplayName] = useState("");
  const [profileDescription, setProfileDescription] = useState("");
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    if (!settings.data) return;
    setDisplayName(settings.data.displayName ?? "");
    setProfileDescription(settings.data.profileDescription ?? "");
  }, [settings.data]);

  const dirty =
    settings.data != null &&
    (displayName !== (settings.data.displayName ?? "") ||
      profileDescription !== (settings.data.profileDescription ?? ""));

  async function save() {
    setSaved(false);
    await update.mutateAsync({ displayName, profileDescription });
    setSaved(true);
    window.setTimeout(() => setSaved(false), 2000);
  }

  return (
    <Section
      title="Profile"
      description="How you appear across cotask. Used in chat and on tasks you own."
    >
      <div className="max-w-md space-y-4">
        <div>
          <FieldLabel>Display name</FieldLabel>
          <Input
            value={displayName}
            onChange={(e) => setDisplayName(e.target.value)}
            placeholder="Your name"
          />
        </div>
        <div>
          <FieldLabel>About</FieldLabel>
          <Textarea
            value={profileDescription}
            onChange={(e) => setProfileDescription(e.target.value)}
            placeholder="A short description (optional)"
            rows={3}
          />
        </div>
        <div className="flex items-center gap-3">
          <Button
            variant="primary"
            size="sm"
            onClick={save}
            disabled={!dirty || update.isPending}
          >
            {update.isPending ? "Saving…" : "Save changes"}
          </Button>
          <SavedHint show={saved} />
        </div>
      </div>
    </Section>
  );
}

function AppearanceSection() {
  const { theme, setTheme } = useTheme();

  const options: { value: Theme; label: string; icon: ReactNode }[] = [
    { value: "light", label: "Light", icon: <Sun size={18} /> },
    { value: "dark", label: "Dark", icon: <Moon size={18} /> },
    { value: "system", label: "System", icon: <Monitor size={18} /> },
  ];

  return (
    <Section
      title="Appearance"
      description="Choose how cotask looks. System follows your operating system."
    >
      <div className="grid max-w-lg grid-cols-3 gap-3">
        {options.map((opt) => {
          const active = theme === opt.value;
          return (
            <button
              key={opt.value}
              onClick={() => setTheme(opt.value)}
              className={cn(
                "flex flex-col items-center gap-2 rounded-[var(--radius-lg)] border px-3 py-4 transition-colors focus-ring",
                active
                  ? "border-[var(--color-accent)] bg-[color-mix(in_srgb,var(--color-accent)_12%,transparent)] text-[var(--color-fg-strong)]"
                  : "border-[var(--color-border)] text-[var(--color-muted)] hover:border-[var(--color-line-strong)] hover:bg-[var(--color-elevated)]/50",
              )}
            >
              <span className={active ? "text-[var(--color-accent)]" : ""}>
                {opt.icon}
              </span>
              <span className="text-[13px] font-medium">{opt.label}</span>
              {active && (
                <span className="flex items-center gap-1 text-[11px] text-[var(--color-accent)]">
                  <Check size={11} /> Active
                </span>
              )}
            </button>
          );
        })}
      </div>
    </Section>
  );
}

function NotificationsSection() {
  const settings = useSettings();
  const update = useUpdateSettings();
  const prefs = settings.data?.preferences ?? {};

  function setPref(key: string, value: boolean) {
    update.mutate({ preferences: { ...prefs, [key]: value } });
  }

  return (
    <Section
      title="Notifications"
      description="Control which events cotask surfaces to you. Saved instantly."
    >
      <div className="max-w-xl">
        <SettingRow
          title="Task completed"
          description="Notify when an agent finishes a task you started."
          control={
            <Toggle
              checked={prefBool(prefs, "notifyTaskComplete", true)}
              onChange={(v) => setPref("notifyTaskComplete", v)}
              disabled={!settings.data}
            />
          }
        />
        <SettingRow
          title="Task failed"
          description="Notify when a task ends in an error."
          control={
            <Toggle
              checked={prefBool(prefs, "notifyTaskFailed", true)}
              onChange={(v) => setPref("notifyTaskFailed", v)}
              disabled={!settings.data}
            />
          }
        />
        <SettingRow
          title="Chat replies"
          description="Notify on new assistant replies in background sessions."
          control={
            <Toggle
              checked={prefBool(prefs, "notifyChatReplies", false)}
              onChange={(v) => setPref("notifyChatReplies", v)}
              disabled={!settings.data}
            />
          }
        />
      </div>
    </Section>
  );
}

function AgentsSection() {
  const path = useTeamPath();
  return (
    <Section
      title="Agents"
      description="cotask runs your tasks through coding agents exposed by local daemons."
    >
      <div className="max-w-xl space-y-4">
        <div className="rounded-[var(--radius-xl)] border border-[var(--color-border)] bg-[var(--color-surface)]/50 p-4">
          <p className="text-[13px] leading-relaxed text-[var(--color-muted)]">
            Connect a machine, manage connected runtimes and browse available
            agents on the Agents page.
          </p>
          <div className="mt-3">
            <Link to={path("/agents")}>
              <Button variant="secondary" size="sm">
                <Bot size={14} /> Open Agents
              </Button>
            </Link>
          </div>
        </div>
      </div>
    </Section>
  );
}

function ChatSection() {
  const settings = useSettings();
  const update = useUpdateSettings();
  const prefs = settings.data?.preferences ?? {};

  function setPref(key: string, value: boolean) {
    update.mutate({ preferences: { ...prefs, [key]: value } });
  }

  return (
    <Section
      title="Chat"
      description="Tune how the chat composer and conversation behave."
    >
      <div className="max-w-xl">
        <SettingRow
          title="Send on Enter"
          description="Press Enter to send; Shift+Enter inserts a newline. When off, Enter inserts a newline and ⌘/Ctrl+Enter sends."
          control={
            <Toggle
              checked={prefBool(prefs, "chatSendOnEnter", true)}
              onChange={(v) => setPref("chatSendOnEnter", v)}
              disabled={!settings.data}
            />
          }
        />
        <SettingRow
          title="Show live timeline"
          description="Stream the agent's thinking and tool calls while a task runs."
          control={
            <Toggle
              checked={prefBool(prefs, "chatShowTimeline", true)}
              onChange={(v) => setPref("chatShowTimeline", v)}
              disabled={!settings.data}
            />
          }
        />
      </div>
    </Section>
  );
}

function MembersSection() {
  return (
    <Section
      title="Members"
      description="The people of your team and their roles. Owners and admins change roles and remove members; only an owner makes or changes an owner."
    >
      <TeamMembers />
    </Section>
  );
}

function IntegrationsSection() {
  return (
    <div className="space-y-10">
      <Section
        title="GitHub"
        description="Install the GitHub App on your repositories. Their pull requests then show the live state and the checks on the tasks, and a merge ends the task."
      >
        <GitHubIntegration />
      </Section>
      <Section
        title="Integrations"
        description="Connect cotask to your chat tools. Messages route to the selected agent."
      >
        <LarkIntegration />
      </Section>
    </div>
  );
}

function DangerSection() {
  const settings = useSettings();
  const update = useUpdateSettings();
  const [confirming, setConfirming] = useState(false);

  function reset() {
    update.mutate({ preferences: {} });
    setConfirming(false);
  }

  return (
    <Section
      title="Danger zone"
      description="Irreversible or destructive actions."
    >
      <div className="max-w-xl rounded-[var(--radius-xl)] border border-[color-mix(in_srgb,var(--color-danger)_35%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_7%,transparent)] p-4">
        <div className="flex items-center justify-between gap-4">
          <div>
            <div className="text-[13px] font-medium text-[var(--color-fg)]">
              Reset preferences
            </div>
            <div className="mt-0.5 text-[12px] leading-relaxed text-[var(--color-muted)]">
              Clears notification and chat preferences back to defaults. Your
              profile and theme are kept.
            </div>
          </div>
          {confirming ? (
            <div className="flex shrink-0 items-center gap-2">
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setConfirming(false)}
                disabled={update.isPending}
              >
                Cancel
              </Button>
              <Button
                variant="danger"
                size="sm"
                onClick={reset}
                disabled={update.isPending || !settings.data}
              >
                Confirm reset
              </Button>
            </div>
          ) : (
            <Button
              variant="danger"
              size="sm"
              className="shrink-0"
              onClick={() => setConfirming(true)}
              disabled={!settings.data}
            >
              Reset
            </Button>
          )}
        </div>
      </div>
    </Section>
  );
}

// ── Page ──────────────────────────────────────────────────────────────────────
export function SettingsPage() {
  const [params, setParams] = useSearchParams();
  const tabParam = params.get("tab");
  const active: TabId = isTab(tabParam) ? tabParam : DEFAULT_TAB;

  function selectTab(id: TabId) {
    setParams(id === DEFAULT_TAB ? {} : { tab: id }, { replace: true });
  }

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-3xl px-6 py-8">
        <header className="mb-6">
          <h1 className="font-display text-[22px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
            Settings
          </h1>
          <p className="mt-1 text-[13px] text-[var(--color-muted)]">
            Manage your profile, team, appearance, agents and integrations.
          </p>
        </header>

        <div className="flex flex-col gap-6 sm:flex-row sm:gap-8">
          <nav className="flex shrink-0 gap-1 overflow-x-auto sm:w-44 sm:flex-col sm:overflow-visible">
            {TABS.map((t) => {
              const on = active === t.id;
              return (
                <button
                  key={t.id}
                  onClick={() => selectTab(t.id)}
                  className={cn(
                    "group flex items-center gap-2.5 whitespace-nowrap rounded-[var(--radius-md)] px-2.5 py-1.5 text-[13px] transition-colors focus-ring",
                    on
                      ? "bg-[var(--color-elevated)] font-medium text-[var(--color-fg-strong)]"
                      : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)]/60 hover:text-[var(--color-fg)]",
                  )}
                >
                  <span
                    className={cn(
                      "flex h-4 w-4 items-center justify-center",
                      on
                        ? "text-[var(--color-accent)]"
                        : "text-[var(--color-faint)] group-hover:text-[var(--color-muted)]",
                    )}
                  >
                    {t.icon}
                  </span>
                  {t.label}
                </button>
              );
            })}
          </nav>

          <div className="min-w-0 flex-1 pb-10">
            {active === "profile" && <ProfileSection />}
            {active === "members" && <MembersSection />}
            {active === "appearance" && <AppearanceSection />}
            {active === "notifications" && <NotificationsSection />}
            {active === "agents" && <AgentsSection />}
            {active === "chat" && <ChatSection />}
            {active === "integrations" && <IntegrationsSection />}
            {active === "danger" && <DangerSection />}
          </div>
        </div>
      </div>
    </div>
  );
}
