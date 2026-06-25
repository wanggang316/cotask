import { STATUS_META, type TaskStatus } from "@cotask/core";
import { cn } from "@/lib/cn";

interface StatusIconProps {
  status: TaskStatus;
  className?: string;
  size?: number;
}

/**
 * Linear-style status glyph: a ring whose fill encodes progress.
 * backlog = dashed empty, todo = empty, in_progress = half, done = full check,
 * canceled = full muted with slash.
 */
export function StatusIcon({ status, className, size = 14 }: StatusIconProps) {
  const meta = STATUS_META[status];
  const c = meta.color;
  const r = 6;
  const cx = 8;
  const cy = 8;

  return (
    <span
      title={meta.label}
      className={cn("inline-flex shrink-0 items-center justify-center", className)}
      style={{ width: size, height: size }}
    >
      <svg width={size} height={size} viewBox="0 0 16 16" fill="none">
        {status === "backlog" && (
          <circle
            cx={cx}
            cy={cy}
            r={r}
            stroke={c}
            strokeWidth={1.5}
            strokeDasharray="2 2"
          />
        )}
        {status === "todo" && (
          <circle cx={cx} cy={cy} r={r} stroke={c} strokeWidth={1.5} />
        )}
        {status === "in_progress" && (
          <>
            <circle cx={cx} cy={cy} r={r} stroke={c} strokeWidth={1.5} />
            <path
              d={`M ${cx} ${cy} L ${cx} ${cy - r} A ${r} ${r} 0 0 1 ${cx + r} ${cy} Z`}
              fill={c}
            />
          </>
        )}
        {status === "done" && (
          <>
            <circle cx={cx} cy={cy} r={r} fill={c} />
            <path
              d="M5.2 8.1l1.9 1.9 3.7-4"
              stroke="var(--color-bg)"
              strokeWidth={1.6}
              strokeLinecap="round"
              strokeLinejoin="round"
              fill="none"
            />
          </>
        )}
        {status === "canceled" && (
          <>
            <circle cx={cx} cy={cy} r={r} fill={c} />
            <path
              d="M5.6 5.6l4.8 4.8M10.4 5.6l-4.8 4.8"
              stroke="var(--color-bg)"
              strokeWidth={1.5}
              strokeLinecap="round"
              fill="none"
            />
          </>
        )}
      </svg>
    </span>
  );
}
