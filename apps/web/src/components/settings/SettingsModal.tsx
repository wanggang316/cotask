import { useEffect, useRef, useState, type ReactNode } from "react";
import { useLocation, useNavigate, useSearchParams, type Location } from "react-router-dom";
import {
  AlertTriangle,
  ArrowUpRight,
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
  X,
} from "lucide-react";
import type { Theme } from "@cotask/core";
import { useSettings, useUpdateSettings } from "@/hooks/queries";
import { useTheme } from "@/hooks/useTheme";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input, Textarea } from "@/components/ui/Field";
import { GitHubIntegration } from "@/components/settings/GitHubIntegration";
import { LarkIntegration } from "@/components/settings/LarkIntegration";
import { TeamMembers } from "@/components/settings/TeamMembers";
import { useAuth } from "@/auth/AuthContext";
import { cn } from "@/lib/cn";
import { useTeamPath } from "@/team/TeamScope";

/**
 * Settings, as a dialog over the page that opened it: the sections in a
 * navigation on the left, the selected section on the right. On a narrow
 * screen the navigation is a row of tabs above the section. The section is
 * in the URL (/settings?tab=<id>), so a link opens it.
 */

type SectionId =
  | "profile"
  | "appearance"
  | "notifications"
  | "chat"
  | "members"
  | "integrations"
  | "danger";

interface NavItem {
  /** A section of the dialog, or "agents" for the Agents page. */
  id: SectionId | "agents";
  label: string;
  icon: ReactNode;
}

const NAV: { title: string; items: NavItem[] }[] = [
  {
    title: "Account",
    items: [
      { id: "profile", label: "Profile", icon: <UserIcon size={15} /> },
      { id: "appearance", label: "Appearance", icon: <Palette size={15} /> },
      { id: "notifications", label: "Notifications", icon: <Bell size={15} /> },
      { id: "chat", label: "Chat", icon: <MessageSquare size={15} /> },
    ],
  },
  {
    title: "Team",
    items: [
      { id: "members", label: "Members", icon: <Users size={15} /> },
      { id: "integrations", label: "Integrations", icon: <Plug size={15} /> },
      { id: "agents", label: "Agents", icon: <Bot size={15} /> },
    ],
  },
  {
    title: "Advanced",
    items: [{ id: "danger", label: "Danger zone", icon: <AlertTriangle size={15} /> }],
  },
];

const SECTIONS: SectionId[] = [
  "profile",
  "appearance",
  "notifications",
  "chat",
  "members",
  "integrations",
  "danger",
];

const DEFAULT_SECTION: SectionId = "profile";

