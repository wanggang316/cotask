import { PRIORITY_META, type Priority } from "@cotask/core";
import { cn } from "@/lib/cn";

interface PriorityIconProps {
  priority: Priority;
  className?: string;
  size?: number;
}

/**
 * Linear-style stacked-bars priority glyph. Urgent renders as a filled square
 * with an exclamation; the others fill 1..3 of three ascending bars; "none"
 * renders three faint dashes.
 */
export function PriorityIcon({ priority, className, size = 16 }: PriorityIconProps) {
  const meta = PRIORITY_META[priority];

  if (priority === 4) {
    return (
      <span
        title={meta.label}
        className={cn("inline-flex items-center justify-center", className)}
        style={{ width: size, height: size }}
      >
        <svg width={size} height={size} viewBox="0 0 16 16" fill="none">
          <rect x="1.5" y="1.5" width="13" height="13" rx="3" fill={meta.color} />
          <rect x="7" y="3.5" width="2" height="5.5" rx="1" fill="#fff" />
          <rect x="7" y="11" width="2" height="2" rx="1" fill="#fff" />
        </svg>
      </span>
    );
  }

  // bars filled: low=1, medium=2, high=3, none=0
  const filled = priority === 1 ? 1 : priority === 2 ? 2 : priority === 3 ? 3 : 0;
  const bars = [
    { x: 1.5, h: 5 },
    { x: 6.5, h: 9 },
    { x: 11.5, h: 13 },
  ];

  return (
    <span
      title={meta.label}
      className={cn("inline-flex items-center justify-center", className)}
      style={{ width: size, height: size }}
    >
      <svg width={size} height={size} viewBox="0 0 16 16" fill="none">
        {bars.map((b, i) => {
          const on = i < filled;
          return (
            <rect
              key={i}
              x={b.x}
              y={15 - b.h}
              width={3}
              height={b.h}
              rx={1}
              fill={on ? meta.color : "var(--color-track)"}
            />
          );
        })}
      </svg>
    </span>
  );
}
