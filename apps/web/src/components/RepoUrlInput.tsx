import { useId, useMemo } from "react";
import { useGitHub } from "@/hooks/roomQueries";
import { Input } from "./ui/Field";
import { cn } from "@/lib/cn";

// The repositories that the GitHub App of the team can see, as owner/name.
// An installation with access to all repositories lists none: a person types
// the repository then.
export function useKnownRepos(): string[] {
  const github = useGitHub();
  return useMemo(() => {
    const out = new Set<string>();
    for (const inst of github.data?.installations ?? []) {
      for (const r of inst.repos) out.add(r);
    }
    return [...out].sort((a, b) => a.localeCompare(b));
  }, [github.data]);
}

// An input of a git repository: owner/name on GitHub, or an https or an ssh
// URL. It suggests the repositories of the GitHub App of the team.
export function RepoUrlInput({
  className,
  ...props
}: React.InputHTMLAttributes<HTMLInputElement>) {
  const listId = useId();
  const known = useKnownRepos();
  return (
    <>
      <Input
        {...props}
        list={known.length > 0 ? listId : undefined}
        spellCheck={false}
        autoComplete="off"
        className={cn("font-mono text-[12px]", className)}
      />
      {known.length > 0 && (
        <datalist id={listId}>
          {known.map((r) => (
            <option key={r} value={r} />
          ))}
        </datalist>
      )}
    </>
  );
}
