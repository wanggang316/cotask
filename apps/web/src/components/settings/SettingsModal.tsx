import { useEffect, useRef, useState, type ReactNode } from "react";
import { useLocation, useNavigate, useSearchParams, type Location } from "react-router-dom";
import {
  Bell,
  Bot,
  Check,
  ChevronLeft,
  ChevronRight,
  MessageSquare,
  Monitor,
  Moon,
  Palette,
  Plug,
  RotateCcw,
  Sun,
  User as UserIcon,
  Users,
  X,
} from "lucide-react";
import type { Theme } from "@cotask/core";
import { useAuth } from "@/auth/AuthContext";
import { useSettings, useUpdateSettings } from "@/hooks/queries";
import { useTheme } from "@/hooks/useTheme";
import { Avatar } from "@/components/Avatar";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input, Textarea } from "@/components/ui/Field";
import { GitHubIntegration } from "@/components/settings/GitHubIntegration";
import { LarkIntegration } from "@/components/settings/LarkIntegration";
import { TeamMembers } from "@/components/settings/TeamMembers";
import { cn } from "@/lib/cn";
import { useTeamPath } from "@/team/TeamScope";

/**
 * Settings, as a dialog over the page that opened it. Its first view is a
 * grouped list like the settings of iOS: a coloured icon on the left of each
 * row, a chevron on the right. A row opens its section in the same dialog,
 * with a back button. The section is in the URL (/settings?tab=<id>), so a
 * link still opens it.
 */

type SectionId =
  | "profile"
  | "members"
  | "appearance"
  | "notifications"
  | "chat"
  | "integrations"
  | "danger";

/** A row of the list: a section of the dialog, or a page of the app. */
interface Row {
  id: SectionId | "agents";
  label: string;
  icon: ReactNode;
  /** The fill of the icon tile. */
  tint: string;
}

const GROUPS: Row[][] = [
  [
    { id: "profile", label: "Profile", icon: <UserIcon size={15} strokeWidth={2.2} />, tint: "#3b82f6" },
    { id: "members", label: "Members", icon: <Users size={15} strokeWidth={2.2} />, tint: "#22c55e" },
  ],
  [
    { id: "appearance", label: "Appearance", icon: <Palette size={15} strokeWidth={2.2} />, tint: "#a855f7" },
    { id: "notifications", label: "Notifications", icon: <Bell size={15} strokeWidth={2.2} />, tint: "#ef4444" },
    { id: "chat", label: "Chat", icon: <MessageSquare size={15} strokeWidth={2.2} />, tint: "#14b8a6" },
  ],
  [
    { id: "agents", label: "Agents", icon: <Bot size={15} strokeWidth={2.2} />, tint: "#6366f1" },
    { id: "integrations", label: "Integrations", icon: <Plug size={15} strokeWidth={2.2} />, tint: "#f59e0b" },
  ],
  [
    { id: "danger", label: "Reset preferences", icon: <RotateCcw size={15} strokeWidth={2.2} />, tint: "#8e8e93" },
  ],
];

const SECTIONS: SectionId[] = [
  "profile",
  "members",
  "appearance",
  "notifications",
  "chat",
  "integrations",
  "danger",
];

const TITLES: Record<SectionId, string> = {
  profile: "Profile",
  members: "Members",
  appearance: "Appearance",
  notifications: "Notifications",
  chat: "Chat",
  integrations: "Integrations",
  danger: "Reset preferences",
};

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

// ── Grouped list parts ────────────────────────────────────────────────────────

/** The coloured, rounded square of an icon, as in the settings of iOS. */
function IconTile({ tint, children }: { tint: string; children: ReactNode }) {
  return (
    <span
      className="flex h-[28px] w-[28px] shrink-0 items-center justify-center rounded-[7px] text-white"
      style={{ backgroundColor: tint }}
    >
      {children}
    </span>
  );
}

/** A group of rows on one rounded card. Rows draw their own inset hairlines. */
function Group({
  header,
  footer,
  children,
  className,
}: {
  header?: string;
  footer?: ReactNode;
  children: ReactNode;
  className?: string;
}) {
  return (
    <section className={className}>
      {header && (
        <h3 className="mb-1.5 px-4 text-[12px] font-medium uppercase tracking-wide text-[var(--color-muted)]">
          {header}
        </h3>
      )}
      <div className="overflow-hidden rounded-[12px] bg-[var(--color-grouped-row)]">
        {children}
      </div>
      {footer && (
        <div className="mt-1.5 px-4 text-[12px] leading-relaxed text-[var(--color-muted)]">
          {footer}
        </div>
      )}
    </section>
  );
}

