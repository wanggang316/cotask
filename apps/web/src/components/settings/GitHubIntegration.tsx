import { ExternalLink, Github } from "lucide-react";
import { useSearchParams } from "react-router-dom";
import type { GitHubInstallation } from "@cotask/core";
import { useGitHub } from "@/hooks/roomQueries";
import { Button } from "@/components/ui/Button";

// The repositories of an installation in one line: the first ones by name,
// then the number of the others.
function repoSummary(inst: GitHubInstallation): string {
  if (inst.allRepos) return "All repositories";
  if (inst.repos.length === 0) return "No repositories";
  const names = inst.repos.map((r) => r.split("/")[1] ?? r);
  const shown = names.slice(0, 4).join(", ");
  return names.length > 4 ? `${shown} and ${names.length - 4} more` : shown;
}

// Why the setup URL did not give an installation to the team.
const setupErrors: Record<string, string> = {
  state: "The installation did not come from this page, so the server did not connect it. Install the App again from here.",
  not_verified: "GitHub did not confirm that you can access the installation, so the server did not connect it.",
  taken: "Another team has this installation.",
  failed: "The server could not connect the installation. Try again.",
};

export function GitHubIntegration() {
  const github = useGitHub();
  const [params] = useSearchParams();
  const setupError = params.get("github_error");
  const data = github.data;
  if (!data) return null;

  if (!data.appSlug) {
    return (
      <div className="rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/40 p-3 text-[12.5px] leading-relaxed text-[var(--color-muted)]">
        This server has no GitHub App. Its operator registers one and sets{" "}
        <code className="font-mono text-[12px] text-[var(--color-fg)]">COTASK_GITHUB_APP_SLUG</code>{" "}
        and{" "}
        <code className="font-mono text-[12px] text-[var(--color-fg)]">COTASK_GITHUB_WEBHOOK_SECRET</code>
        . Until then a task shows the link of a pull request, without the live
        state.
      </div>
    );
  }

  return (
    <div className="space-y-4">
      {!data.webhook && (
        <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_35%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_7%,transparent)] p-3 text-[12.5px] text-[var(--color-fg)]">
          The server has no webhook secret, so it refuses the events of GitHub.
        </div>
      )}
      {!data.verify && (
        <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_35%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_7%,transparent)] p-3 text-[12.5px] text-[var(--color-fg)]">
          The server has no OAuth client of the App, so it cannot verify a new
          installation. Its operator sets{" "}
          <code className="font-mono text-[12px]">COTASK_GITHUB_CLIENT_ID</code> and{" "}
          <code className="font-mono text-[12px]">COTASK_GITHUB_CLIENT_SECRET</code>.
        </div>
      )}
      {setupError && (
        <div
          role="alert"
          className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_35%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_7%,transparent)] p-3 text-[12.5px] text-[var(--color-fg)]"
        >
          {setupErrors[setupError] ?? setupErrors.failed}
        </div>
      )}

      {data.installations.length > 0 && (
        <div className="panel-raised divide-y divide-[var(--color-hairline)] overflow-hidden rounded-[var(--radius-xl)] border border-[var(--color-border)]">
          {data.installations.map((inst) => (
            <div key={inst.id} className="flex items-center gap-3 px-4 py-3">
              {inst.avatarUrl ? (
                <img
                  src={inst.avatarUrl}
                  alt=""
                  className="h-7 w-7 shrink-0 rounded-full border border-[var(--color-border)]"
                />
              ) : (
                <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full border border-[var(--color-border)] text-[var(--color-muted)]">
                  <Github size={14} />
                </span>
              )}
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <span className="truncate text-[13px] font-medium text-[var(--color-fg)]">
                    {inst.account || `Installation ${inst.id}`}
                  </span>
                  {inst.suspended && (
                    <span className="rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] font-medium uppercase tracking-wide text-[var(--color-faint)]">
                      Suspended
                    </span>
                  )}
                </div>
                <div
                  className="mt-0.5 truncate text-[12px] text-[var(--color-muted)]"
                  title={inst.allRepos ? undefined : inst.repos.join("\n")}
                >
                  {repoSummary(inst)}
                </div>
              </div>
              <a
                href={inst.manageUrl}
                target="_blank"
                rel="noreferrer"
                className="inline-flex shrink-0 items-center gap-1 rounded-[var(--radius-sm)] px-1.5 py-1 text-[12px] text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
              >
                Manage <ExternalLink size={12} />
              </a>
            </div>
          ))}
        </div>
      )}

      <div className="flex items-center gap-3">
        {/* The server gives the install URL only to an owner or an admin. */}
        {data.installUrl && (
          <a href={data.installUrl} target="_blank" rel="noreferrer">
            <Button variant="secondary" size="sm">
              <Github size={14} />
              {data.installations.length > 0 ? "Add an account" : "Install the GitHub App"}
            </Button>
          </a>
        )}
        {data.installations.length === 0 && (
          <span className="text-[12px] text-[var(--color-muted)]">
            No account is connected.
          </span>
        )}
        {!data.installUrl && data.verify && (
          <span className="text-[12px] text-[var(--color-muted)]">
            An owner or an admin of the team installs the App.
          </span>
        )}
      </div>
    </div>
  );
}
