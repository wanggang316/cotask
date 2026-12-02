import type { ReactNode, SVGProps } from "react";
import { Computer, Laptop, PcCase, Server, type LucideIcon } from "lucide-react";

/** The kinds of machine that a daemon reports; anything else is generic. */
export type MachineKind =
  | "macbook"
  | "mac-mini"
  | "imac"
  | "mac-studio"
  | "mac-pro"
  | "mac"
  | "laptop"
  | "pc"
  | "server";

type IconProps = { size?: number; className?: string };

/** An icon drawn like the lucide ones: 24 units, a stroke of 2, round joins. */
function outline(paths: ReactNode) {
  return function Icon({ size = 24, className, ...rest }: IconProps & SVGProps<SVGSVGElement>) {
    return (
      <svg
        xmlns="http://www.w3.org/2000/svg"
        width={size}
        height={size}
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth={2}
        strokeLinecap="round"
        strokeLinejoin="round"
        className={className}
        aria-hidden="true"
        {...rest}
      >
        {paths}
      </svg>
    );
  };
}

/** A low, wide box with a light at the front. */
const MacMini = outline(
  <>
    <rect x="2.5" y="8.5" width="19" height="7" rx="2.5" />
    <path d="M6 18.5h12" />
    <path d="M17 12h.01" />
  </>,
);

/** A screen with a chin on a stand. */
const IMac = outline(
  <>
    <rect x="2" y="3" width="20" height="14" rx="2" />
    <path d="M2 13h20" />
    <path d="M10 17l-1 4h6l-1-4" />
  </>,
);

/** A tall square box with ports at the front. */
const MacStudio = outline(
  <>
    <rect x="4" y="5" width="16" height="14" rx="3" />
    <path d="M8 15h.01" />
    <path d="M11 15h.01" />
    <path d="M14 15h2" />
  </>,
);

/** A tower with a grille of holes. */
const MacPro = outline(
  <>
    <rect x="5" y="2" width="14" height="20" rx="2" />
    <path d="M9 6h.01M12 6h.01M15 6h.01M9 9.5h.01M12 9.5h.01M15 9.5h.01M9 13h.01M12 13h.01M15 13h.01" />
    <path d="M8 22v-1M16 22v-1" />
  </>,
);

const icons: Record<MachineKind, LucideIcon | ReturnType<typeof outline>> = {
  macbook: Laptop,
  "mac-mini": MacMini,
  imac: IMac,
  "mac-studio": MacStudio,
  "mac-pro": MacPro,
  mac: Computer,
  laptop: Laptop,
  pc: PcCase,
  server: Server,
};

const labels: Record<MachineKind, string> = {
  macbook: "MacBook",
  "mac-mini": "Mac mini",
  imac: "iMac",
  "mac-studio": "Mac Studio",
  "mac-pro": "Mac Pro",
  mac: "Mac",
  laptop: "Laptop",
  pc: "PC",
  server: "Server",
};

const osLabels: Record<string, string> = { macos: "macOS", linux: "Linux", windows: "Windows" };

function known(kind: string | undefined): kind is MachineKind {
  return !!kind && kind in icons;
}

/** What a machine is, in words: "Mac mini", "Linux server", "Windows PC". */
export function machineKindLabel(kind?: string, os?: string): string {
  const name = known(kind) ? labels[kind] : "Machine";
  const system = os ? osLabels[os] : undefined;
  // A Mac says its kind, which already says macOS.
  if (!system || (known(kind) && (kind.startsWith("mac") || kind === "imac"))) return name;
  if (!known(kind)) return `${system} machine`;
  return `${system} ${kind === "pc" ? "PC" : name.toLowerCase()}`;
}

/** The icon of a machine by its kind; a generic computer when it is not known. */
export function MachineIcon({
  kind,
  os,
  size = 15,
  className,
}: IconProps & { kind?: string; os?: string }) {
  const Icon = known(kind) ? icons[kind] : Computer;
  return (
    <span title={machineKindLabel(kind, os)} className="inline-flex shrink-0">
      <Icon size={size} className={className} />
    </span>
  );
}