/** A row of the first view: icon tile, label, an optional value, chevron. */
function NavRow({
  row,
  value,
  onClick,
}: {
  row: Row;
  value?: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="group/row flex w-full items-center gap-3 pl-3.5 text-left transition-colors hover:bg-[var(--color-elevated)] focus-ring"
    >
      <IconTile tint={row.tint}>{row.icon}</IconTile>
      <span className="flex min-h-[46px] min-w-0 flex-1 items-center gap-2 border-b border-[var(--color-border)] pr-3 group-last/row:border-0">
        <span className="flex-1 truncate text-[14px] text-[var(--color-fg)]">
          {row.label}
        </span>
        {value && (
          <span className="shrink-0 text-[13px] text-[var(--color-muted)]">{value}</span>
        )}
        <ChevronRight size={16} className="shrink-0 text-[var(--color-faint)]" />
      </span>
    </button>
  );
}

/** A row with a title, an optional description and a control on the right. */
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
    <div className="ml-4 flex items-center justify-between gap-4 border-b border-[var(--color-border)] py-3 pr-4 last:border-0">
      <div className="min-w-0">
        <div className="text-[14px] text-[var(--color-fg)]">{title}</div>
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
        "relative inline-flex h-[24px] w-[42px] shrink-0 items-center rounded-full transition-colors focus-ring disabled:opacity-50",
        checked ? "bg-[var(--color-status-done)]" : "bg-[var(--color-track)]",
      )}
    >
      <span
        className={cn(
          "inline-block h-[20px] w-[20px] transform rounded-full bg-white shadow-sm transition-transform",
          checked ? "translate-x-[20px]" : "translate-x-[2px]",
        )}
      />
    </button>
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

/** A plain block on a card, for forms and the integrations. */
function Card({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <div className={cn("rounded-[12px] bg-[var(--color-grouped-row)] p-4", className)}>
      {children}
    </div>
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
    <Group footer="How you appear across cotask. Used in chat and on tasks you own.">
      <div className="space-y-4 p-4">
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
    </Group>
  );
}

const THEME_OPTIONS: { value: Theme; label: string; icon: ReactNode }[] = [
  { value: "light", label: "Light", icon: <Sun size={18} /> },
  { value: "dark", label: "Dark", icon: <Moon size={18} /> },
  { value: "system", label: "System", icon: <Monitor size={18} /> },
];

