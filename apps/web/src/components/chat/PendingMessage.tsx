import type { OutboxItem } from "@cotask/core";
import { MyBubble } from "@/components/chat/Conversation";
import { FileKindIcon } from "@/components/room/RoomFiles";
import { cn } from "@/lib/cn";

/**
 * A message of the person that the server does not have yet (ADR 0017). It
 * shows at once; a message that surely did not arrive offers Retry, and one
 * that may have arrived checks first when retried.
 */
/** What a pending message needs of its outbox, whatever the server answers. */
type PendingActions = { readonly isSending: boolean; retry(id: string): unknown; delete(id: string): unknown };

export function PendingMessage({ item, outbox }: { item: OutboxItem; outbox: PendingActions | null }) {
  const label =
    item.status === "sending"
      ? item.files.some((f) => !f.uploadedId)
        ? "Uploading files…"
        : "Sending…"
      : item.status === "failed"
        ? "Not sent"
        : "May not have been sent";
  return (
    <MyBubble text={item.text}>
      {item.files.length > 0 && (
        <ul className="mt-1.5 flex flex-wrap justify-end gap-1.5">
          {item.files.map((f) => (
            <li
              key={f.key}
              className="inline-flex max-w-full items-center gap-1.5 rounded-[var(--radius-md)] border border-[var(--color-hairline)] px-2 py-0.5 text-[11.5px]"
            >
              <FileKindIcon contentType={f.type} />
              <span className="max-w-[180px] truncate text-[var(--color-fg)]">{f.name}</span>
            </li>
          ))}
        </ul>
      )}
      <p
        role={item.status === "sending" ? "status" : "alert"}
        className={cn(
          "mt-1 flex items-center gap-2 text-[11.5px]",
          item.status === "sending" ? "text-[var(--color-faint)]" : "text-[var(--color-danger-fg)]",
        )}
      >
        {label}
        {item.status !== "sending" && outbox && (
          <>
            <button
              type="button"
              onClick={() => void outbox.retry(item.id)}
              disabled={outbox.isSending}
              className="font-medium text-[var(--color-fg)] underline-offset-2 hover:underline focus-ring disabled:opacity-40"
            >
              Retry
            </button>
            <button
              type="button"
              onClick={() => void outbox.delete(item.id)}
              className="text-[var(--color-muted)] underline-offset-2 hover:underline focus-ring"
            >
              Delete
            </button>
          </>
        )}
      </p>
    </MyBubble>
  );
}

