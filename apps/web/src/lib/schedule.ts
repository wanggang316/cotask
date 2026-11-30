/**
 * The presets of the schedule editor and their cron expressions. A trigger
 * is stored as a cron expression; the editor shows a preset when the
 * expression is one of these shapes, and the expression itself otherwise.
 */
export type Frequency = "daily" | "weekdays" | "weekly" | "hourly" | "custom";

export interface TriggerForm {
  frequency: Frequency;
  /** "HH:MM" for daily, weekdays and weekly. */
  time: string;
  /** 0 (Sunday) to 6, for weekly. */
  weekday: number;
  /** 0 to 59, for hourly. */
  minute: number;
  /** The expression of a custom trigger. */
  cron: string;
  timezone: string;
  enabled: boolean;
}

export const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

export const FREQUENCIES: { value: Frequency; label: string }[] = [
  { value: "daily", label: "Every day" },
  { value: "weekdays", label: "Weekdays (Mon–Fri)" },
  { value: "weekly", label: "Every week" },
  { value: "hourly", label: "Every hour" },
  { value: "custom", label: "Custom (cron)" },
];

/** The IANA time zone of the browser. */
export function browserZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

/** The IANA time zones the browser knows, for the picker. */
export function knownZones(): string[] {
  try {
    const intl = Intl as unknown as { supportedValuesOf?: (key: string) => string[] };
    return intl.supportedValuesOf?.("timeZone") ?? [];
  } catch {
    return [];
  }
}

const pad = (n: number) => String(n).padStart(2, "0");

export function newTrigger(timezone = browserZone()): TriggerForm {
  return { frequency: "weekdays", time: "09:00", weekday: 1, minute: 0, cron: "0 9 * * 1-5", timezone, enabled: true };
}

/** The cron expression of a trigger of the editor. */
export function toCron(t: TriggerForm): string {
  const [h, m] = (t.time || "09:00").split(":").map((v) => Number(v) || 0);
  switch (t.frequency) {
    case "daily":
      return `${m} ${h} * * *`;
    case "weekdays":
      return `${m} ${h} * * 1-5`;
    case "weekly":
      return `${m} ${h} * * ${t.weekday}`;
    case "hourly":
      return `${t.minute} * * * *`;
    default:
      return t.cron.trim();
  }
}

const num = "(\\d{1,2})";

/** The editor form of a stored trigger. */
export function fromCron(cron: string, timezone: string, enabled: boolean): TriggerForm {
  const base: TriggerForm = { ...newTrigger(timezone), cron, enabled, frequency: "custom" };
  const expr = cron.trim().replace(/\s+/g, " ");
  let m: RegExpMatchArray | null;
  const time = (h: string, min: string) => `${pad(Number(h))}:${pad(Number(min))}`;
  const ok = (h: string, min: string) => Number(h) < 24 && Number(min) < 60;
  if ((m = expr.match(new RegExp(`^${num} ${num} \\* \\* \\*$`))) && ok(m[2], m[1])) {
    return { ...base, frequency: "daily", time: time(m[2], m[1]) };
  }
  if ((m = expr.match(new RegExp(`^${num} ${num} \\* \\* 1-5$`))) && ok(m[2], m[1])) {
    return { ...base, frequency: "weekdays", time: time(m[2], m[1]) };
  }
  if ((m = expr.match(new RegExp(`^${num} ${num} \\* \\* ([0-6])$`))) && ok(m[2], m[1])) {
    return { ...base, frequency: "weekly", time: time(m[2], m[1]), weekday: Number(m[3]) };
  }
  if ((m = expr.match(new RegExp(`^${num} \\* \\* \\* \\*$`))) && Number(m[1]) < 60) {
    return { ...base, frequency: "hourly", minute: Number(m[1]) };
  }
  return base;
}

/** A trigger in words, e.g. "Weekdays at 09:00". */
export function describeCron(cron: string): string {
  const t = fromCron(cron, "UTC", true);
  switch (t.frequency) {
    case "daily":
      return `Every day at ${t.time}`;
    case "weekdays":
      return `Weekdays at ${t.time}`;
    case "weekly":
      return `${WEEKDAYS[t.weekday]}s at ${t.time}`;
    case "hourly":
      return `Every hour at :${pad(t.minute)}`;
    default:
      return cron;
  }
}

/** A time in a time zone, e.g. "Mon, Dec 1, 09:00". */
export function formatInZone(iso: string | null | undefined, timeZone?: string): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  try {
    return d.toLocaleString(undefined, {
      timeZone,
      weekday: "short",
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
    });
  } catch {
    return d.toLocaleString();
  }
}
