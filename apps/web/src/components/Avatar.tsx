import { initials } from "@/lib/format";
import { cn } from "@/lib/cn";

/** Deterministic accent color from a string id. */
function colorFor(seed: string): string {
  const palette = ["#6e6ad8", "#d97757", "#5a82d6", "#5e9e6e", "#e5a04b", "#b06ad8"];
  let h = 0;
  for (let i = 0; i < seed.length; i++) h = (h * 31 + seed.charCodeAt(i)) >>> 0;
  return palette[h % palette.length];
}

export function Avatar({
  name,
  id,
  size = 18,
  className,
}: {
  name: string;
  id: string;
  size?: number;
  className?: string;
}) {
  return (
    <span
      title={name}
      className={cn(
        "inline-flex shrink-0 items-center justify-center rounded-full font-medium text-white",
        className,
      )}
      style={{
        width: size,
        height: size,
        backgroundColor: colorFor(id),
        fontSize: Math.round(size * 0.42),
      }}
    >
      {initials(name)}
    </span>
  );
}
