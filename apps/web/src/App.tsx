import { useAuth } from "@/auth/AuthContext";
import { AuthPage } from "@/pages/AuthPage";
import { AppShell } from "@/components/AppShell";

export function App() {
  const { user, loading } = useAuth();

  if (loading) {
    return (
      <div className="flex h-screen items-center justify-center bg-[var(--color-bg)] text-[13px] text-[var(--color-faint)]">
        Loading…
      </div>
    );
  }

  if (!user) {
    return <AuthPage />;
  }

  return <AppShell />;
}
