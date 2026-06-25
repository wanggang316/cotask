import { useAuth } from "@/auth/AuthContext";
import { AuthPage } from "@/pages/AuthPage";
import { AppShell } from "@/components/AppShell";

export function App() {
  const { user, loading } = useAuth();

  if (loading) {
    return (
      <div className="atmosphere flex h-screen items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
        <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
        Loading…
      </div>
    );
  }

  if (!user) {
    return <AuthPage />;
  }

  return <AppShell />;
}
