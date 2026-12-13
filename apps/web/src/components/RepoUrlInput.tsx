import { useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { Check, Github } from "lucide-react";
import { useGitHub } from "@/hooks/roomQueries";
import { useTeamPath } from "@/team/TeamScope";
import { Input } from "./ui/Field";
import { cn } from "@/lib/cn";

/** The repositories of one account that the GitHub App of the team can see. */
export interface RepoGroup {
  account: string;
  repos: string[];
}

// The repositories that the GitHub App of the team can see, as owner/name,
// by account. The server learns them from the events of the App, so a
// repository that it has not heard of yet is typed instead.
export function useKnownRepos(): { groups: RepoGroup[]; loaded: boolean } {
  const github = useGitHub();
  const groups = useMemo(() => {
    const byAccount = new Map<string, Set<string>>();
    for (const inst of github.data?.installations ?? []) {
      if (inst.suspended) continue;
      const set = byAccount.get(inst.account) ?? new Set<string>();
      for (const r of inst.repos) set.add(r);
      byAccount.set(inst.account, set);
    }
    return [...byAccount]
      .map(([account, set]) => ({ account, repos: [...set].sort((a, b) => a.localeCompare(b)) }))
      .filter((g) => g.repos.length > 0)
      .sort((a, b) => a.account.localeCompare(b.account));
  }, [github.data]);
  return { groups, loaded: github.isSuccess };
}

/** The repositories of the groups that match a query, by account. */
export function filterRepos(groups: RepoGroup[], query: string): RepoGroup[] {
  const q = query.trim().toLowerCase();
  // A value that is one of the repositories shows them all, so that a
  // person can change it to another one.
  if (!q || groups.some((g) => g.repos.some((r) => r.toLowerCase() === q))) return groups;
  return groups
    .map((g) => ({ ...g, repos: g.repos.filter((r) => r.toLowerCase().includes(q)) }))
    .filter((g) => g.repos.length > 0);
}

// An input of a git repository: owner/name on GitHub, or an https or an ssh
// URL. A list under it offers the repositories of the GitHub App of the team;
// what is typed is kept as it is when it is none of them.
export function RepoUrlInput({
  value,
  savedUrl,
  onValueChange,
  className,
  ...props
}: Omit<React.InputHTMLAttributes<HTMLInputElement>, "value" | "onChange" | "defaultValue"> & {
  value: string;
  savedUrl?: string;
  onValueChange: (value: string) => void;
}) {
  const listId = useId();
  const path = useTeamPath();
  const { groups, loaded } = useKnownRepos();
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const activeOption = useRef<HTMLDivElement>(null);

  function revealActiveOption() {
    activeOption.current?.scrollIntoView({ block: "nearest" });
  }

  useLayoutEffect(revealActiveOption, [active, open]);

  // A saved URL identifies the selection. Only edits narrow the list.
  const [filtering, setFiltering] = useState(false);
  const selectedRepo = (savedUrl ?? value).trim().toLowerCase()
    .replace(/^(?:https?:\/\/github\.com\/|git@github\.com:|ssh:\/\/git@github\.com(?::22)?\/)/, "")
    .replace(/\/$/, "").replace(/\.git$/, "");
  const shown = filtering ? filterRepos(groups, value) : groups;
  const flat = shown.flatMap((g) => g.repos);
  const none = loaded && groups.length === 0;

  function pick(repo: string) {
    // Only an explicit row choice can restore the original transport.
    onValueChange(savedUrl && repo.toLowerCase() === selectedRepo ? savedUrl : repo);
    setOpen(false);
    setActive(-1);
  }

  function onKeyDown(e: React.KeyboardEvent<HTMLInputElement>) {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      if (flat.length === 0) return;
      e.preventDefault();
      setOpen(true);
      const step = e.key === "ArrowDown" ? 1 : -1;
      setActive((i) => (i < 0 && step < 0 ? flat.length - 1 : (i + step + flat.length) % flat.length));
    } else if (e.key === "Enter" && open && active >= 0 && flat[active]) {
      e.preventDefault();
      pick(flat[active]);
    } else if (e.key === "Escape" && open) {
      e.stopPropagation();
      setOpen(false);
      setActive(-1);
    }
  }

  let index = -1;
  return (
    <div className={cn("relative", className)}>
      <div className="relative">
        <Github
          size={13}
          className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-[var(--color-faint)]"
        />
        <Input
          {...props}
          value={value}
          onChange={(e) => {
            setFiltering(true);
            onValueChange(e.target.value);
            setOpen(true);
            setActive(-1);
          }}
          onFocus={() => {
            setFiltering(false);
            setActive(-1);
            setOpen(true);
          }}
          onBlur={() => setOpen(false)}
          onKeyDown={onKeyDown}
          role="combobox"
          aria-expanded={open}
          aria-controls={listId}
          aria-autocomplete="list"
          aria-activedescendant={active >= 0 ? `${listId}-${active}` : undefined}
          spellCheck={false}
          autoComplete="off"
          className="pl-7 font-mono text-[12px]"
        />
      </div>
      {open && (flat.length > 0 || none) && (
        <div
          id={listId}
          role="listbox"
          // The opening animation scales the list during the first key press.
          onAnimationEnd={revealActiveOption}
          aria-label="Repositories of your GitHub"
          // Keeps the focus in the input while a row is clicked.
          onMouseDown={(e) => e.preventDefault()}
          className="absolute left-0 right-0 z-40 mt-1 max-h-64 animate-pop overflow-y-auto rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-overlay)] p-1 [box-shadow:inset_0_1px_0_0_#ffffff10,var(--shadow-pop)]"
        >
          {shown.map((g) => (
            <div key={g.account} role="group" aria-label={g.account}>
              <div className="px-2 pb-1 pt-1.5 text-[11px] font-medium text-[var(--color-faint)]">{g.account}</div>
              {g.repos.map((repo) => {
                index += 1;
                const i = index;
                const selected = repo.toLowerCase() === selectedRepo;
                return (
                  <div
                    key={repo}
                    ref={i === active ? activeOption : null}
                    id={`${listId}-${i}`}
                    role="option"
                    aria-selected={selected}
                    onClick={() => pick(repo)}
                    onMouseMove={() => setActive(i)}
                    className={cn(
                      "flex cursor-pointer items-center gap-2 rounded-[var(--radius-sm)] px-2 py-1.5 text-[13px] text-[var(--color-fg)]",
                      i === active && "bg-[var(--color-elevated)]",
                    )}
                  >
                    <span className="flex-1 truncate">
                      <span className="text-[var(--color-muted)]">{repo.slice(0, repo.indexOf("/") + 1)}</span>
                      {repo.slice(repo.indexOf("/") + 1)}
                    </span>
                    {selected && <Check size={14} className="shrink-0 text-[var(--color-accent)]" />}
                  </div>
                );
              })}
            </div>
          ))}
          {none && (
            <p className="px-2 py-1.5 text-[12px] leading-relaxed text-[var(--color-muted)]">
              Type owner/name or a git URL. To pick from your repositories,{" "}
              <Link
                to={path("/settings?tab=integrations")}
                className="text-[var(--color-accent)] hover:underline"
              >
                connect GitHub
              </Link>
              .
            </p>
          )}
        </div>
      )}
    </div>
  );
}