function isSection(v: string | null): v is SectionId {
  return SECTIONS.includes(v as SectionId);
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

/** The heading of a section: a title, a line on what it is for, a rule. */
function SectionHeader({ title, description }: { title: string; description: string }) {
  return (
    <header className="mb-6 border-b border-[var(--color-hairline)] pb-5">
      <h1 className="text-[18px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
        {title}
      </h1>
      <p className="mt-1 text-[13px] leading-relaxed text-[var(--color-muted)]">
        {description}
      </p>
    </header>
  );
}

/** A sub-heading inside a section. */
function SubHeader({ title, description }: { title: string; description?: string }) {
  return (
    <div className="mb-3">
      <h2 className="text-[14px] font-semibold text-[var(--color-fg-strong)]">{title}</h2>
      {description && (
        <p className="mt-0.5 text-[12.5px] leading-relaxed text-[var(--color-muted)]">
          {description}
        </p>
      )}
    </div>
  );
}

function Toggle({
  checked,
  onChange,
  disabled,
  label,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  disabled?: boolean;
  label?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={cn(
        "relative inline-flex h-[20px] w-[34px] shrink-0 items-center rounded-full border transition-colors focus-ring disabled:opacity-50",
        checked
          ? "border-[var(--color-accent)] bg-[var(--color-accent)]"
          : "border-[var(--color-border)] bg-[var(--color-track)]",
      )}
    >
      <span
        className={cn(
          "inline-block h-[14px] w-[14px] transform rounded-full bg-white shadow-sm transition-transform",
          checked ? "translate-x-[16px]" : "translate-x-[2px]",
        )}
      />
    </button>
  );
}

/** A setting: its name and description on the left, its control on the right. */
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
    <div className="flex items-center justify-between gap-6 border-b border-[var(--color-hairline)] py-4 first:pt-0 last:border-0">
      <div className="min-w-0">
        <div className="text-[13px] font-medium text-[var(--color-fg)]">{title}</div>
        {description && (
          <div className="mt-0.5 text-[12.5px] leading-relaxed text-[var(--color-muted)]">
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
/** The notification and chat preferences and their defaults (as on iOS). */
const PREFERENCE_DEFAULTS: Record<string, boolean> = {
  notifyTaskComplete: true,
  notifyTaskFailed: true,
  notifyChatReplies: false,
  chatSendOnEnter: true,
  chatShowTimeline: true,
};

function formatJoined(iso: string | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  return d.toLocaleDateString(undefined, { year: "numeric", month: "long", day: "numeric" });
}

function ProfileSection() {
  const { user } = useAuth();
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
    <>
      <SectionHeader
        title="Profile"
        description="How you appear across cotask. Used in chat and on tasks you own."
      />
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
      <dl className="mt-8 grid max-w-md grid-cols-[96px_1fr] gap-y-2.5 border-t border-[var(--color-hairline)] pt-5 text-[13px]">
        <dt className="text-[var(--color-muted)]">Email</dt>
        <dd className="truncate text-[var(--color-fg)]">{user?.email ?? "—"}</dd>
        <dt className="text-[var(--color-muted)]">Joined</dt>
        <dd className="text-[var(--color-fg)]">{formatJoined(user?.createdAt)}</dd>
      </dl>
    </>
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
    <>
      <SectionHeader
        title="Appearance"
        description="Choose how cotask looks. System follows your operating system."
      />
      <SubHeader title="Theme" />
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
                  ? "border-[var(--color-accent)] bg-[color-mix(in_srgb,var(--color-accent)_8%,transparent)] text-[var(--color-fg-strong)]"
                  : "border-[var(--color-border)] text-[var(--color-muted)] hover:border-[var(--color-line-strong)] hover:bg-[var(--color-elevated)]/50",
              )}
            >
              <span className={active ? "text-[var(--color-accent)]" : ""}>{opt.icon}</span>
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
    </>
  );
}

function usePrefs() {
  const settings = useSettings();
  const update = useUpdateSettings();
  const prefs = settings.data?.preferences ?? {};
  function setPref(key: string, value: boolean) {
    update.mutate({ preferences: { ...prefs, [key]: value } });
  }
  return { prefs, setPref, ready: !!settings.data };
}

function NotificationsSection() {
  const { prefs, setPref, ready } = usePrefs();
  return (
    <>
      <SectionHeader
        title="Notifications"
        description="Control which events cotask surfaces to you. Saved instantly."
      />
      <SettingRow
        title="Task completed"
        description="Notify when an agent finishes a task you started."
        control={
          <Toggle
            label="Task completed"
            checked={prefBool(prefs, "notifyTaskComplete", true)}
            onChange={(v) => setPref("notifyTaskComplete", v)}
            disabled={!ready}
          />
        }
      />
      <SettingRow
        title="Task failed"
        description="Notify when a task ends in an error."
        control={
          <Toggle
            label="Task failed"
            checked={prefBool(prefs, "notifyTaskFailed", true)}
            onChange={(v) => setPref("notifyTaskFailed", v)}
            disabled={!ready}
          />
        }
      />
      <SettingRow
        title="Chat replies"
        description="Notify on new assistant replies in background sessions."
        control={
          <Toggle
            label="Chat replies"
            checked={prefBool(prefs, "notifyChatReplies", false)}
            onChange={(v) => setPref("notifyChatReplies", v)}
            disabled={!ready}
          />
        }
      />
    </>
  );
}

