import { useState } from "react";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input } from "@/components/ui/Field";
import { LogoMark } from "@/components/Logo";
import { useAuth } from "@/auth/AuthContext";

export function AuthPage() {
  const { initialized, login, register } = useAuth();
  const isRegister = initialized === false;

  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);

    if (!email.trim() || !password) {
      setError("Email and password are required");
      return;
    }
    if (isRegister) {
      if (!name.trim()) {
        setError("Name is required");
        return;
      }
      if (password.length < 6) {
        setError("Password must be at least 6 characters");
        return;
      }
    }

    setSubmitting(true);
    try {
      if (isRegister) {
        await register(email.trim(), password, name.trim());
      } else {
        await login(email.trim(), password);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Authentication failed");
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="atmosphere-strong flex min-h-full items-center justify-center p-4">
      <div className="w-full max-w-[22rem] animate-rise">
        <div className="mb-7 flex flex-col items-center gap-4 text-center">
          <LogoMark size={48} glow />
          <div className="space-y-1.5">
            <h1 className="font-display text-[26px] font-medium leading-tight text-[var(--color-fg-strong)]">
              {isRegister ? "Set up cotask" : "Welcome back"}
            </h1>
            <p className="text-[13px] text-[var(--color-muted)]">
              {isRegister
                ? "Create the workspace owner account."
                : "Sign in to your workspace."}
            </p>
          </div>
        </div>

        <form
          onSubmit={handleSubmit}
          className="panel-raised space-y-3.5 rounded-[var(--radius-xl)] border border-[var(--color-border)] p-6 shadow-[var(--shadow-lg)]"
        >
          {isRegister && (
            <div>
              <FieldLabel>Name</FieldLabel>
              <Input
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="Ada Lovelace"
                autoFocus
              />
            </div>
          )}
          <div>
            <FieldLabel>Email</FieldLabel>
            <Input
              type="email"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              placeholder="you@example.com"
              autoFocus={!isRegister}
              autoComplete="username"
            />
          </div>
          <div>
            <FieldLabel>Password</FieldLabel>
            <Input
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder={isRegister ? "At least 6 characters" : "••••••••"}
              autoComplete={isRegister ? "new-password" : "current-password"}
            />
          </div>

          {error && (
            <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
              {error}
            </div>
          )}

          {initialized === null && (
            <div className="rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-[12px] text-[var(--color-faint)]">
              Could not reach the backend. Make sure the server is running at the
              configured API URL.
            </div>
          )}

          <Button
            type="submit"
            variant="primary"
            size="lg"
            className="w-full"
            disabled={submitting}
          >
            {submitting
              ? "Please wait…"
              : isRegister
                ? "Create account"
                : "Sign in"}
          </Button>
        </form>

        <p className="mt-6 text-center text-[11.5px] tracking-wide text-[var(--color-faint)]">
          Keyboard-first task management · Issues, projects, board &amp; list
        </p>
      </div>
    </div>
  );
}
