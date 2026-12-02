import { useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input } from "@/components/ui/Field";
import { LogoMark } from "@/components/Logo";
import { useAuth } from "@/auth/AuthContext";
import { GoogleButton } from "@/auth/GoogleButton";
import { PRIVACY_PATH } from "@/pages/PrivacyPage";

/** The frame of a page for a signed-out visitor: the logo, a title and the content. */
export function AuthFrame({ title, subtitle, children }: { title: string; subtitle: ReactNode; children: ReactNode }) {
  return (
    <div className="atmosphere-strong flex min-h-full items-center justify-center p-4">
      <div className="w-full max-w-[22rem] animate-rise">
        <div className="mb-7 flex flex-col items-center gap-4 text-center">
          <LogoMark size={48} glow />
          <div className="space-y-1.5">
            <h1 className="font-display text-[26px] font-semibold leading-tight text-[var(--color-fg-strong)]">
              {title}
            </h1>
            <p className="text-[13px] text-[var(--color-muted)]">{subtitle}</p>
          </div>
        </div>
        {children}
      </div>
    </div>
  );
}

/**
 * Signs in or signs up. The first user of an empty instance only signs up. A
 * later visitor can sign up when the policy of the server is not closed, or
 * with a join code, which passes the policy and joins its team. When the
 * server has Google sign-in, "Continue with Google" signs in or signs up in
 * one step, under the same rules.
 */
export function AuthForm({ joinCode, onAuthenticated }: { joinCode?: string; onAuthenticated?: () => void }) {
  const { initialized, signup, login, register, googleClientId, loginWithGoogle } = useAuth();
  const first = initialized === false;
  const canSignUp = first || !!joinCode || (signup !== null && signup !== "closed");
  const [mode, setMode] = useState<"signin" | "signup">(first ? "signup" : "signin");
  const isRegister = first || mode === "signup";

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
      // Tell the caller first: the page can change once the user is set.
      onAuthenticated?.();
      if (isRegister) {
        await register(email.trim(), password, name.trim(), joinCode);
      } else {
        await login(email.trim(), password);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Authentication failed");
      setSubmitting(false);
    }
  }

  async function handleGoogle(idToken: string) {
    if (submitting) return;
    setError(null);
    setSubmitting(true);
    try {
      onAuthenticated?.();
      await loginWithGoogle(idToken, joinCode);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Google sign-in failed");
      setSubmitting(false);
    }
  }

  return (
    <form
      onSubmit={handleSubmit}
      className="panel-raised space-y-3.5 rounded-[var(--radius-xl)] border border-[var(--color-border)] p-6 shadow-[var(--shadow-lg)]"
    >
      {googleClientId && (
        <>
          <GoogleButton
            clientId={googleClientId}
            disabled={submitting}
            onCredential={handleGoogle}
            onError={setError}
          />
          <div className="flex items-center gap-3 text-[11.5px] uppercase tracking-wide text-[var(--color-faint)]">
            <span className="h-px flex-1 bg-[var(--color-border)]" />
            or
            <span className="h-px flex-1 bg-[var(--color-border)]" />
          </div>
        </>
      )}
      {isRegister && (
        <div>
          <FieldLabel>Name</FieldLabel>
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="Ada Lovelace" autoFocus />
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
          Could not reach the backend. Make sure the server is running at the configured API URL.
        </div>
      )}

      <Button type="submit" variant="primary" size="lg" className="w-full" disabled={submitting}>
        {submitting ? "Please wait…" : isRegister ? "Create account" : "Sign in"}
      </Button>

      {!first && canSignUp && (
        <p className="text-center text-[12.5px] text-[var(--color-muted)]">
          {isRegister ? "Have an account? " : "No account yet? "}
          <button
            type="button"
            className="font-medium text-[var(--color-accent)] hover:underline"
            onClick={() => {
              setError(null);
              setMode(isRegister ? "signin" : "signup");
            }}
          >
            {isRegister ? "Sign in" : "Create an account"}
          </button>
        </p>
      )}
    </form>
  );
}

export function AuthPage() {
  const { initialized, signup } = useAuth();
  const first = initialized === false;

  return (
    <AuthFrame
      title={first ? "Set up cotask" : "Welcome back"}
      subtitle={first ? "Create the workspace owner account." : "Sign in to your workspace."}
    >
      <AuthForm />
      <p className="mt-6 text-center text-[11.5px] tracking-wide text-[var(--color-faint)]">
        {!first && signup === "closed"
          ? "Sign-up is closed. Ask a team for a join link."
          : "Keyboard-first task management · Issues, projects, board & list"}
      </p>
      <p className="mt-2 text-center text-[11.5px] text-[var(--color-faint)]">
        <Link to={PRIVACY_PATH} className="hover:text-[var(--color-muted)] hover:underline">
          Privacy policy
        </Link>
      </p>
    </AuthFrame>
  );
}
