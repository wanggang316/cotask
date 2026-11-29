import { useState } from "react";
import { Ban, Link2 } from "lucide-react";
import type { JoinLink, JoinLinkRole } from "@cotask/core";
import { useCreateJoinLink, useDisableJoinLink, useJoinLinks } from "@/hooks/teamQueries";
import { formatDueDate } from "@/lib/format";
import { Button } from "@/components/ui/Button";
import { CopyButton } from "@/components/ui/CopyButton";
import { FieldLabel, Input } from "@/components/ui/Field";

const selectClass =
  "h-8 w-full rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[12.5px] text-[var(--color-fg)] outline-none transition-[border-color] focus:border-[var(--color-accent)]";

/** The choices of expiry, in days; 0 never expires. */
const EXPIRY_DAYS = [
  { days: 1, label: "1 day" },
  { days: 7, label: "7 days" },
  { days: 30, label: "30 days" },
  { days: 0, label: "Never" },
];

/** The URL of the page of the link in this web app. */
export function joinURL(code: string): string {
  return `${window.location.origin}/join/${code}`;
}

/** Why the link no longer works, or null when it works. */
function inactiveReason(link: JoinLink, now = Date.now()): string | null {
  if (link.disabledAt) return "Disabled";
  if (link.expiresAt && new Date(link.expiresAt).getTime() <= now) return "Expired";
  if (link.maxUses !== null && link.useCount >= link.maxUses) return "Used up";
  return null;
}

function CreateJoinLink() {
  const create = useCreateJoinLink();
  const [role, setRole] = useState<JoinLinkRole>("member");
  const [days, setDays] = useState(7);
  const [maxUses, setMaxUses] = useState("");

  return (
    <form
      className="grid grid-cols-[1fr_1fr_1fr_auto] items-end gap-3 px-4 py-3"
      onSubmit={(e) => {
        e.preventDefault();
        const uses = Number.parseInt(maxUses, 10);
        create.mutate(
          {
            role,
            expiresAt: days > 0 ? new Date(Date.now() + days * 86_400_000).toISOString() : undefined,
            maxUses: Number.isFinite(uses) && uses > 0 ? uses : undefined,
          },
          { onSuccess: () => setMaxUses("") },
        );
      }}
    >
      <div>
        <FieldLabel>Role</FieldLabel>
        <select
          aria-label="Role of the link"
          className={selectClass}
          value={role}
          onChange={(e) => setRole(e.target.value as JoinLinkRole)}
        >
          <option value="member">Member</option>
          <option value="admin">Admin</option>
        </select>
      </div>
      <div>
        <FieldLabel>Expires after</FieldLabel>
        <select
          aria-label="Expiry of the link"
          className={selectClass}
          value={days}
          onChange={(e) => setDays(Number(e.target.value))}
        >
          {EXPIRY_DAYS.map((d) => (
            <option key={d.days} value={d.days}>
              {d.label}
            </option>
          ))}
        </select>
      </div>
      <div>
        <FieldLabel>Most uses</FieldLabel>
        <Input
          aria-label="Most uses of the link"
          type="number"
          min={1}
          value={maxUses}
          placeholder="No limit"
          onChange={(e) => setMaxUses(e.target.value)}
        />
      </div>
      <Button type="submit" variant="secondary" size="sm" className="h-8" disabled={create.isPending}>
        <Link2 size={13} /> Create link
      </Button>
      {create.error && (
        <p className="col-span-4 text-[12px] text-[var(--color-danger-fg)]">{create.error.message}</p>
      )}
    </form>
  );
}

function JoinLinkRow({ link }: { link: JoinLink }) {
  const disable = useDisableJoinLink();
  const reason = inactiveReason(link);
  const uses = link.maxUses === null ? `${link.useCount} uses` : `${link.useCount} of ${link.maxUses} uses`;
  const expires = link.expiresAt ? `expires ${formatDueDate(link.expiresAt)}` : "never expires";

  return (
    <div className="flex items-center gap-3 px-4 py-2.5" data-testid="join-link">
      <div className={`min-w-0 flex-1 ${reason ? "opacity-55" : ""}`}>
        <div className="truncate font-mono text-[12px] text-[var(--color-fg)]">{joinURL(link.code)}</div>
        <div className="mt-0.5 text-[12px] text-[var(--color-muted)]">
          {link.role === "admin" ? "Admin" : "Member"} · {uses} · {reason ?? expires}
        </div>
      </div>
      {!reason && (
        <>
          <CopyButton value={joinURL(link.code)} />
          <Button
            variant="ghost"
            size="sm"
            aria-label="Disable the link"
            disabled={disable.isPending}
            onClick={() => disable.mutate(link.id)}
          >
            <Ban size={13} /> Disable
          </Button>
        </>
      )}
    </div>
  );
}

/** Settings → Members: the links that let people join the team. Owners and admins only. */
export function JoinLinks() {
  const links = useJoinLinks(true);

  return (
    <div className="max-w-2xl space-y-2">
      <div>
        <div className="text-[13px] font-medium text-[var(--color-fg)]">Join links</div>
        <div className="mt-0.5 text-[12px] leading-relaxed text-[var(--color-muted)]">
          A person with a link joins the team with its role, also when sign-up is not open for the
          person's email.
        </div>
      </div>
      <div className="panel-raised divide-y divide-[var(--color-hairline)] overflow-hidden rounded-[var(--radius-xl)] border border-[var(--color-border)]">
        <CreateJoinLink />
        {(links.data ?? []).map((l) => (
          <JoinLinkRow key={l.id} link={l} />
        ))}
      </div>
    </div>
  );
}
