import { Outlet } from "react-router-dom";
import { Sidebar } from "./Sidebar";
import { ModalsHost } from "./ModalsHost";
import { useShortcuts } from "@/hooks/useShortcuts";

export function AppShell() {
  useShortcuts();
  return (
    <div className="flex h-screen w-screen overflow-hidden bg-[var(--color-bg)] text-[var(--color-fg)]">
      <Sidebar />
      <main className="atmosphere min-w-0 flex-1">
        <Outlet />
      </main>
      <ModalsHost />
    </div>
  );
}
