import { useState } from "react";
import type { EventWait, Wakeup, WakeupInput } from "@cotask/core";
import { AlarmClock, Eye, Radio, X } from "lucide-react";
import { Button } from "@/components/ui/Button";
import { Input, Textarea } from "@/components/ui/Field";
import {
  useCancelWakeup,
  useCreateWakeup,
  useWakeups,
} from "@/hooks/scheduleQueries";
import { useCancelTaskWait, useTaskWaits } from "@/hooks/roomQueries";
import { browserZone, describeCron, formatInZone } from "@/lib/schedule";

type When = "10m" | "1h" | "tomorrow" | "at" | "repeat";

const WHEN: { value: When; label: string }[] = [
  { value: "10m", label: "In 10 minutes" },
  { value: "1h", label: "In 1 hour" },
  { value: "tomorrow", label: "Tomorrow at 09:00" },
  { value: "at", label: "At a time…" },
  { value: "repeat", label: "Repeat until a date…" },
];

type Repeat = "daily" | "weekdays" | "hourly";

const REPEAT: { value: Repeat; label: string }[] = [
  { value: "daily", label: "Every day" },
  { value: "weekdays", label: "Weekdays (Mon–Fri)" },
  { value: "hourly", label: "Every hour" },
];

const SET_BY: Record<string, string> = {
  owner: "the owner",
  agent: "an agent",
  bot: "the bot",
};

const pad = (n: number) => String(n).padStart(2, "0");

