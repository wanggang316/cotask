import { Sidebar } from "./Sidebar";
import { ModalsHost } from "./ModalsHost";
import { IssuesPage } from "@/pages/IssuesPage";
import { useShortcuts } from "@/hooks/useShortcuts";

export function AppShell() {
  useShortcuts();
  return (
    <div className="flex h-screen w-screen overflow-hidden bg-[var(--color-bg)] text-[var(--color-fg)]">
      <Sidebar />
      <main className="min-w-0 flex-1 bg-[var(--color-bg)]">
        <IssuesPage />
      </main>
      <ModalsHost />
    </div>
  );
}
