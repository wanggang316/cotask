import { cn } from "@/lib/cn";

/**
 * The cotask mark: six tiles laid out as a kanban board (columns of 3, 2 and 1
 * cards). It shares the tile grid of its sibling product Codans, recoloured in
 * the deep-blue accent, with one coral card carried over from the old mark.
 * Keep it in step with public/favicon.svg and the iOS AppIcon.
 */
const TILES = [
  { x: 0, y: 0, fill: "#1a3a9c" },
  { x: 0, y: 118, fill: "#1d4ed8" },
  { x: 0, y: 236, fill: "#3b6fe0" },
  { x: 118, y: 0, fill: "#1d4ed8" },
  { x: 118, y: 118, fill: "#7ea6f5" },
  { x: 236, y: 0, fill: "#e88a61" },
];

export function LogoMark({
  size = 24,
  className,
  glow = false,
}: {
  size?: number;
  className?: string;
  glow?: boolean;
}) {
  return (
    <span
      className={cn("relative inline-flex shrink-0", className)}
      style={{ width: size, height: size }}
    >
      {glow && (
        <span
          aria-hidden
          className="absolute inset-0 -z-10 rounded-[28%] blur-md"
          style={{ background: "var(--color-accent)", opacity: 0.35 }}
        />
      )}
      <svg
        width={size}
        height={size}
        viewBox="-10 -10 362 362"
        fill="none"
        role="img"
        aria-label="Cotask"
      >
        {TILES.map((t) => (
          <rect
            key={`${t.x}-${t.y}`}
            x={t.x}
            y={t.y}
            width="106"
            height="106"
            rx="18"
            fill={t.fill}
          />
        ))}
      </svg>
    </span>
  );
}

/**
 * Horizontal lockup: mark + the editorial Fraunces wordmark.
 */
export function Logo({
  size = 24,
  className,
  wordmarkClassName,
  glow = false,
}: {
  size?: number;
  className?: string;
  wordmarkClassName?: string;
  glow?: boolean;
}) {
  return (
    <span className={cn("inline-flex items-center gap-2", className)}>
      <LogoMark size={size} glow={glow} />
      <span
        className={cn(
          "font-display font-medium tracking-tight text-[var(--color-fg-strong)]",
          wordmarkClassName,
        )}
        style={{ fontSize: size * 0.72 }}
      >
        Cotask
      </span>
    </span>
  );
}