/** A date as the value of a date input, in the local time of the browser. */
function dateValue(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/** A time as the value of a datetime-local input. */
function dateTimeValue(d: Date): string {
  return `${dateValue(d)}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function repeatCron(repeat: Repeat, time: string): string {
  const [h, m] = time.split(":").map((v) => Number(v) || 0);
  switch (repeat) {
    case "daily":
      return `${m} ${h} * * *`;
    case "weekdays":
      return `${m} ${h} * * 1-5`;
    case "hourly":
      return `${m} * * * *`;
  }
}

/** The request of the form, or an error to show. */
function wakeupInput(
  when: When,
  at: string,
  repeat: Repeat,
  time: string,
  until: string,
): WakeupInput | string {
  const now = new Date();
  const timezone = browserZone();
  switch (when) {
    case "10m":
      return {
        at: new Date(now.getTime() + 10 * 60_000).toISOString(),
        timezone,
      };
    case "1h":
      return {
        at: new Date(now.getTime() + 60 * 60_000).toISOString(),
        timezone,
      };
    case "tomorrow": {
      const d = new Date(now);
      d.setDate(d.getDate() + 1);
      d.setHours(9, 0, 0, 0);
      return { at: d.toISOString(), timezone };
    }
    case "at": {
      const d = new Date(at);
      if (!at || Number.isNaN(d.getTime())) return "Pick a time.";
      if (d <= now) return "Pick a time in the future.";
      return { at: d.toISOString(), timezone };
    }
    case "repeat": {
      const end = new Date(`${until}T23:59:59`);
      if (!until || Number.isNaN(end.getTime())) return "Pick the last day.";
      return {
        cron: repeatCron(repeat, time),
        timezone,
        until: end.toISOString(),
      };
    }
  }
}

/**
 * The wakeups of the task: times at which the owner comes back to the task
 * with an instruction. A person sets one here; the owner sets its own from a
 * turn with the CLI. They end with the task.
 */
export function RoomWakeups({ taskId }: { taskId: string }) {
  const wakeups = useWakeups(taskId);
  const waits = useTaskWaits(taskId);
  const create = useCreateWakeup(taskId);
  const cancel = useCancelWakeup(taskId);
  const cancelWait = useCancelTaskWait(taskId);
  const [adding, setAdding] = useState(false);
  const [when, setWhen] = useState<When>("1h");
  const [at, setAt] = useState(() =>
    dateTimeValue(new Date(Date.now() + 2 * 3600_000)),
  );
  const [repeat, setRepeat] = useState<Repeat>("weekdays");
  const [time, setTime] = useState("09:00");
  const [until, setUntil] = useState(() =>
    dateValue(new Date(Date.now() + 7 * 86400_000)),
  );
  const [instruction, setInstruction] = useState("");
  const [formError, setFormError] = useState("");

  const list = wakeups.data ?? [];
  const waitList = waits.data ?? [];

  function close() {
    setAdding(false);
    setInstruction("");
    setFormError("");
    create.reset();
  }

  function submit() {
    if (create.isPending) return;
    const input = wakeupInput(when, at, repeat, time, until);
    if (typeof input === "string") {
      setFormError(input);
      return;
    }
    setFormError("");
    create.mutate(
      { ...input, instruction: instruction.trim() },
      { onSuccess: close },
    );
  }

  return (
    <section aria-label="Wakeups" className="flex flex-col gap-1">
      <div className="flex items-center gap-2">
        {list.length > 0 && (
          <span className="text-[10.5px] font-semibold uppercase tracking-[0.07em] text-[var(--color-faint)]">
            Wakeups
          </span>
        )}
        {!adding && (
          <button
            onClick={() => setAdding(true)}
            title="Bring the owner back to this task at a time"
            className="inline-flex items-center gap-1 text-[11.5px] text-[var(--color-faint)] transition-colors hover:text-[var(--color-fg)] focus-ring"
          >
            <AlarmClock size={12} /> Set a wakeup
          </button>
        )}
      </div>
      {(list.length > 0 || waitList.length > 0) && (
        <ul className="max-h-[140px] divide-y divide-[var(--color-hairline)] overflow-y-auto rounded-[var(--radius-md)] border border-[var(--color-hairline)]">
          {list.map((w, i) => (
            <WakeupRow
              key={w.id}
              wakeup={w}
              index={i + 1}
              busy={cancel.isPending}
              onCancel={() => cancel.mutate(w.id)}
            />
          ))}
          {waitList.map((ew) => (
            <EventWaitRow
              key={ew.id}
              wait={ew}
              busy={cancelWait.isPending}
              onCancel={() => cancelWait.mutate(ew.id)}
            />
          ))}
        </ul>
      )}
      {adding && (
        <form
          aria-label="New wakeup"
          className="flex flex-col gap-1.5 rounded-[var(--radius-md)] border border-[var(--color-hairline)] p-2"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
          onKeyDown={(e) => {
            if (e.key === "Escape") close();
          }}
        >
          <div className="flex flex-wrap items-center gap-1.5">
            <select
              aria-label="When"
              value={when}
              onChange={(e) => setWhen(e.target.value as When)}
              className="h-7 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[12px] text-[var(--color-fg)] focus-ring"
            >
              {WHEN.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
            {when === "at" && (
              <Input
                type="datetime-local"
                aria-label="Time of the wakeup"
                value={at}
                onChange={(e) => setAt(e.target.value)}
                className="h-7 w-auto text-[12px]"
              />
            )}
            {when === "repeat" && (
              <>
                <select
                  aria-label="Repeat"
                  value={repeat}
                  onChange={(e) => setRepeat(e.target.value as Repeat)}
                  className="h-7 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[12px] text-[var(--color-fg)] focus-ring"
                >
                  {REPEAT.map((o) => (
                    <option key={o.value} value={o.value}>
                      {o.label}
                    </option>
                  ))}
                </select>
                <Input
                  type="time"
                  aria-label="Time of day"
                  value={time}
                  onChange={(e) => setTime(e.target.value)}
                  className="h-7 w-[92px] text-[12px]"
                />
                <span className="text-[11.5px] text-[var(--color-faint)]">
                  until
                </span>
                <Input
                  type="date"
                  aria-label="Last day"
                  value={until}
                  onChange={(e) => setUntil(e.target.value)}
                  className="h-7 w-auto text-[12px]"
                />
              </>
            )}
          </div>
          <Textarea
            autoFocus
            rows={2}
            value={instruction}
            onChange={(e) => setInstruction(e.target.value)}
            placeholder="What should the owner check or do then?"
            aria-label="Instruction"
            className="text-[12.5px]"
          />
          <div className="flex items-center gap-1.5">
            <Button
              type="submit"
              variant="primary"
              size="sm"
              disabled={create.isPending}
            >
              Set
            </Button>
            <Button type="button" variant="ghost" size="sm" onClick={close}>
              Cancel
            </Button>
            <span className="ml-auto text-[11px] text-[var(--color-faint)]">
              {browserZone()}
            </span>
          </div>
        </form>
      )}
      {(formError || create.error || cancel.error) && (
        <p className="text-[12px] text-[var(--color-danger-fg)]">
          {formError || (create.error ?? cancel.error)?.message}
        </p>
      )}
    </section>
  );
}

function WakeupRow({
  wakeup: w,
  index,
  busy,
  onCancel,
}: {
  wakeup: Wakeup;
  index: number;
  busy: boolean;
  onCancel: () => void;
}) {
  const repeat = w.cron
    ? `${describeCron(w.cron)} until ${formatInZone(w.until, w.timezone)}`
    : "";
  const by = SET_BY[w.createdRole];
  return (
    <li className="flex items-center gap-2 px-2.5 py-1.5 text-[12px]">
      <AlarmClock size={12} className="shrink-0 text-[var(--color-faint)]" />
      <span className="shrink-0 text-[var(--color-fg)]" title={w.timezone}>
        {formatInZone(w.nextRunAt, w.timezone)}
      </span>
      <span
        className="min-w-0 flex-1 truncate text-[var(--color-muted)]"
        title={[repeat, w.instruction].filter(Boolean).join("\n")}
      >
        {[repeat, w.instruction].filter(Boolean).join(" · ") ||
          "No instruction"}
      </span>
      {by && (
        <span className="shrink-0 text-[11px] text-[var(--color-faint)]">
          by {by}
        </span>
      )}
      <button
        onClick={onCancel}
        disabled={busy}
        aria-label={`Cancel wakeup ${index}`}
        title="Cancel"
        className="rounded-[var(--radius-sm)] p-0.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
      >
        <X size={11} />
      </button>
    </li>
  );
}

function EventWaitRow({
  wait: w,
  busy,
  onCancel,
}: {
  wait: EventWait;
  busy: boolean;
  onCancel: () => void;
}) {
  const isPR = w.kind === "watch_pr";
  const label = isPR
    ? `watch-pr (${w.attemptCount}/${w.maxAttempts})`
    : w.eventPattern;
  return (
    <li className="flex items-center gap-2 px-2.5 py-1.5 text-[12px]">
      {isPR ? (
        <Eye size={12} className="shrink-0 text-[var(--color-accent)]" />
      ) : (
        <Radio size={12} className="shrink-0 text-[var(--color-accent)]" />
      )}
      <span className="shrink-0 font-mono text-[11px] text-[var(--color-fg)]">{label}</span>
      <span className="min-w-0 flex-1 truncate text-[var(--color-muted)]" title={w.instruction}>
        {w.instruction || w.eventPattern}
      </span>
      <button
        onClick={onCancel}
        disabled={busy}
        aria-label={`Cancel event wait ${w.id}`}
        title="Cancel wait"
        className="rounded-[var(--radius-sm)] p-0.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
      >
        <X size={11} />
      </button>
    </li>
  );
}
