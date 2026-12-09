/**
 * GitHub's icons (Primer Octicons, MIT) and colours for pull requests and
 * checks, so that they read as they do on GitHub.
 */
import { cn } from "@/lib/cn";

const PATHS = {
  pull: "M1.5 3.25a2.25 2.25 0 1 1 3 2.122v5.256a2.251 2.251 0 1 1-1.5 0V5.372A2.25 2.25 0 0 1 1.5 3.25Zm5.677-.177L9.573.677A.25.25 0 0 1 10 .854V2.5h1A2.5 2.5 0 0 1 13.5 5v5.628a2.251 2.251 0 1 1-1.5 0V5a1 1 0 0 0-1-1h-1v1.646a.25.25 0 0 1-.427.177L7.177 3.427a.25.25 0 0 1 0-.354ZM3.75 2.5a.75.75 0 1 0 0 1.5.75.75 0 0 0 0-1.5Zm0 9.5a.75.75 0 1 0 0 1.5.75.75 0 0 0 0-1.5Zm8.25.75a.75.75 0 1 0 1.5 0 .75.75 0 0 0-1.5 0Z",
  merge: "M5.45 5.154A4.25 4.25 0 0 0 9.25 7.5h1.378a2.251 2.251 0 1 1 0 1.5H9.25A5.734 5.734 0 0 1 5 7.123v3.505a2.25 2.25 0 1 1-1.5 0V5.372a2.25 2.25 0 1 1 1.95-.218ZM4.25 13.5a.75.75 0 1 0 0-1.5.75.75 0 0 0 0 1.5Zm8.5-4.5a.75.75 0 1 0 0-1.5.75.75 0 0 0 0 1.5ZM5 3.25a.75.75 0 1 0 0 .005V3.25Z",
  closed: "M3.25 1A2.25 2.25 0 0 1 4 5.372v5.256a2.251 2.251 0 1 1-1.5 0V5.372A2.251 2.251 0 0 1 3.25 1Zm9.5 5.5a.75.75 0 0 1 .75.75v3.378a2.251 2.251 0 1 1-1.5 0V7.25a.75.75 0 0 1 .75-.75Zm-2.03-5.273a.75.75 0 0 1 1.06 0l.97.97.97-.97a.748.748 0 0 1 1.265.332.75.75 0 0 1-.205.729l-.97.97.97.97a.751.751 0 0 1-.018 1.042.751.751 0 0 1-1.042.018l-.97-.97-.97.97a.749.749 0 0 1-1.275-.326.749.749 0 0 1 .215-.734l.97-.97-.97-.97a.75.75 0 0 1 0-1.06ZM2.5 3.25a.75.75 0 1 0 1.5 0 .75.75 0 0 0-1.5 0ZM3.25 12a.75.75 0 1 0 0 1.5.75.75 0 0 0 0-1.5Zm9.5 0a.75.75 0 1 0 0 1.5.75.75 0 0 0 0-1.5Z",
  draft: "M3.25 1A2.25 2.25 0 0 1 4 5.372v5.256a2.251 2.251 0 1 1-1.5 0V5.372A2.251 2.251 0 0 1 3.25 1Zm9.5 14a2.25 2.25 0 1 1 0-4.5 2.25 2.25 0 0 1 0 4.5ZM2.5 3.25a.75.75 0 1 0 1.5 0 .75.75 0 0 0-1.5 0ZM3.25 12a.75.75 0 1 0 0 1.5.75.75 0 0 0 0-1.5Zm9.5 0a.75.75 0 1 0 0 1.5.75.75 0 0 0 0-1.5ZM14 7.5a1.25 1.25 0 1 1-2.5 0 1.25 1.25 0 0 1 2.5 0Zm0-4.25a1.25 1.25 0 1 1-2.5 0 1.25 1.25 0 0 1 2.5 0Z",
  checkPassed: "M8 16A8 8 0 1 1 8 0a8 8 0 0 1 0 16Zm3.78-9.72a.751.751 0 0 0-.018-1.042.751.751 0 0 0-1.042-.018L6.75 9.19 5.28 7.72a.751.751 0 0 0-1.042.018.751.751 0 0 0-.018 1.042l2 2a.75.75 0 0 0 1.06 0Z",
  checkFailed: "M2.343 13.657A8 8 0 1 1 13.658 2.343 8 8 0 0 1 2.343 13.657ZM6.03 4.97a.751.751 0 0 0-1.042.018.751.751 0 0 0-.018 1.042L6.94 8 4.97 9.97a.749.749 0 0 0 .326 1.275.749.749 0 0 0 .734-.215L8 9.06l1.97 1.97a.749.749 0 0 0 1.275-.326.749.749 0 0 0-.215-.734L9.06 8l1.97-1.97a.749.749 0 0 0-.326-1.275.749.749 0 0 0-.734.215L8 6.94Z",
} as const;

export type GitHubIconName = keyof typeof PATHS;

export function GitHubIcon({
  name,
  size = 16,
  className,
  style,
}: {
  name: GitHubIconName;
  size?: number;
  className?: string;
  style?: React.CSSProperties;
}) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="currentColor"
      aria-hidden="true"
      className={cn("shrink-0", className)}
      style={style}
    >
      <path d={PATHS[name]} />
    </svg>
  );
}

/** GitHub's colours of the icons of pull requests and checks (fg). */
export const GITHUB_FG = {
  open: "light-dark(#1a7f37, #3fb950)",
  merged: "light-dark(#8250df, #a371f7)",
  closed: "light-dark(#cf222e, #f85149)",
  neutral: "light-dark(#59636e, #9198a1)",
} as const;

export type GitHubState = "open" | "draft" | "merged" | "closed";

const STATE: Record<GitHubState, { label: string; icon: GitHubIconName; fill: string; fg: string }> = {
  open: { label: "Open", icon: "pull", fill: "light-dark(#1f883d, #238636)", fg: GITHUB_FG.open },
  draft: { label: "Draft", icon: "draft", fill: "light-dark(#6e7781, #656c76)", fg: GITHUB_FG.neutral },
  merged: { label: "Merged", icon: "merge", fill: "light-dark(#8250df, #8957e5)", fg: GITHUB_FG.merged },
  closed: { label: "Closed", icon: "closed", fill: "light-dark(#cf222e, #da3633)", fg: GITHUB_FG.closed },
};

export function githubState(pr: { state: string; draft?: boolean }): GitHubState {
  if (pr.state === "merged") return "merged";
  if (pr.state === "closed") return "closed";
  return pr.draft ? "draft" : "open";
}

/** The icon of a pull request in the colour of its state. */
export function GitHubStateIcon({ state, size = 16 }: { state: GitHubState; size?: number }) {
  return <GitHubIcon name={STATE[state].icon} size={size} style={{ color: STATE[state].fg }} />;
}

/** GitHub's state pill: the icon and the state in white on its colour. */
export function GitHubStatePill({ state }: { state: GitHubState }) {
  const s = STATE[state];
  return (
    <span
      className="inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-[11.5px] font-semibold text-white"
      style={{ backgroundColor: s.fill }}
    >
      <GitHubIcon name={s.icon} size={12} />
      {s.label}
    </span>
  );
}