function ChatSection() {
  const { prefs, setPref, ready } = usePrefs();
  return (
    <>
      <SectionHeader
        title="Chat"
        description="Tune how the chat composer and conversation behave."
      />
      <SettingRow
        title="Send on Enter"
        description="Press Enter to send; Shift+Enter inserts a newline. When off, Enter inserts a newline and ⌘/Ctrl+Enter sends."
        control={
          <Toggle
            label="Send on Enter"
            checked={prefBool(prefs, "chatSendOnEnter", true)}
            onChange={(v) => setPref("chatSendOnEnter", v)}
            disabled={!ready}
          />
        }
      />
      <SettingRow
        title="Show live timeline"
        description="Stream the agent's thinking and tool calls while a task runs."
        control={
          <Toggle
            label="Show live timeline"
            checked={prefBool(prefs, "chatShowTimeline", true)}
            onChange={(v) => setPref("chatShowTimeline", v)}
            disabled={!ready}
          />
        }
      />
    </>
  );
}

function MembersSection() {
  return (
    <>
      <SectionHeader
        title="Members"
        description="The people of your team and their roles. Owners and admins change roles and remove members; only an owner makes or changes an owner."
      />
      <TeamMembers />
    </>
  );
}

function IntegrationsSection() {
  return (
    <>
      <SectionHeader
        title="Integrations"
        description="Connect cotask to GitHub and to your chat tools."
      />
      <div className="space-y-8">
        <section>
          <SubHeader
            title="GitHub"
            description="Install the GitHub App on your repositories. Their pull requests then show the live state and the checks on the tasks, and a merge ends the task."
          />
          <GitHubIntegration />
        </section>
        <section className="border-t border-[var(--color-hairline)] pt-6">
          <SubHeader
            title="Chat tools"
            description="Messages route to the selected agent."
          />
          <LarkIntegration />
        </section>
      </div>
    </>
  );
}

function DangerSection() {
  const settings = useSettings();
  const update = useUpdateSettings();
  const [confirming, setConfirming] = useState(false);

  function reset() {
    // The server merges preferences key by key, so each one is set back
    // to its default (an empty object would change nothing).
    update.mutate({ preferences: { ...PREFERENCE_DEFAULTS } });
    setConfirming(false);
  }

  return (
    <>
      <SectionHeader title="Danger zone" description="Irreversible or destructive actions." />
      <div className="rounded-[var(--radius-lg)] border border-[color-mix(in_srgb,var(--color-danger)_35%,transparent)] p-4">
        <div className="flex items-center justify-between gap-4">
          <div>
            <div className="text-[13px] font-medium text-[var(--color-fg)]">
              Reset preferences
            </div>
            <div className="mt-0.5 text-[12.5px] leading-relaxed text-[var(--color-muted)]">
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
    </>
  );
}

// ── Navigation ────────────────────────────────────────────────────────────────
function NavButton({
  item,
  selected,
  onClick,
}: {
  item: NavItem;
  selected: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-current={selected ? "page" : undefined}
      className={cn(
        "group flex shrink-0 items-center gap-2.5 whitespace-nowrap rounded-[var(--radius-md)] px-2.5 py-1.5 text-[13px] transition-colors focus-ring md:w-full",
        selected
          ? "bg-[var(--color-elevated)] font-medium text-[var(--color-fg-strong)]"
          : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)]/60 hover:text-[var(--color-fg)]",
      )}
    >
      <span
        className={cn(
          "flex h-4 w-4 items-center justify-center",
          selected
            ? "text-[var(--color-fg)]"
            : "text-[var(--color-faint)] group-hover:text-[var(--color-muted)]",
        )}
      >
        {item.icon}
      </span>
      <span className="flex-1 text-left">{item.label}</span>
      {item.id === "agents" && (
        <ArrowUpRight size={13} className="hidden text-[var(--color-faint)] md:block" />
      )}
    </button>
  );
}

