import { useState } from "react";
import type { PullRequest } from "@cotask/core";
import { Eye, Link2, X } from "lucide-react";
import { Button } from "@/components/ui/Button";
import { Input } from "@/components/ui/Field";
import {
  PullRequestChecks,
  PullRequestStateIcon,
  pullRequestSummary,
} from "@/components/PullRequestChip";
import { GitHubStatePill, githubState } from "@/components/ui/GitHub";
import { useLinkPullRequest, useTaskWaits, useUnlinkPullRequest, useWatchPR } from "@/hooks/roomQueries";

/**
 * The pull requests of the task, each with a link out, and a way to link
 * one by its URL. A webhook of the repository keeps the state current;
 * without it only the link is known.
 */
export function RoomPullRequests({ taskId, pullRequests }: { taskId: string; pullRequests: PullRequest[] }) {
  const link = useLinkPullRequest(taskId);
  const unlink = useUnlinkPullRequest(taskId);
  const watchPR = useWatchPR(taskId);
  const waits = useTaskWaits(taskId);
  const [adding, setAdding] = useState(false);
  const [url, setUrl] = useState("");

  const watchedNumbers = new Set(
    (waits.data ?? [])
      .filter((w) => w.kind === "watch_pr" && w.status === "active")
      .map((w) => w.filter.prNumber || ""),
  );

  function close() {
    setAdding(false);
    setUrl("");
    link.reset();
  }

  function submit() {
    if (!url.trim() || link.isPending) return;
    link.mutate(url.trim(), { onSuccess: close });
  }

  return (
    <section aria-label="Pull requests" className="flex flex-col gap-1">
      <div className="flex items-center gap-2">
        {pullRequests.length > 0 && (
          <span className="text-[10.5px] font-semibold uppercase tracking-[0.07em] text-[var(--color-faint)]">
            Pull requests
          </span>
        )}
        {!adding && (
          <button
            onClick={() => setAdding(true)}
            className="inline-flex items-center gap-1 text-[11.5px] text-[var(--color-faint)] transition-colors hover:text-[var(--color-fg)] focus-ring"
          >
            <Link2 size={12} /> Link a pull request
          </button>
        )}
      </div>
      {pullRequests.length > 0 && (
        <ul className="max-h-[104px] divide-y divide-[var(--color-hairline)] overflow-y-auto rounded-[var(--radius-md)] border border-[var(--color-hairline)]">
          {pullRequests.map((pr) => (
            <li key={pr.id} className="flex items-center gap-2 px-2.5 py-1.5 text-[12px]">
              <span title={pullRequestSummary(pr)} className="inline-flex shrink-0">
                <PullRequestStateIcon pr={pr} size={13} />
              </span>
              <a
                href={pr.url}
                target="_blank"
                rel="noreferrer"
                className="min-w-0 flex-1 truncate text-[var(--color-fg)] underline-offset-2 hover:underline focus-ring"
              >
                {pr.title || `Pull request #${pr.number}`}
              </a>
              <span className="shrink-0 font-mono text-[11px] tracking-tight text-[var(--color-faint)]">
                {pr.repo}#{pr.number}
              </span>
              <PullRequestChecks pr={pr} />
              {pr.live && <GitHubStatePill state={githubState(pr)} />}
              {pr.live && (pr.additions > 0 || pr.deletions > 0) && (
                <span className="shrink-0 font-mono text-[11px]">
                  <span className="text-[var(--color-status-done)]">+{pr.additions}</span>{" "}
                  <span className="text-[var(--color-danger-fg)]">−{pr.deletions}</span>
                </span>
              )}
              {pr.state === "open" && (
                watchedNumbers.has(String(pr.number)) ? (
                  <span className="inline-flex shrink-0 items-center gap-1 rounded-[var(--radius-sm)] bg-[var(--color-elevated)] px-1.5 py-0.5 text-[10.5px] text-[var(--color-accent)]">
                    <Eye size={10} /> Watching
                  </span>
                ) : (
                  <button
                    type="button"
                    onClick={() => watchPR.mutate({ prNumber: pr.number, repo: pr.repo, maxAttempts: 2 })}
                    disabled={watchPR.isPending}
                    title="Watch PR for CI, conflicts, and reviews"
                    className="inline-flex shrink-0 items-center gap-1 rounded-[var(--radius-sm)] px-1.5 py-0.5 text-[11px] text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
                  >
                    <Eye size={11} /> Watch PR
                  </button>
                )
              )}
              <button
                onClick={() => unlink.mutate(pr.id)}
                disabled={unlink.isPending}
                aria-label={`Unlink pull request #${pr.number}`}
                title="Unlink"
                className="rounded-[var(--radius-sm)] p-0.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
              >
                <X size={11} />
              </button>
            </li>
          ))}
        </ul>
      )}
      {adding && (
        <form
          className="flex items-center gap-1.5"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <Input
            autoFocus
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") close();
            }}
            placeholder="https://github.com/owner/repo/pull/12"
            aria-label="URL of the pull request"
            className="h-7 flex-1 font-mono text-[12px]"
            spellCheck={false}
          />
          <Button type="submit" variant="primary" size="sm" disabled={link.isPending || !url.trim()}>
            Link
          </Button>
          <Button type="button" variant="ghost" size="sm" onClick={close}>
            Cancel
          </Button>
        </form>
      )}
      {(link.error ?? unlink.error ?? watchPR.error) && (
        <p className="text-[12px] text-[var(--color-danger-fg)]">
          {(link.error ?? unlink.error ?? watchPR.error)?.message}
        </p>
      )}
    </section>
  );
}
