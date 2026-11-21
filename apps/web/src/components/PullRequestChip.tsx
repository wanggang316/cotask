import type { PullRequest } from "@cotask/core";
import { Check, GitMerge, GitPullRequest, GitPullRequestClosed, X } from "lucide-react";
import { cn } from "@/lib/cn";

const STATE_META: Record<PullRequest["state"], { label: string; color: string }> = {
  open: { label: "open", color: "var(--color-status-done)" },
  merged: { label: "merged", color: "var(--color-accent)" },
  closed: { label: "closed", color: "var(--color-danger)" },
};

const CHECKS_LABEL: Record<string, string> = {
  pending: "checks run",
  success: "checks passed",
  failure: "checks failed",
};

/** What is known about a pull request, in words: for a title. */
export function pullRequestSummary(pr: PullRequest): string {
  const parts = [`Pull request #${pr.number}`];
  if (pr.live) {
    parts.push(pr.draft && pr.state === "open" ? "draft" : STATE_META[pr.state].label);
    if (CHECKS_LABEL[pr.checks]) {
      parts.push(
        pr.checks === "failure" && pr.failedChecks.length > 0
          ? `checks failed: ${pr.failedChecks.join(", ")}`
          : CHECKS_LABEL[pr.checks],
      );
    }
  }
  return parts.join(", ");
}

/**
 * The state of a pull request as a glyph. Each state has its own glyph, so
 * that it does not depend on color alone. Without a webhook only the link is
 * known, and the glyph has no state.
 */
export function PullRequestStateIcon({ pr, size = 12 }: { pr: PullRequest; size?: number }) {
  if (!pr.live) return <GitPullRequest size={size} className="shrink-0 text-[var(--color-faint)]" />;
  const Icon = pr.state === "merged" ? GitMerge : pr.state === "closed" ? GitPullRequestClosed : GitPullRequest;
  return <Icon size={size} className="shrink-0" style={{ color: STATE_META[pr.state].color }} />;
}

/** The result of the checks of a pull request, when a webhook reports it. */
export function PullRequestChecks({ pr }: { pr: PullRequest }) {
  if (!pr.live || !CHECKS_LABEL[pr.checks]) return null;
  const title =
    pr.checks === "failure" && pr.failedChecks.length > 0
      ? `Checks failed: ${pr.failedChecks.join(", ")}`
      : CHECKS_LABEL[pr.checks];
  return (
    <span title={title} aria-label={title} className="inline-flex shrink-0 items-center">
      {pr.checks === "success" ? (
        <Check size={10} strokeWidth={3.5} className="text-[var(--color-status-done)]" />
      ) : pr.checks === "failure" ? (
        <X size={10} strokeWidth={3.5} className="text-[var(--color-danger)]" />
      ) : (
        <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-[var(--color-status-in_progress)]" />
      )}
    </span>
  );
}

/**
 * A pull request on a card or a row: its number, its state and its checks.
 * It is a link to the pull request, and a click on it does nothing else.
 */
export function PullRequestChip({ pr, className }: { pr: PullRequest; className?: string }) {
  return (
    <a
      href={pr.url}
      target="_blank"
      rel="noreferrer"
      title={pullRequestSummary(pr)}
      onClick={(e) => e.stopPropagation()}
      onPointerDown={(e) => e.stopPropagation()}
      onKeyDown={(e) => e.stopPropagation()}
      className={cn(
        "inline-flex shrink-0 items-center gap-1 rounded-full border border-[var(--color-hairline)] bg-[var(--color-bg)]/40 px-1.5 py-px font-mono text-[10.5px] text-[var(--color-muted)] transition-colors hover:border-[var(--color-line-strong)] hover:text-[var(--color-fg)] focus-ring",
        className,
      )}
    >
      <PullRequestStateIcon pr={pr} size={11} />#{pr.number}
      <PullRequestChecks pr={pr} />
    </a>
  );
}
