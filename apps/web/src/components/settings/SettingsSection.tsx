import type { ReactNode } from "react";
import { useLocation, type Location } from "react-router-dom";
import { useTeamPath } from "@/team/TeamScope";

/** The state of the location that opens Settings: the page behind the dialog. */
export interface SettingsLocationState {
  background?: Location;
}

/**
 * The target of a link that opens Settings at a section, over the current
 * page: pass it to navigate() or spread it on a <Link>.
 */
export function useSettingsLink(): (tab?: string) => {
  to: string;
  state: SettingsLocationState;
} {
  const location = useLocation();
  const path = useTeamPath();
  return (tab) => ({
    to: path(tab ? `/settings?tab=${tab}` : "/settings"),
    state: { background: location },
  });
}

/** The heading of a section: a title, a line on what it is for, a rule. */
export function SectionHeader({
  title,
  description,
  action,
}: {
  title: string;
  description: string;
  /** A button on the right, such as "New agent". */
  action?: ReactNode;
}) {
  return (
    <header className="mb-6 flex items-start justify-between gap-4 border-b border-[var(--color-hairline)] pb-5">
      <div className="min-w-0">
        <h1 className="text-[18px] font-semibold tracking-tight text-[var(--color-fg-strong)]">
          {title}
        </h1>
        <p className="mt-1 text-[13px] leading-relaxed text-[var(--color-muted)]">
          {description}
        </p>
      </div>
      {action && <div className="shrink-0">{action}</div>}
    </header>
  );
}

/** A sub-heading inside a section. */
export function SubHeader({ title, description }: { title: string; description?: string }) {
  return (
    <div className="mb-3">
      <h2 className="text-[14px] font-semibold text-[var(--color-fg-strong)]">{title}</h2>
      {description && (
        <p className="mt-0.5 text-[12.5px] leading-relaxed text-[var(--color-muted)]">
          {description}
        </p>
      )}
    </div>
  );
}
