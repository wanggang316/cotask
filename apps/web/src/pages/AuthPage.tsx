import { useState } from "react";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input } from "@/components/ui/Field";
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
    <div className="flex min-h-full items-center justify-center bg-[var(--color-bg)] p-4">
      <div className="w-full max-w-sm">
        <div className="mb-6 flex flex-col items-center gap-2">
          <div className="flex h-9 w-9 items-center justify-center rounded-lg border border-[var(--color-accent)]">
            <span className="text-[18px] font-bold text-[var(--color-accent)]">c</span>
          </div>
          <h1 className="text-[18px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
            {isRegister ? "Set up cotask" : "Welcome back"}
          </h1>
          <p className="text-[13px] text-[var(--color-faint)]">
            {isRegister
              ? "Create the workspace owner account."
              : "Sign in to your workspace."}
          </p>
        </div>

        <form
          onSubmit={handleSubmit}
          className="space-y-3 rounded-lg border border-[var(--color-border)] bg-[var(--color-panel)] p-5"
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
            <div className="rounded-md border border-[#e5675a40] bg-[#e5675a14] px-3 py-2 text-[13px] text-[#e5897e]">
              {error}
            </div>
          )}

          {initialized === null && (
            <div className="rounded-md border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-[12px] text-[var(--color-faint)]">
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
      </div>
    </div>
  );
}