function AppearanceSection() {
  const { theme, setTheme } = useTheme();

  return (
    <Group footer="Choose how cotask looks. System follows your operating system.">
      <div className="grid grid-cols-3 gap-3 p-3">
        {THEME_OPTIONS.map((opt) => {
          const active = theme === opt.value;
          return (
            <button
              key={opt.value}
              onClick={() => setTheme(opt.value)}
              className={cn(
                "flex flex-col items-center gap-2 rounded-[10px] border px-3 py-4 transition-colors focus-ring",
                active
                  ? "border-[var(--color-accent)] bg-[color-mix(in_srgb,var(--color-accent)_10%,transparent)] text-[var(--color-fg-strong)]"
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
    </Group>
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
    <Group footer="Control which events cotask surfaces to you. Saved instantly.">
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
    </Group>
  );
}

function ChatSection() {
  const { prefs, setPref, ready } = usePrefs();
  return (
    <Group footer="Tune how the chat composer and conversation behave.">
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
    </Group>
  );
}

function MembersSection() {
  return (
    <div className="space-y-2">
      <Card>
        <TeamMembers />
      </Card>
      <p className="px-4 text-[12px] leading-relaxed text-[var(--color-muted)]">
        Owners and admins change roles and remove members; only an owner makes
        or changes an owner.
      </p>
    </div>
  );
}

function IntegrationsSection() {
  return (
    <div className="space-y-6">
      <section>
        <h3 className="mb-1.5 px-4 text-[12px] font-medium uppercase tracking-wide text-[var(--color-muted)]">
          GitHub
        </h3>
        <Card>
          <GitHubIntegration />
        </Card>
        <p className="mt-1.5 px-4 text-[12px] leading-relaxed text-[var(--color-muted)]">
          Install the GitHub App on your repositories. Their pull requests then
          show the live state and the checks on the tasks, and a merge ends the
          task.
        </p>
      </section>
      <section>
        <h3 className="mb-1.5 px-4 text-[12px] font-medium uppercase tracking-wide text-[var(--color-muted)]">
          Chat tools
        </h3>
        <Card>
          <LarkIntegration />
        </Card>
        <p className="mt-1.5 px-4 text-[12px] leading-relaxed text-[var(--color-muted)]">
          Connect cotask to your chat tools. Messages route to the selected agent.
        </p>
      </section>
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
    <Group footer="Clears notification and chat preferences back to defaults. Your profile and theme are kept.">
      {confirming ? (
        <div className="flex items-center justify-between gap-3 px-4 py-3">
          <span className="text-[14px] text-[var(--color-fg)]">Reset all preferences?</span>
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
        </div>
      ) : (
        <button
          type="button"
          onClick={() => setConfirming(true)}
          disabled={!settings.data}
          className="flex min-h-[46px] w-full items-center justify-center text-[14px] text-[var(--color-danger)] transition-colors hover:bg-[var(--color-elevated)] focus-ring disabled:opacity-50"
        >
          Reset preferences
        </button>
      )}
    </Group>
  );
}

// ── The first view ────────────────────────────────────────────────────────────
function Overview({
  onOpen,
}: {
  onOpen: (id: Row["id"]) => void;
}) {
  const { user } = useAuth();
  const { theme } = useTheme();
  const themeLabel = THEME_OPTIONS.find((o) => o.value === theme)?.label;

  return (
    <div className="space-y-6">
      {user && (
        <div className="flex flex-col items-center pt-2 text-center">
          <Avatar id={user.id} name={user.name} src={user.avatarUrl} size={72} />
          <div className="mt-3 font-display text-[20px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
            {user.name}
          </div>
          <div className="mt-0.5 text-[13px] text-[var(--color-muted)]">{user.email}</div>
        </div>
      )}
      {GROUPS.map((group, i) => (
        <Group key={i}>
          {group.map((row) => (
            <NavRow
              key={row.id}
              row={row}
              value={row.id === "appearance" ? themeLabel : undefined}
              onClick={() => onOpen(row.id)}
            />
          ))}
        </Group>
      ))}
    </div>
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
  const active: SectionId | null = isSection(tab) ? tab : null;
  const background = (location.state as SettingsLocationState | null)?.background;

  // Each view starts at its top.
  useEffect(() => {
    scroller.current?.scrollTo({ top: 0 });
  }, [active]);

  function close() {
    if (background) navigate(-1);
    else navigate(path(), { replace: true });
  }

  function show(id: SectionId | null) {
    setParams(id ? { tab: id } : {}, { replace: true, state: location.state });
  }

  function open(id: Row["id"]) {
    if (id === "agents") {
      navigate(path("/agents"), { replace: true });
      return;
    }
    show(id);
  }

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if (e.key !== "Escape") return;
      // A field of a section keeps its own Escape.
      if (active && (e.target as HTMLElement)?.closest?.("input,textarea,select")) return;
      if (active) show(null);
      else close();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  return (
    <div className="fixed inset-0 z-50 flex items-start justify-center p-2 pt-3 sm:p-4 sm:pt-[8vh]">
      <div
        className="fixed inset-0 animate-fade bg-black/55 backdrop-blur-[3px]"
        onClick={close}
        aria-hidden
      />
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Settings"
        className="relative flex h-[min(720px,calc(100dvh-1.5rem))] w-full max-w-[600px] animate-scale-in flex-col overflow-hidden rounded-[var(--radius-2xl)] border border-[var(--color-border)] bg-[var(--color-grouped-bg)] shadow-[var(--shadow-lg)] sm:h-[min(720px,84vh)]"
      >
        <header className="relative flex h-[52px] shrink-0 items-center justify-center px-3">
          {active && (
            <button
              type="button"
              onClick={() => show(null)}
              className="absolute left-2 flex items-center gap-0.5 rounded-[var(--radius-md)] px-1.5 py-1 text-[14px] text-[var(--color-fg)] transition-colors hover:bg-[var(--color-elevated)] focus-ring"
            >
              <ChevronLeft size={18} />
              Settings
            </button>
          )}
          <h2 className="text-[15px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
            {active ? TITLES[active] : "Settings"}
          </h2>
          <button
            type="button"
            onClick={close}
            aria-label="Close"
            className="absolute right-3 flex h-7 w-7 items-center justify-center rounded-full bg-[var(--color-grouped-row)] text-[var(--color-muted)] transition-colors hover:text-[var(--color-fg)] focus-ring"
          >
            <X size={15} />
          </button>
        </header>

        <div ref={scroller} className="min-h-0 flex-1 overflow-y-auto px-4 pb-8 pt-2 sm:px-6">
          <div key={active ?? "overview"} className="animate-fade">
            {active === null && <Overview onOpen={open} />}
            {active === "profile" && <ProfileSection />}
            {active === "members" && <MembersSection />}
            {active === "appearance" && <AppearanceSection />}
            {active === "notifications" && <NotificationsSection />}
            {active === "chat" && <ChatSection />}
            {active === "integrations" && <IntegrationsSection />}
            {active === "danger" && <DangerSection />}
          </div>
        </div>
      </div>
    </div>
  );
}