// ── The dialog ────────────────────────────────────────────────────────────────

/** The state of the location that opened the dialog: the page behind it. */
export interface SettingsLocationState {
  background?: Location;
}

export function SettingsModal() {
  const [params, setParams] = useSearchParams();
  const location = useLocation();
  const navigate = useNavigate();
  const path = useTeamPath();
  const scroller = useRef<HTMLDivElement>(null);

  const tab = params.get("tab");
  const active: SectionId = isSection(tab) ? tab : DEFAULT_SECTION;
  const background = (location.state as SettingsLocationState | null)?.background;

  // Each section starts at its top.
  useEffect(() => {
    scroller.current?.scrollTo({ top: 0 });
  }, [active]);

  function close() {
    if (background) navigate(-1);
    else navigate(path(), { replace: true });
  }

  function open(id: NavItem["id"]) {
    if (id === "agents") {
      navigate(path("/agents"), { replace: true });
      return;
    }
    setParams(id === DEFAULT_SECTION ? {} : { tab: id }, {
      replace: true,
      state: location.state,
    });
  }

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key !== "Escape") return;
      // A field keeps its own Escape.
      if ((e.target as HTMLElement)?.closest?.("input,textarea,select")) return;
      close();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  return (
    <div className="fixed inset-0 z-50 flex items-start justify-center p-2 pt-3 sm:p-4 sm:pt-[7vh]">
      <div
        className="fixed inset-0 animate-fade bg-black/55 backdrop-blur-[3px]"
        onClick={close}
        aria-hidden
      />
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Settings"
        className="panel-raised relative flex h-[min(720px,calc(100dvh-1.5rem))] w-full max-w-[940px] animate-scale-in flex-col overflow-hidden rounded-[var(--radius-xl)] border border-[var(--color-border)] shadow-[var(--shadow-lg)] md:h-[min(680px,86vh)] md:flex-row"
      >
        <nav
          aria-label="Settings sections"
          className="flex shrink-0 gap-1 overflow-x-auto border-b border-[var(--color-border)] bg-[var(--color-surface)] px-2 py-2 md:w-[220px] md:flex-col md:gap-0 md:overflow-y-auto md:border-b-0 md:border-r md:px-3 md:py-4"
        >
          <div className="hidden px-2.5 pb-3 text-[14px] font-semibold tracking-tight text-[var(--color-fg-strong)] md:block">
            Settings
          </div>
          {NAV.map((group) => (
            <div key={group.title} className="flex gap-1 md:mb-4 md:flex-col md:gap-0.5">
              <div className="hidden px-2.5 pb-1 text-[11px] font-medium uppercase tracking-wider text-[var(--color-faint)] md:block">
                {group.title}
              </div>
              {group.items.map((item) => (
                <NavButton
                  key={item.id}
                  item={item}
                  selected={active === item.id}
                  onClick={() => open(item.id)}
                />
              ))}
            </div>
          ))}
        </nav>

        <div ref={scroller} className="relative min-h-0 min-w-0 flex-1 overflow-y-auto">
          <button
            type="button"
            onClick={close}
            aria-label="Close"
            className="absolute right-3 top-3 z-10 rounded-[var(--radius-sm)] p-1.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
          >
            <X size={16} />
          </button>
          <div key={active} className="max-w-[640px] animate-fade px-5 pb-10 pt-6 md:px-10 md:pt-8">
            {active === "profile" && <ProfileSection />}
            {active === "appearance" && <AppearanceSection />}
            {active === "notifications" && <NotificationsSection />}
            {active === "chat" && <ChatSection />}
            {active === "members" && <MembersSection />}
            {active === "integrations" && <IntegrationsSection />}
            {active === "danger" && <DangerSection />}
          </div>
        </div>
      </div>
    </div>
  );
}
