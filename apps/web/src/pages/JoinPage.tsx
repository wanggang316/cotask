import { useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { useMutation, useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { useAuth } from "@/auth/AuthContext";
import { Button } from "@/components/ui/Button";
import { AuthForm, AuthFrame } from "@/pages/AuthPage";
import { TeamLoading, invalidateTeams, resetTeamSelections, teamPath } from "@/team/TeamScope";

const ROLE_LABELS = { admin: "an admin", member: "a member" } as const;

/**
 * The page of a join link, `/join/<code>`. It shows the team and the role. A
 * signed-out visitor signs in or signs up here and then joins; a signed-in
 * user joins with one click.
 */
export function JoinPage({ code }: { code: string }) {
  const { user, logout } = useAuth();
  const navigate = useNavigate();
  const info = useQuery({ queryKey: ["join", code], queryFn: () => api.join.get(code), retry: false });
  const join = useMutation({
    mutationFn: () => api.join.accept(code),
    onSuccess: async (team) => {
      await invalidateTeams();
      resetTeamSelections();
      navigate(teamPath(team.slug), { replace: true });
    },
  });
  // A visitor who signs in or signs up on this page joins at once.
  const [joinAfterAuth, setJoinAfterAuth] = useState(false);
  const started = useRef(false);
  useEffect(() => {
    if (user && joinAfterAuth && !started.current) {
      started.current = true;
      join.mutate();
    }
  }, [user, joinAfterAuth, join]);

  if (info.isPending && !joinAfterAuth) return <TeamLoading />;
  if (info.isError && !joinAfterAuth) {
    return (
      <AuthFrame title="This link is not valid" subtitle="It is unknown, expired, used up or disabled.">
        <p className="text-center text-[13px] text-[var(--color-muted)]">
          Ask the team for a new link, or{" "}
          <Link to="/" className="font-medium text-[var(--color-accent)] hover:underline">
            go to cotask
          </Link>
          .
        </p>
      </AuthFrame>
    );
  }

  const teamName = info.data?.teamName ?? "the team";
  const role = info.data ? ROLE_LABELS[info.data.role] : "a member";
  const subtitle = (
    <>
      You are invited to <span className="font-medium text-[var(--color-fg)]">{teamName}</span> as {role}.
    </>
  );

  if (!user) {
    return (
      <AuthFrame title={`Join ${teamName}`} subtitle={subtitle}>
        <AuthForm joinCode={code} onAuthenticated={() => setJoinAfterAuth(true)} />
      </AuthFrame>
    );
  }

  return (
    <AuthFrame title={`Join ${teamName}`} subtitle={subtitle}>
      <div className="panel-raised space-y-3.5 rounded-[var(--radius-xl)] border border-[var(--color-border)] p-6 shadow-[var(--shadow-lg)]">
        <p className="text-[13px] text-[var(--color-muted)]">
          Signed in as <span className="font-medium text-[var(--color-fg)]">{user.email}</span>.
        </p>
        {join.error && (
          <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
            {join.error.message}
          </div>
        )}
        <Button
          variant="primary"
          size="lg"
          className="w-full"
          disabled={join.isPending}
          onClick={() => join.mutate()}
        >
          {join.isPending ? "Joining…" : `Join ${teamName}`}
        </Button>
        <p className="text-center text-[12.5px] text-[var(--color-muted)]">
          Not you?{" "}
          <button
            type="button"
            className="font-medium text-[var(--color-accent)] hover:underline"
            onClick={() => {
              started.current = false;
              setJoinAfterAuth(false);
              logout();
            }}
          >
            Sign out
          </button>
        </p>
      </div>
    </AuthFrame>
  );
}
