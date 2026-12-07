import {
  Inbox,
  CircleDashed,
  Layers,
  Plus,
  LogOut,
  ChevronDown,
  Sun,
  Moon,
  MessageSquare,
  Settings,
  CalendarClock,
} from "lucide-react";
import { useEffect, type CSSProperties, type ReactNode } from "react";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { useProjects } from "@/hooks/queries";
import { useFilterStore, type Scope } from "@/store/useFilterStore";
import { useUIStore } from "@/store/useUIStore";
import { useAuth } from "@/auth/AuthContext";
import { useTheme } from "@/hooks/useTheme";
import { useResizableWidth } from "@/hooks/useResizableWidth";
import { useWindowWidth } from "@/hooks/useElementWidth";
import { NAV_WIDTH, navLimits } from "@/lib/panelWidths";
import { Avatar } from "./Avatar";
import { Dropdown, DropdownItem } from "./ui/Dropdown";
import { Logo } from "./Logo";
import { ResizeHandle } from "./ui/ResizeHandle";
import { cn } from "@/lib/cn";
import { useTeam, useTeamPath } from "@/team/TeamScope";
import { TeamSwitcher } from "./TeamSwitcher";
import { ProjectTile } from "@/components/ProjectIcon";
import { formatRelative } from "@/lib/format";
import { useInboxCount } from "@/hooks/inboxQueries";
import { useProjectsStream } from "@/hooks/botQueries";
import { BotStatusDot, botStatusLabel } from "./BotStatusDot";

function scopeEquals(a: Scope, b: Scope): boolean {
  if (a.kind !== b.kind) return false;
  if (a.kind === "project" && b.kind === "project") return a.id === b.id;
  return true;
}

function navItemClass(active: boolean): string {
  return cn(
    "group relative flex w-full items-center gap-2.5 rounded-[var(--radius-md)] px-2.5 py-1.5 text-[13px] transition-colors focus-ring",
    active
      ? "bg-[var(--color-elevated)] font-medium text-[var(--color-fg-strong)]"
      : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)]/60 hover:text-[var(--color-fg)]",
  );
}

function NavItemInner({
  icon,
  label,
  active,
}: {
  icon: ReactNode;
  label: ReactNode;
  active: boolean;
}) {
  return (
    <>
      {active && (
        <span className="absolute left-0 top-1/2 h-4 w-[2.5px] -translate-y-1/2 rounded-r-full bg-[var(--color-accent)]" />
      )}
      <span
        className={cn(
          "flex h-4 w-4 items-center justify-center transition-colors",
          active
            ? "text-[var(--color-fg-strong)]"
            : "text-[var(--color-faint)] group-hover:text-[var(--color-muted)]",
        )}
      >
        {icon}
      </span>
      <span className="truncate">{label}</span>
    </>
  );
}

function NavItem({
  icon,
  label,
  active,
  onClick,
}: {
  icon: ReactNode;
  label: string;
  active: boolean;
  onClick: () => void;
}) {
  return (
    <button onClick={onClick} className={navItemClass(active)}>
      <NavItemInner icon={icon} label={label} active={active} />
    </button>
  );
}

function RouteNavItem({
  to,
  icon,
  label,
}: {
  to: string;
  icon: ReactNode;
  label: string;
}) {
  return (
    <NavLink to={to} className={({ isActive }) => navItemClass(isActive)}>
      {({ isActive }) => <NavItemInner icon={icon} label={label} active={isActive} />}
    </NavLink>
  );
}

/** The inbox, with the count of its unread rows. */
function InboxNavItem({ to }: { to: string }) {
  const count = useInboxCount().data?.unread ?? 0;
  return (
    <NavLink to={to} className={({ isActive }) => navItemClass(isActive)}>
      {({ isActive }) => (
        <>
          <NavItemInner icon={<Inbox size={15} />} label="Inbox" active={isActive} />
          {count > 0 && (
            <span className="ml-auto rounded-full bg-[var(--color-accent)] px-1.5 text-[10.5px] font-semibold leading-[16px] tabular-nums text-white">
              {count > 99 ? "99+" : count}
            </span>
          )}
        </>
      )}
    </NavLink>
  );
}

