import {
  Inbox,
  Layers,
  Plus,
  Tag,
  LogOut,
  ChevronDown,
} from "lucide-react";
import { useProjects } from "@/hooks/queries";
import { useFilterStore, type Scope } from "@/store/useFilterStore";
import { useUIStore } from "@/store/useUIStore";
import { useAuth } from "@/auth/AuthContext";
import { Avatar } from "./Avatar";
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
        "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-[13px] transition-colors focus-ring",
        active
          ? "bg-[var(--color-elevated)] text-[var(--color-fg-strong)]"
          : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)]",
      )}
    >
      <span className="flex h-4 w-4 items-center justify-center text-[var(--color-faint)]">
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

  const activeProjects = (projects.data ?? []).filter((p) => p.status === "active");

  return (
    <aside className="flex h-full w-60 shrink-0 flex-col border-r border-[var(--color-border)] bg-[var(--color-surface)]">
      {/* Wordmark */}
      <div className="flex items-center gap-2 px-4 py-3.5">
        <div className="flex h-6 w-6 items-center justify-center rounded-md border border-[var(--color-accent)]">
          <span className="text-[13px] font-bold text-[var(--color-accent)]">c</span>
        </div>
        <span className="text-[15px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
          cotask
        </span>
      </div>

      <div className="flex-1 overflow-y-auto px-2.5 pb-2">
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
        <div className="mt-5">
          <div className="flex items-center justify-between px-2 py-1">
            <div className="flex items-center gap-1 text-[11px] font-medium uppercase tracking-wide text-[var(--color-faint)]">
              <ChevronDown size={12} />
              Projects
            </div>
            <button
              onClick={openProjectModal}
              className="rounded p-0.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
              aria-label="New project"
            >
              <Plus size={14} />
            </button>
          </div>
          <div className="mt-0.5 space-y-0.5">
            {activeProjects.length === 0 ? (
              <button
                onClick={openProjectModal}
                className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-[13px] text-[var(--color-faint)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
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
                      "group flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-[13px] transition-colors focus-ring",
                      active
                        ? "bg-[var(--color-elevated)] text-[var(--color-fg-strong)]"
                        : "text-[var(--color-muted)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)]",
                    )}
                  >
                    <span
                      className="h-2.5 w-2.5 shrink-0 rounded-full"
                      style={{ backgroundColor: p.color || "#8a8f98" }}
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
        <div className="mt-5">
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
        <div className="flex items-center gap-2 border-t border-[var(--color-border)] px-3 py-2.5">
          <Avatar id={user.id} name={user.name} size={22} />
          <div className="min-w-0 flex-1">
            <div className="truncate text-[13px] font-medium text-[var(--color-fg)]">
              {user.name}
            </div>
            <div className="truncate text-[11px] text-[var(--color-faint)]">
              {user.email}
            </div>
          </div>
          <button
            onClick={logout}
            className="rounded p-1 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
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
