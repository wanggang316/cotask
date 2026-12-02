import { useState } from "react";
import { initials } from "@/lib/format";
import { cn } from "@/lib/cn";
import { useUsers } from "@/hooks/queries";

/** Deterministic accent color from a string id. */
function colorFor(seed: string): string {
  const palette = [
    "#2f62f0",
    "#f2704a",
    "#5b8bff",
    "#22b573",
    "#f59e1b",
    "#8b5cf6",
    "#14b8a6",
    "#ec4899",
  ];
  let h = 0;
  for (let i = 0; i < seed.length; i++) h = (h * 31 + seed.charCodeAt(i)) >>> 0;
  return palette[h % palette.length];
}

/**
 * The avatar of a person: the picture when there is one, else the initials
 * on a color of the id. A picture that does not load shows the initials.
 */
export function Avatar({
  name,
  id,
  src,
  size = 18,
  className,
}: {
  name: string;
  id: string;
  /** The URL of the picture, as the avatarUrl of a user. */
  src?: string | null;
  size?: number;
  className?: string;
}) {
  const [failed, setFailed] = useState<string | null>(null);
  if (src && failed !== src) {
    return (
      <img
        src={src}
        alt={name}
        title={name}
        width={size}
        height={size}
        loading="lazy"
        // Google pictures can refuse a request with the referrer of another site.
        referrerPolicy="no-referrer"
        onError={() => setFailed(src)}
        className={cn(
          "inline-block shrink-0 rounded-full bg-[var(--color-elevated)] object-cover shadow-[inset_0_0_0_1px_#ffffff26]",
          className,
        )}
        style={{ width: size, height: size }}
      />
    );
  }
  const base = colorFor(id);
  return (
    <span
      title={name}
      className={cn(
        "inline-flex shrink-0 items-center justify-center rounded-full font-semibold text-white shadow-[inset_0_0_0_1px_#ffffff26,inset_0_1px_1px_#ffffff40]",
        className,
      )}
      style={{
        width: size,
        height: size,
        background: `linear-gradient(150deg, color-mix(in srgb, ${base} 78%, #fff 22%), ${base})`,
        fontSize: Math.round(size * 0.42),
        letterSpacing: "0.01em",
      }}
    >
      {initials(name)}
    </span>
  );
}

/**
 * The avatar of a member of the team, with the picture of the user of the
 * id. For a person of an event, which carries the id and the name only.
 */
export function UserAvatar(props: { name: string; id: string; size?: number; className?: string }) {
  const { data: users } = useUsers();
  const src = users?.find((u) => u.id === props.id)?.avatarUrl;
  return <Avatar {...props} src={src} />;
}
