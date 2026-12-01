import {
  BookOpen,
  Briefcase,
  Bug,
  CalendarDays,
  ChartColumn,
  Cloud,
  CodeXml,
  FileText,
  TestTubes,
  Gamepad2,
  Globe,
  Headphones,
  House,
  Megaphone,
  Package,
  Palette,
  Server,
  ShieldCheck,
  Smartphone,
  Sparkles,
  Star,
  Target,
  Users,
  CreditCard,
  Ban,
  type LucideIcon,
} from "lucide-react";
import { PROJECT_ICONS } from "@cotask/core";
import { cn } from "@/lib/cn";

/** The Lucide icon of each built-in project icon (PROJECT_ICONS in core). */
export const PROJECT_ICON_COMPONENTS: Record<string, LucideIcon> = {
  code: CodeXml,
  web: Globe,
  mobile: Smartphone,
  server: Server,
  cloud: Cloud,
  data: ChartColumn,
  ai: Sparkles,
  design: Palette,
  docs: FileText,
  book: BookOpen,
  research: TestTubes,
  bug: Bug,
  security: ShieldCheck,
  product: Package,
  marketing: Megaphone,
  sales: Briefcase,
  finance: CreditCard,
  support: Headphones,
  team: Users,
  calendar: CalendarDays,
  goal: Target,
  game: Gamepad2,
  home: House,
  star: Star,
};

export const DEFAULT_PROJECT_COLOR = "#8b8178";

/**
 * The mark of a project: its icon in its color, or a square of its color when
 * it has no icon. `size` is the size of the icon; `dotClassName` sizes and
 * shapes the square.
 */
export function ProjectIcon({
  project,
  size = 14,
  dotClassName = "h-2.5 w-2.5 rounded-[3px]",
  glow = false,
  className,
}: {
  project: { color?: string | null; icon?: string | null };
  size?: number;
  dotClassName?: string;
  glow?: boolean;
  className?: string;
}) {
  const color = project.color || DEFAULT_PROJECT_COLOR;
  const Icon = project.icon ? PROJECT_ICON_COMPONENTS[project.icon] : undefined;
  if (Icon) {
    return (
      <Icon
        aria-hidden
        size={size}
        strokeWidth={2.2}
        className={cn("shrink-0", className)}
        style={{ color, filter: glow ? `drop-shadow(0 0 4px ${color}66)` : undefined }}
      />
    );
  }
  return (
    <span
      aria-hidden
      className={cn("shrink-0", dotClassName, className)}
      style={{ backgroundColor: color, boxShadow: glow ? `0 0 6px ${color}66` : undefined }}
    />
  );
}

/** The colors that a project can take. */
export const PROJECT_SWATCHES = [
  "#3b6fe0",
  "#d97757",
  "#6c8fe0",
  "#5fa873",
  "#e5934b",
  "#e3c24a",
  "#b06ad8",
  "#4aa3a3",
  "#d85a8a",
  "#8b8178",
];

export function ProjectColorPicker({
  value,
  onChange,
  disabled,
}: {
  value: string;
  onChange: (color: string) => void;
  disabled?: boolean;
}) {
  return (
    <div className="flex flex-wrap gap-1.5" role="radiogroup" aria-label="Color">
      {PROJECT_SWATCHES.map((c) => {
        const selected = value.toLowerCase() === c;
        return (
          <button
            key={c}
            type="button"
            role="radio"
            aria-checked={selected}
            disabled={disabled}
            onClick={() => onChange(c)}
            className={cn(
              "h-6 w-6 rounded-full transition-transform hover:scale-110 focus-ring disabled:opacity-50",
              selected && "ring-2 ring-white/80 ring-offset-2 ring-offset-[var(--color-panel)]",
            )}
            style={{ backgroundColor: c }}
            aria-label={c}
          />
        );
      })}
    </div>
  );
}

/** A grid of the built-in icons, drawn in the color of the project. */
export function ProjectIconPicker({
  value,
  color,
  onChange,
  disabled,
}: {
  value: string;
  color: string;
  onChange: (icon: string) => void;
  disabled?: boolean;
}) {
  const options = [{ value: "", label: "No icon" }, ...PROJECT_ICONS];
  return (
    <div className="grid grid-cols-8 gap-1" role="radiogroup" aria-label="Icon">
      {options.map((o) => {
        const Icon = o.value ? PROJECT_ICON_COMPONENTS[o.value] : Ban;
        const selected = value === o.value;
        return (
          <button
            key={o.value || "none"}
            type="button"
            role="radio"
            aria-checked={selected}
            aria-label={o.label}
            title={o.label}
            disabled={disabled}
            onClick={() => onChange(o.value)}
            className={cn(
              "flex aspect-square items-center justify-center rounded-[var(--radius-md)] border transition-colors focus-ring disabled:opacity-50",
              selected
                ? "border-[var(--color-accent)] bg-[var(--color-elevated)]"
                : "border-transparent hover:bg-[var(--color-elevated)]/70",
            )}
          >
            <Icon
              size={16}
              strokeWidth={2.1}
              style={{ color: o.value ? color || DEFAULT_PROJECT_COLOR : "var(--color-faint)" }}
            />
          </button>
        );
      })}
    </div>
  );
}
