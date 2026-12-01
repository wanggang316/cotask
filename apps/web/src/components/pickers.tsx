import {
  PRIORITY_LIST,
  STATUS_LIST,
  STATUS_META,
  PRIORITY_META,
  type Label,
  type Priority,
  type Project,
  type ProjectState,
  type TaskStatus,
  type User,
} from "@cotask/core";
import { ChevronDown } from "lucide-react";
import { Dropdown, DropdownItem } from "./ui/Dropdown";
import { StatusIcon } from "./StatusIcon";
import { PriorityIcon } from "./PriorityIcon";
import { Avatar } from "./Avatar";
import { cn } from "@/lib/cn";

const triggerCls =
  "inline-flex h-7 items-center gap-1.5 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2.5 text-[13px] text-[var(--color-fg)] transition-colors hover:border-[var(--color-line-strong)] hover:bg-[var(--color-elevated)] focus-ring";

export function StatusPicker({
  value,
  onChange,
}: {
  value: TaskStatus;
  onChange: (s: TaskStatus) => void;
}) {
  return (
    <Dropdown
      trigger={
        <button type="button" className={triggerCls}>
          <StatusIcon status={value} />
          <span>{STATUS_META[value].label}</span>
          <ChevronDown size={13} className="text-[var(--color-faint)]" />
        </button>
      }
    >
      {(close) =>
        STATUS_LIST.map((s) => (
          <DropdownItem
            key={s.value}
            selected={s.value === value}
            onClick={() => {
              onChange(s.value);
              close();
            }}
          >
            <span className="flex items-center gap-2">
              <StatusIcon status={s.value} />
              {s.label}
            </span>
          </DropdownItem>
        ))
      }
    </Dropdown>
  );
}

/** Picks one of the states of a project. */
export function StatePicker({
  value,
  states,
  onChange,
  align,
}: {
  value: string | null;
  states: ProjectState[];
  onChange: (s: ProjectState) => void;
  align?: "left" | "right";
}) {
  const current = states.find((s) => s.id === value) ?? null;
  return (
    <Dropdown
      align={align}
      trigger={
        <button type="button" className={triggerCls}>
          <StatusIcon status={current?.category ?? "backlog"} />
          <span>{current?.name ?? "State"}</span>
          <ChevronDown size={13} className="text-[var(--color-faint)]" />
        </button>
      }
    >
      {(close) =>
        states.map((s) => (
          <DropdownItem
            key={s.id}
            selected={s.id === value}
            onClick={() => {
              onChange(s);
              close();
            }}
          >
            <span className="flex items-center gap-2">
              <StatusIcon status={s.category} />
              {s.name}
            </span>
          </DropdownItem>
        ))
      }
    </Dropdown>
  );
}

export function PriorityPicker({
  value,
  onChange,
}: {
  value: Priority;
  onChange: (p: Priority) => void;
}) {
  return (
    <Dropdown
      trigger={
        <button type="button" className={triggerCls}>
          <PriorityIcon priority={value} />
          <span>{PRIORITY_META[value].label}</span>
          <ChevronDown size={13} className="text-[var(--color-faint)]" />
        </button>
      }
    >
      {(close) =>
        PRIORITY_LIST.map((p) => (
          <DropdownItem
            key={p.value}
            selected={p.value === value}
            onClick={() => {
              onChange(p.value);
              close();
            }}
          >
            <span className="flex items-center gap-2">
              <PriorityIcon priority={p.value} />
              {p.label}
            </span>
          </DropdownItem>
        ))
      }
    </Dropdown>
  );
}

export function ProjectPicker({
  value,
  projects,
  onChange,
}: {
  value: string | null;
  projects: Project[];
  onChange: (id: string | null) => void;
}) {
  const active = projects.filter((p) => p.status === "active");
  const current = projects.find((p) => p.id === value) ?? null;
  return (
    <Dropdown
      trigger={
        <button type="button" className={triggerCls}>
          {current ? (
            <span
              className="h-2.5 w-2.5 rounded-full"
              style={{ backgroundColor: current.color || "#8b8178" }}
            />
          ) : (
            <span className="h-2.5 w-2.5 rounded-full border border-[var(--color-faint)]" />
          )}
          <span className="truncate max-w-[140px]">
            {current ? current.name : "No project"}
          </span>
          <ChevronDown size={13} className="text-[var(--color-faint)]" />
        </button>
      }
    >
      {(close) => (
        <>
          <DropdownItem
            selected={value === null}
            onClick={() => {
              onChange(null);
              close();
            }}
          >
            No project
          </DropdownItem>
          {active.map((p) => (
            <DropdownItem
              key={p.id}
              selected={p.id === value}
              onClick={() => {
                onChange(p.id);
                close();
              }}
            >
              <span className="flex items-center gap-2">
                <span
                  className="h-2.5 w-2.5 rounded-full"
                  style={{ backgroundColor: p.color || "#8b8178" }}
                />
                {p.name}
              </span>
            </DropdownItem>
          ))}
        </>
      )}
    </Dropdown>
  );
}

export function AssigneePicker({
  value,
  users,
  onChange,
}: {
  value: string | null;
  users: User[];
  onChange: (id: string | null) => void;
}) {
  const current = users.find((u) => u.id === value) ?? null;
  return (
    <Dropdown
      trigger={
        <button type="button" className={triggerCls}>
          {current ? (
            <Avatar id={current.id} name={current.name} src={current.avatarUrl} size={16} />
          ) : (
            <span className="h-4 w-4 rounded-full border border-dashed border-[var(--color-faint)]" />
          )}
          <span className="truncate max-w-[120px]">
            {current ? current.name : "Unassigned"}
          </span>
          <ChevronDown size={13} className="text-[var(--color-faint)]" />
        </button>
      }
    >
      {(close) => (
        <>
          <DropdownItem
            selected={value === null}
            onClick={() => {
              onChange(null);
              close();
            }}
          >
            Unassigned
          </DropdownItem>
          {users.map((u) => (
            <DropdownItem
              key={u.id}
              selected={u.id === value}
              onClick={() => {
                onChange(u.id);
                close();
              }}
            >
              <span className="flex items-center gap-2">
                <Avatar id={u.id} name={u.name} src={u.avatarUrl} size={16} />
                {u.name}
              </span>
            </DropdownItem>
          ))}
        </>
      )}
    </Dropdown>
  );
}

export function LabelsPicker({
  value,
  labels,
  onToggle,
}: {
  value: string[];
  labels: Label[];
  onToggle: (id: string) => void;
}) {
  const count = value.length;
  return (
    <Dropdown
      trigger={
        <button type="button" className={cn(triggerCls)}>
          <span className="h-2.5 w-2.5 rounded-full bg-[var(--color-faint)]" />
          <span>{count > 0 ? `${count} label${count > 1 ? "s" : ""}` : "Labels"}</span>
          <ChevronDown size={13} className="text-[var(--color-faint)]" />
        </button>
      }
    >
      {() =>
        labels.length === 0 ? (
          <div className="px-2 py-1.5 text-[13px] text-[var(--color-faint)]">
            No labels yet
          </div>
        ) : (
          labels.map((l) => (
            <DropdownItem
              key={l.id}
              selected={value.includes(l.id)}
              onClick={() => onToggle(l.id)}
            >
              <span className="flex items-center gap-2">
                <span
                  className="h-2.5 w-2.5 rounded-full"
                  style={{ backgroundColor: l.color || "#8b8178" }}
                />
                {l.name}
              </span>
            </DropdownItem>
          ))
        )
      }
    </Dropdown>
  );
}
