import { Outlet } from "react-router-dom";
import { Menu } from "lucide-react";
import { Sidebar } from "./Sidebar";
import { ModalsHost } from "./ModalsHost";
import { Logo } from "./Logo";
import { useShortcuts } from "@/hooks/useShortcuts";
import { useUIStore } from "@/store/useUIStore";
import { PasswordRemovedNotice } from "@/auth/PasswordRemovedNotice";

export function AppShell() {
  useShortcuts();
  const navOpen = useUIStore((s) => s.navOpen);
  const openNav = useUIStore((s) => s.openNav);
  const closeNav = useUIStore((s) => s.closeNav);
  return (
    <div className="flex h-dvh w-screen flex-col overflow-hidden bg-[var(--color-bg)] text-[var(--color-fg)] md:flex-row">
      {/* On a small screen the navigation is a drawer behind this bar. */}
      <div className="flex h-11 shrink-0 items-center gap-2 border-b border-[var(--color-border)] bg-[var(--color-surface)] px-2 md:hidden">
        <button
          onClick={openNav}
          className="rounded-[var(--radius-md)] p-2 text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
          aria-label="Open the navigation"
          aria-expanded={navOpen}
        >
          <Menu size={18} />
        </button>
        <Logo size={20} />
      </div>
      {navOpen && (
        <div
          className="fixed inset-0 z-40 animate-fade bg-black/55 backdrop-blur-[2px] md:hidden"
          onClick={closeNav}
          aria-hidden
        />
      )}
      <Sidebar />
      <main className="atmosphere min-h-0 min-w-0 flex-1">
        <Outlet />
      </main>
      <ModalsHost />
      <PasswordRemovedNotice />
    </div>
  );
}
