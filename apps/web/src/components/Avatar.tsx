import { initials } from "@/lib/format";
import { cn } from "@/lib/cn";

/** Deterministic accent color from a string id. */
function colorFor(seed: string): string {
  const palette = [
    "#7c78e6",
    "#d97757",
    "#6c8fe0",
    "#5fa873",
    "#e5934b",
    "#b06ad8",
    "#4aa3a3",
    "#d85a8a",
  ];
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
