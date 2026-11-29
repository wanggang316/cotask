import { X } from "lucide-react";
import { useAuth } from "./AuthContext";

/**
 * Tells the person that the first Google sign-in removed the password of the
 * account, ended the other sessions and revoked the tokens of the machines. Password sign-up does not verify the email, so the server does not
 * trust a password that was set before the owner of the email signed in.
 */
export function PasswordRemovedNotice() {
  const { passwordRemoved, dismissPasswordRemoved } = useAuth();
  if (!passwordRemoved) return null;
  return (
    // The outer box centers the notice: the animation sets the transform.
    <div className="pointer-events-none fixed inset-x-0 bottom-4 z-50 flex justify-center px-4">
      <div
        role="status"
        className="panel-raised pointer-events-auto flex w-full max-w-md animate-scale-in items-start gap-3 rounded-[var(--radius-lg)] border border-[var(--color-border)] px-4 py-3 text-[13px] shadow-[var(--shadow-lg)]"
      >
        <p className="flex-1 text-[var(--color-muted)]">
          <span className="font-medium text-[var(--color-fg)]">Your account now signs in with Google.</span> Its
          password was removed. Your other sessions ended. On your machines, connect the CLI and the daemons again
          with <code className="font-mono text-[12px] text-[var(--color-fg)]">cotask connect</code>. Use Continue with
          Google to sign in.
        </p>
        <button
          type="button"
          onClick={dismissPasswordRemoved}
          aria-label="Dismiss"
          className="rounded-[var(--radius-md)] p-1 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
        >
          <X size={14} />
        </button>
      </div>
    </div>
  );
}
