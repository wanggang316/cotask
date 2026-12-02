import {
  AlarmClock,
  AppWindow,
  Archive,
  Atom,
  Ban,
  Bell,
  Bike,
  Binoculars,
  Bird,
  BookOpen,
  Bookmark,
  Layers,
  Braces,
  Briefcase,
  Bug,
  Building2,
  CalendarDays,
  Camera,
  Car,
  ChartColumn,
  ChartLine,
  Clipboard,
  Clock,
  Cloud,
  CodeXml,
  Coffee,
  Cpu,
  CreditCard,
  Crown,
  Database,
  DollarSign,
  Dumbbell,
  Eraser,
  Eye,
  File,
  FileText,
  Film,
  Flag,
  Flame,
  FlaskConical,
  Folder,
  Gamepad2,
  Gem,
  Gift,
  GitBranch,
  Globe,
  GraduationCap,
  Hammer,
  Hand,
  Hash,
  Headphones,
  Heart,
  HeartPulse,
  House,
  IdCard,
  Image,
  Inbox,
  Key,
  Keyboard,
  Landmark,
  LayoutGrid,
  Leaf,
  Library,
  Lightbulb,
  Link,
  ListChecks,
  Lock,
  Mail,
  Map,
  MapPin,
  Megaphone,
  MessageCircle,
  Mic,
  Monitor,
  Moon,
  MoonStar,
  Mountain,
  Music,
  Network,
  Newspaper,
  Package,
  Paintbrush,
  Palette,
  PawPrint,
  PenLine,
  Percent,
  PersonStanding,
  Phone,
  Pill,
  Pin,
  Plane,
  Pointer,
  Printer,
  Puzzle,
  Ruler,
  Scale,
  ScanEye,
  Send,
  Server,
  Shapes,
  ShieldCheck,
  ShoppingCart,
  Signpost,
  Smartphone,
  Smile,
  Sparkles,
  SquareTerminal,
  Star,
  StickyNote,
  Store,
  Sun,
  Sunrise,
  Table,
  Tag,
  Target,
  TestTubes,
  Thermometer,
  ThumbsUp,
  Ticket,
  Timer,
  TreePine,
  Trophy,
  Truck,
  Type,
  Umbrella,
  Users,
  Video,
  Volume2,
  Wifi,
  Wrench,
  Zap,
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
  folder: Folder,
  file: File,
  note: StickyNote,
  database: Database,
  terminal: SquareTerminal,
  braces: Braces,
  git: GitBranch,
  cpu: Cpu,
  browser: AppWindow,
  monitor: Monitor,
  keyboard: Keyboard,
  printer: Printer,
  wifi: Wifi,
  link: Link,
  apps: LayoutGrid,
  table: Table,
  org: Network,
  trend: ChartLine,
  lab: FlaskConical,
  atom: Atom,
  idea: Lightbulb,
  tools: Wrench,
  hammer: Hammer,
  ruler: Ruler,
  layers: Layers,
  shapes: Shapes,
  puzzle: Puzzle,
  brush: Paintbrush,
  pen: PenLine,
  eraser: Eraser,
  text: Type,
  image: Image,
  camera: Camera,
  video: Video,
  film: Film,
  music: Music,
  mic: Mic,
  volume: Volume2,
  education: GraduationCap,
  library: Library,
  newspaper: Newspaper,
  bookmark: Bookmark,
  tag: Tag,
  checklist: ListChecks,
  clipboard: Clipboard,
  inbox: Inbox,
  archive: Archive,
  mail: Mail,
  chat: MessageCircle,
  phone: Phone,
  send: Send,
  bell: Bell,
  contact: IdCard,
  smile: Smile,
  like: ThumbsUp,
  heart: Heart,
  health: HeartPulse,
  pill: Pill,
  fitness: Dumbbell,
  bike: Bike,
  eye: Eye,
  explore: Binoculars,
  scan: ScanEye,
  lock: Lock,
  key: Key,
  legal: Scale,
  bank: Landmark,
  building: Building2,
  store: Store,
  cart: ShoppingCart,
  dollar: DollarSign,
  percent: Percent,
  hash: Hash,
  ticket: Ticket,
  gift: Gift,
  trophy: Trophy,
  crown: Crown,
  gem: Gem,
  flag: Flag,
  pin: Pin,
  location: MapPin,
  map: Map,
  signpost: Signpost,
  plane: Plane,
  car: Car,
  truck: Truck,
  clock: Clock,
  timer: Timer,
  alarm: AlarmClock,
  bolt: Zap,
  flame: Flame,
  sun: Sun,
  sunrise: Sunrise,
  moon: Moon,
  night: MoonStar,
  umbrella: Umbrella,
  temperature: Thermometer,
  leaf: Leaf,
  tree: TreePine,
  mountain: Mountain,
  bird: Bird,
  paw: PawPrint,
  coffee: Coffee,
  hand: Hand,
  tap: Pointer,
  accessibility: PersonStanding,
};

export const DEFAULT_PROJECT_COLOR = "#8a92a3";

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

/**
 * The mark of a project on a rounded square of a light tint of its color, as
 * in the list of the projects.
 */
export function ProjectTile({
  project,
  size = 28,
  className,
}: {
  project: { color?: string | null; icon?: string | null };
  /** The side of the square. */
  size?: number;
  className?: string;
}) {
  const color = project.color || DEFAULT_PROJECT_COLOR;
  return (
    <span
      aria-hidden
      className={cn("flex shrink-0 items-center justify-center", className)}
      style={{
        width: size,
        height: size,
        borderRadius: Math.round(size * 0.28),
        backgroundColor: `color-mix(in srgb, ${color} 15%, transparent)`,
      }}
    >
      <ProjectIcon
        project={project}
        size={Math.round(size * 0.55)}
        dotClassName="h-[38%] w-[38%] rounded-full"
      />
    </span>
  );
}

/** The colors that a project can take. */
export const PROJECT_SWATCHES = [
  "#2f62f0",
  "#f2704a",
  "#5b8bff",
  "#22b573",
  "#f59e1b",
  "#eab308",
  "#8b5cf6",
  "#14b8a6",
  "#ec4899",
  "#8a92a3",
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
    <div
      className="grid max-h-60 grid-cols-8 gap-1 overflow-y-auto overscroll-contain pr-1"
      role="radiogroup"
      aria-label="Icon"
    >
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
