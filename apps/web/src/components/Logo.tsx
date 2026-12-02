import { useId } from "react";
import { cn } from "@/lib/cn";

/**
 * The cotask mark: three task cards fanned out (amber, green, blue), and the
 * front card has the two eyes of an agent — tasks that agents work on.
 * Keep it in step with public/favicon.svg, the PNG icons and og-image.png in
 * public/, and the iOS AppIcon and LogoMark images.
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
  const id = useId().replace(/[^a-zA-Z0-9_-]/g, "");
  const back = `${id}-back`;
  const middle = `${id}-middle`;
  const front = `${id}-front`;
  const shadow = `${id}-shadow`;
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
        viewBox="0 0 100 100"
        fill="none"
        role="img"
        aria-label="Cotask"
      >
        <defs>
          <linearGradient id={back} x1="0" y1="0" x2="1" y2="1">
            <stop offset="0" stopColor="#ffd34d" />
            <stop offset="1" stopColor="#ff9f1a" />
          </linearGradient>
          <linearGradient id={middle} x1="0" y1="0" x2="1" y2="1">
            <stop offset="0" stopColor="#4ade80" />
            <stop offset="1" stopColor="#10b981" />
          </linearGradient>
          <linearGradient id={front} x1="0" y1="0" x2="1" y2="1">
            <stop offset="0" stopColor="#5b9cff" />
            <stop offset="1" stopColor="#2554e8" />
          </linearGradient>
          <filter id={shadow} x="-40%" y="-40%" width="180%" height="180%">
            <feDropShadow
              dx="0"
              dy="2.5"
              stdDeviation="2.5"
              floodColor="#101030"
              floodOpacity="0.35"
            />
          </filter>
        </defs>
        <rect
          x="20"
          y="14"
          width="62"
          height="52"
          rx="12"
          fill={`url(#${back})`}
          transform="rotate(12 51 70)"
        />
        <rect
          x="18"
          y="22"
          width="62"
          height="52"
          rx="12"
          fill={`url(#${middle})`}
          filter={`url(#${shadow})`}
          transform="rotate(2 49 70)"
        />
        <g transform="rotate(-6 45 70)">
          <rect
            x="12"
            y="34"
            width="66"
            height="54"
            rx="13"
            fill={`url(#${front})`}
            filter={`url(#${shadow})`}
          />
          <rect x="28" y="51" width="9" height="17" rx="4.5" fill="#fff" />
          <rect x="53" y="51" width="9" height="17" rx="4.5" fill="#fff" />
        </g>
      </svg>
    </span>
  );
}

/**
 * Horizontal lockup: mark + the bold sans wordmark.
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
          "font-display font-bold tracking-tight text-[var(--color-fg-strong)]",
          wordmarkClassName,
        )}
        style={{ fontSize: size * 0.72 }}
      >
        Cotask
      </span>
    </span>
  );
}
