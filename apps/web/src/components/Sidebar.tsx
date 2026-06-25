import {
  Inbox,
  Layers,
  Plus,
  Tag,
  LogOut,
  ChevronDown,
  Sun,
  Moon,
} from "lucide-react";
import { useProjects } from "@/hooks/queries";
import { useFilterStore, type Scope } from "@/store/useFilterStore";
import { useUIStore } from "@/store/useUIStore";
import { useAuth } from "@/auth/AuthContext";
import { useTheme } from "@/hooks/useTheme";
import { Avatar } from "./Avatar";
import { Logo } from "./Logo";
import { cn } from "@/lib/cn";

function scopeEquals(a: Scope, b: Scope): boolean {
  if (a.kind !== b.kind) return false;
  if (a.kind === "project" && b.kind === "project") return a.id === b.id;
  return true;
}

function NavItem({
  icon,
  label,
  active,
  onClick,
}: {
  icon: React.ReactNode;
  label: string;
  active: boolean;
  onClick: () => void;
}) {
  return (
    <button
      onClick={onClick}
      className={cn(
        "group relative flex w-full items-center gap-2.5 rounded-[var(--radius-md)] px-2.5 py-1.5 text-[13px] transition-colors focus-ring",
        active
          ? "bg-[var(--color-elevated)] font-medium text-[var(--color-fg-strong)]"
          : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)]/60 hover:text-[var(--color-fg)]",
      )}
    >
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
    </button>
  );
}

export function Sidebar() {
  const projects = useProjects();
  const scope = useFilterStore((s) => s.scope);
  const setScope = useFilterStore((s) => s.setScope);
  const openProjectModal = useUIStore((s) => s.openProjectModal);
  const openLabelModal = useUIStore((s) => s.openLabelModal);
  const { user, logout } = useAuth();
  const { theme, toggle: toggleTheme } = useTheme();

  const activeProjects = (projects.data ?? []).filter(
    (p) => p.status === "active",
  );

  return (
    <aside className="relative flex h-full w-60 shrink-0 flex-col border-r border-[var(--color-border)] bg-[var(--color-surface)]">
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

      <div className="relative flex-1 overflow-y-auto px-2.5 pb-2">
        <nav className="space-y-0.5">
          <NavItem
            icon={<Layers size={15} />}
            label="All Issues"
            active={scopeEquals(scope, { kind: "all" })}
            onClick={() => setScope({ kind: "all" })}
          />
          <NavItem
            icon={<Inbox size={15} />}
            label="Inbox"
            active={scopeEquals(scope, { kind: "noProject" })}
            onClick={() => setScope({ kind: "noProject" })}
          />
        </nav>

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
                const active = scopeEquals(scope, { kind: "project", id: p.id });
                return (
                  <button
                    key={p.id}
                    onClick={() => setScope({ kind: "project", id: p.id })}
                    className={cn(
                      "group relative flex w-full items-center gap-2.5 rounded-[var(--radius-md)] px-2.5 py-1.5 text-[13px] transition-colors focus-ring",
                      active
                        ? "bg-[var(--color-elevated)] font-medium text-[var(--color-fg-strong)]"
                        : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)]/60 hover:text-[var(--color-fg)]",
                    )}
                  >
                    {active && (
                      <span className="absolute left-0 top-1/2 h-4 w-[2.5px] -translate-y-1/2 rounded-r-full bg-[var(--color-accent)]" />
                    )}
                    <span
                      className="h-2.5 w-2.5 shrink-0 rounded-[3px]"
                      style={{
                        backgroundColor: p.color || "#8b8178",
                        boxShadow: `0 0 6px ${(p.color || "#8b8178") + "66"}`,
                      }}
                    />
                    <span className="flex-1 truncate text-left">{p.name}</span>
                    <span className="font-mono text-[10px] text-[var(--color-faint)]">
                      {p.key}
                    </span>
                  </button>
                );
              })
            )}
          </div>
        </div>

        {/* Labels affordance */}
        <div className="mt-6">
          <NavItem
            icon={<Tag size={15} />}
            label="Labels"
            active={false}
            onClick={openLabelModal}
          />
        </div>
      </div>

      {/* User footer */}
      {user && (
        <div className="relative flex items-center gap-2.5 border-t border-[var(--color-hairline)] px-3 py-3">
          <Avatar id={user.id} name={user.name} size={24} />
          <div className="min-w-0 flex-1">
            <div className="truncate text-[13px] font-medium text-[var(--color-fg)]">
              {user.name}
            </div>
            <div className="truncate text-[11px] text-[var(--color-faint)]">
              {user.email}
            </div>
          </div>
          <button
            onClick={toggleTheme}
            className="rounded-[var(--radius-sm)] p-1.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
            aria-label={theme === "dark" ? "Switch to light theme" : "Switch to dark theme"}
            title={theme === "dark" ? "Light theme" : "Dark theme"}
          >
            {theme === "dark" ? <Sun size={15} /> : <Moon size={15} />}
          </button>
          <button
            onClick={logout}
            className="rounded-[var(--radius-sm)] p-1.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
            aria-label="Sign out"
            title="Sign out"
          >
            <LogOut size={15} />
          </button>
        </div>
      )}
    </aside>
  );
}
