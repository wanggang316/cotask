import { useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input } from "@/components/ui/Field";
import { LogoMark } from "@/components/Logo";
import { useAuth } from "@/auth/AuthContext";
import { api } from "@/lib/api";
import { MAX_TEAM_SLUG, teamSlugOf, validTeamSlug } from "@/lib/team";
import { TeamLoading, defaultTeam, invalidateTeams, resetTeamSelections, teamPath, useTeams } from "@/team/TeamScope";

/**
 * Creates a team. A user without a team sees it as "Create your team"; the
 * team switcher opens it for one more team.
 */
export function CreateTeamPage() {
  const { logout } = useAuth();
  const teams = useTeams();
  const navigate = useNavigate();
  const [name, setName] = useState("");
  // The slug follows the name until the user edits it.
  const [slug, setSlug] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  if (teams.isPending) return <TeamLoading />;
  const back = defaultTeam(teams.data ?? []);
  const first = !back;
  const effectiveSlug = slug ?? teamSlugOf(name);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!name.trim()) {
      setError("Name is required");
      return;
    }
    if (!validTeamSlug(effectiveSlug)) {
      setError(`The URL needs 2 to ${MAX_TEAM_SLUG} lower-case letters, digits and hyphens`);
      return;
    }
    setSubmitting(true);
    try {
      const team = await api.teams.create({ name: name.trim(), slug: effectiveSlug });
      await invalidateTeams();
      resetTeamSelections();
      navigate(teamPath(team.slug), { replace: true });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create the team");
      setSubmitting(false);
    }
  }

  return (
    <div className="atmosphere-strong flex min-h-dvh items-center justify-center p-4">
      <div className="w-full max-w-[22rem] animate-rise">
        <div className="mb-7 flex flex-col items-center gap-4 text-center">
          <LogoMark size={48} glow />
          <div className="space-y-1.5">
            <h1 className="font-display text-[26px] font-semibold leading-tight text-[var(--color-fg-strong)]">
              {first ? "Create your team" : "Create a team"}
            </h1>
            <p className="text-[13px] text-[var(--color-muted)]">
              A team holds projects, issues, skills and integrations.
            </p>
          </div>
        </div>

        <form
          onSubmit={handleSubmit}
          className="panel-raised space-y-3.5 rounded-[var(--radius-xl)] border border-[var(--color-border)] p-6 shadow-[var(--shadow-lg)]"
        >
          <div>
            <FieldLabel>Team name</FieldLabel>
            <Input aria-label="Team name" value={name} onChange={(e) => setName(e.target.value)} placeholder="Acme" autoFocus />
          </div>
          <div>
            <FieldLabel>URL</FieldLabel>
            <div className="flex items-center gap-1.5">
              <span className="shrink-0 font-mono text-[12px] text-[var(--color-faint)]">/t/</span>
              <Input
                aria-label="Team URL"
                value={effectiveSlug}
                onChange={(e) => setSlug(e.target.value.toLowerCase())}
                placeholder="acme"
                maxLength={MAX_TEAM_SLUG}
                className="font-mono"
              />
            </div>
          </div>

          {error && (
            <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
              {error}
            </div>
          )}

          <Button type="submit" variant="primary" size="lg" className="w-full" disabled={submitting}>
            {submitting ? "Please wait…" : "Create team"}
          </Button>
        </form>

        <p className="mt-6 text-center text-[12px] text-[var(--color-faint)]">
          {back ? (
            <Link to={teamPath(back.slug)} className="hover:text-[var(--color-fg)]">
              Back to {back.name}
            </Link>
          ) : (
            <button type="button" onClick={logout} className="hover:text-[var(--color-fg)]">
              Sign out
            </button>
          )}
        </p>
      </div>
    </div>
  );
}