export function Sidebar() {
  const projects = useProjects();
  useProjectsStream(useTeam().id);
  const scope = useFilterStore((s) => s.scope);
  const setScope = useFilterStore((s) => s.setScope);
  const openProjectModal = useUIStore((s) => s.openProjectModal);
  const { user, logout } = useAuth();
  const { resolved, toggle: toggleTheme } = useTheme();
  const navigate = useNavigate();
  const location = useLocation();
  const path = useTeamPath();

  const navOpen = useUIStore((s) => s.navOpen);
  const closeNav = useUIStore((s) => s.closeNav);
  const windowWidth = useWindowWidth();
  const resizable = useResizableWidth({
    storageKey: "cotask.width.sidebar",
    initial: NAV_WIDTH.initial,
    ...navLimits(windowWidth),
  });

  // The drawer of a small screen closes when the page changes.
  useEffect(() => {
    closeNav();
  }, [location.pathname, location.search, closeNav]);

  const onIssues = location.pathname === path();
  const activeProjects = (projects.data ?? []).filter(
    (p) => p.status === "active",
  );

  function goScope(next: Scope) {
    setScope(next);
    closeNav();
    if (!onIssues) navigate(path());
  }

  return (
    <aside
      aria-label="Navigation"
      className={cn(
        "fixed inset-y-0 left-0 z-50 flex h-full w-[280px] max-w-[85vw] shrink-0 flex-col border-r border-[var(--color-border)] bg-[var(--color-surface)] transition-[transform,visibility] duration-200 ease-out md:visible md:relative md:z-auto md:w-[var(--sidebar-w)] md:max-w-none md:translate-x-0 md:transition-none",
        // A closed drawer is not visible, so that it is also out of the
        // keyboard order and of the accessibility tree.
        navOpen ? "translate-x-0 shadow-[var(--shadow-lg)] md:shadow-none" : "invisible -translate-x-full",
      )}
      style={{ "--sidebar-w": `${resizable.width}px` } as CSSProperties}
    >
      <ResizeHandle label="Resize the navigation" edge="right" resizable={resizable} />
      {/* warm glow bleeding from the top-left behind the wordmark */}
      <div
        aria-hidden
        className="pointer-events-none absolute inset-x-0 top-0 h-40"
        style={{
          background:
            "radial-gradient(220px 140px at 28% 0%, color-mix(in srgb, var(--color-warm) 14%, transparent), transparent 70%)",
        }}
      />

      {/* Wordmark */}
      <div className="relative flex items-center px-4 py-4">
        <Logo size={22} glow />
      </div>

      <TeamSwitcher />

      <div className="relative flex-1 overflow-y-auto px-2.5 pb-2">
        <nav className="space-y-0.5">
          <InboxNavItem to={path("/inbox")} />
          <NavItem
            icon={<Layers size={15} />}
            label="All Issues"
            active={onIssues && scopeEquals(scope, { kind: "all" })}
            onClick={() => goScope({ kind: "all" })}
          />
          <NavItem
            icon={<CircleDashed size={15} />}
            label="No project"
            active={onIssues && scopeEquals(scope, { kind: "noProject" })}
            onClick={() => goScope({ kind: "noProject" })}
          />
        </nav>

        {/* Workspace — schedules & chat. Agents, Skills and Labels are in Settings. */}
        <div className="mt-6">
          <div className="px-2 py-1 text-[10.5px] font-semibold uppercase tracking-[0.07em] text-[var(--color-faint)]">
            Workspace
          </div>
          <nav className="mt-0.5 space-y-0.5">
            <RouteNavItem to={path("/schedules")} icon={<CalendarClock size={15} />} label="Schedules" />
            <RouteNavItem
              to={path("/chat")}
              icon={<MessageSquare size={15} />}
              label="Chat"
            />
          </nav>
        </div>

        {/* Projects section */}
        <div className="mt-6">
          <div className="flex items-center justify-between px-2 py-1">
            <div className="flex items-center gap-1 text-[10.5px] font-semibold uppercase tracking-[0.07em] text-[var(--color-faint)]">
              <ChevronDown size={12} />
              Projects
            </div>
            <button
              onClick={openProjectModal}
              className="rounded-[var(--radius-sm)] p-0.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
              aria-label="New project"
            >
              <Plus size={14} />
            </button>
          </div>
          <div className="mt-0.5 space-y-0.5">
            {activeProjects.length === 0 ? (
              <button
                onClick={openProjectModal}
                className="flex w-full items-center gap-2 rounded-[var(--radius-md)] px-2.5 py-1.5 text-[13px] text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)]/60 hover:text-[var(--color-fg)] focus-ring"
              >
                <Plus size={14} /> New project
              </button>
            ) : (
              activeProjects.map((p) => {
                // A project opens its page: the channel of its bot, and its
                // issues and schedules beside it.
                const botPath = path(`/projects/${p.id}/bot`);
                const active =
                  location.pathname === botPath ||
                  location.pathname === path(`/projects/${p.id}`) ||
                  (onIssues && scopeEquals(scope, { kind: "project", id: p.id }));
                return (
                  <button
                    key={p.id}
                    onClick={() => {
                      closeNav();
                      navigate(botPath);
                    }}
                    className={cn(
                      "group relative flex w-full items-center gap-2.5 rounded-[var(--radius-md)] px-2 py-1.5 text-[13px] transition-colors focus-ring",
                      active
                        ? "bg-[var(--color-elevated)] font-medium text-[var(--color-fg-strong)]"
                        : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)]/60 hover:text-[var(--color-fg)]",
                    )}
                  >
                    <span className="relative shrink-0">
                      <ProjectTile project={p} size={24} />
                      {p.botStatus && (
                        <BotStatusDot status={p.botStatus} className="absolute -bottom-0.5 -right-0.5" />
                      )}
                    </span>
                    <span className="flex-1 truncate text-left">
                      {p.name}
                      {p.botStatus && <span className="sr-only">, {botStatusLabel(p.botStatus)}</span>}
                    </span>
                    <span className="shrink-0 text-[10.5px] tabular-nums text-[var(--color-faint)]">
                      {formatRelative(p.lastActivityAt ?? p.updatedAt)}
                    </span>
                  </button>
                );
              })
            )}
          </div>
        </div>

      </div>

      {/* User footer */}
      {user && (
        <Dropdown
          side="top"
          role="menu"
          className="border-t border-[var(--color-hairline)] px-2 py-2"
          contentClassName="inset-x-2 min-w-0"
          trigger={(open) => (
            <button
              type="button"
              aria-label="Account menu"
              aria-haspopup="menu"
              aria-expanded={open}
              className={cn(
                "flex w-full items-center gap-2.5 rounded-[var(--radius-md)] px-1.5 py-1.5 text-left transition-colors focus-ring",
                open
                  ? "bg-[var(--color-elevated)]"
                  : "hover:bg-[var(--color-elevated)]/60",
              )}
            >
              <Avatar id={user.id} name={user.name} src={user.avatarUrl} size={24} />
              <div className="min-w-0 flex-1">
                <div className="truncate text-[13px] font-medium text-[var(--color-fg)]">
                  {user.name}
                </div>
                <div className="truncate text-[11px] text-[var(--color-faint)]">
                  {user.email}
                </div>
              </div>
            </button>
          )}
        >
          {(close) => (
            <>
              <DropdownItem
                role="menuitem"
                onClick={() => {
                  close();
                  navigate(path("/settings"), { state: { background: location } });
                }}
              >
                <span className="flex items-center gap-2">
                  <Settings size={14} className="text-[var(--color-faint)]" />
                  Settings
                </span>
              </DropdownItem>
              <DropdownItem
                role="menuitem"
                onClick={() => {
                  close();
                  toggleTheme();
                }}
              >
                <span className="flex items-center gap-2">
                  {resolved === "dark" ? (
                    <Sun size={14} className="text-[var(--color-faint)]" />
                  ) : (
                    <Moon size={14} className="text-[var(--color-faint)]" />
                  )}
                  {resolved === "dark" ? "Light theme" : "Dark theme"}
                </span>
              </DropdownItem>
              <DropdownItem
                role="menuitem"
                onClick={() => {
                  close();
                  logout();
                }}
              >
                <span className="flex items-center gap-2">
                  <LogOut size={14} className="text-[var(--color-faint)]" />
                  Sign out
                </span>
              </DropdownItem>
            </>
          )}
        </Dropdown>
      )}
    </aside>
  );
}
