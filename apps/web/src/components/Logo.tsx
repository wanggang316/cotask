import { useId } from "react";
import { cn } from "@/lib/cn";

/**
 * The cotask mark: a warm-coral → indigo gradient tile (fusing the Anthropic
 * and Linear palettes) carrying a confident check — the same ring/check
 * language the in-app status glyphs speak, elevated into an identity.
 */
export function LogoMark({
  size = 24,
  className,
  glow = false,
}: {
  size?: number;
  className?: string;
  glow?: boolean;
}) {
  const gid = useId();
  return (
    <span
      className={cn("relative inline-flex shrink-0", className)}
      style={{ width: size, height: size }}
    >
      {glow && (
        <span
          aria-hidden
          className="absolute inset-0 -z-10 rounded-[28%] blur-md"
          style={{
            background:
              "linear-gradient(135deg, var(--color-warm), var(--color-accent))",
            opacity: 0.55,
          }}
        />
      )}
      <svg
        width={size}
        height={size}
        viewBox="0 0 32 32"
        fill="none"
        role="img"
        aria-label="cotask"
      >
        <defs>
          <linearGradient
            id={`m-${gid}`}
            x1="2"
            y1="2"
            x2="30"
            y2="30"
            gradientUnits="userSpaceOnUse"
          >
            <stop offset="0" stopColor="#e88a61" />
            <stop offset="0.5" stopColor="#a874b6" />
            <stop offset="1" stopColor="#6e6ad8" />
          </linearGradient>
        </defs>
        <rect width="32" height="32" rx="9" fill={`url(#m-${gid})`} />
        <rect width="32" height="15" rx="9" fill="#ffffff" opacity="0.1" />
        <path
          d="M8.5 16.6 L13.6 21.7 L23.6 9.4"
          fill="none"
          stroke="#fff"
          strokeWidth="3"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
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
          "font-display font-medium lowercase tracking-tight text-[var(--color-fg-strong)]",
          wordmarkClassName,
        )}
        style={{ fontSize: size * 0.72 }}
      >
        cotask
      </span>
    </span>
  );
}
