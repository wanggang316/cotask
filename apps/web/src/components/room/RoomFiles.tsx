import { useState } from "react";
import type { Attachment } from "@cotask/core";
import { File as FileIcon, Film, Image as ImageIcon, X } from "lucide-react";
import { api } from "@/lib/api";
import { getToken } from "@/lib/token";
import { useDeleteAttachment } from "@/hooks/roomQueries";

/** The address of the content of a file, for an image, a video or a download. */
export function fileUrl(id: string): string {
  return api.attachments.contentUrl(id, getToken());
}

export function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10 * 1024 ? 1 : 0)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function fileKind(contentType: string): "image" | "video" | "file" {
  if (contentType.startsWith("image/")) return "image";
  if (contentType.startsWith("video/")) return "video";
  return "file";
}

export function FileKindIcon({ contentType, size = 12 }: { contentType: string; size?: number }) {
  const kind = fileKind(contentType);
  const Icon = kind === "image" ? ImageIcon : kind === "video" ? Film : FileIcon;
  return <Icon size={size} className="shrink-0 text-[var(--color-faint)]" />;
}

/** Every file of the task. A file opens in a new tab, and can be deleted. */
export function RoomFiles({ taskId, files }: { taskId: string; files: Attachment[] }) {
  const remove = useDeleteAttachment(taskId);
  const [confirming, setConfirming] = useState<string | null>(null);
  if (files.length === 0) return null;
  return (
    <section aria-label="Files" className="flex flex-col gap-1">
      <span className="text-[10.5px] font-semibold uppercase tracking-[0.07em] text-[var(--color-faint)]">
        Files
      </span>
      <ul className="flex max-h-[84px] flex-wrap gap-1.5 overflow-y-auto">
        {files.map((f) => (
          <li
            key={f.id}
            className="inline-flex max-w-full items-center gap-1.5 rounded-[var(--radius-md)] border border-[var(--color-hairline)] bg-[var(--color-bg)]/40 py-0.5 pl-2 pr-1 text-[11.5px]"
          >
            {confirming === f.id ? (
              <>
                <span className="truncate text-[var(--color-muted)]">Delete {f.name}?</span>
                <button
                  onClick={() => remove.mutate(f.id, { onSettled: () => setConfirming(null) })}
                  disabled={remove.isPending}
                  className="rounded-[var(--radius-sm)] px-1 py-0.5 font-medium text-[var(--color-danger-fg)] transition-colors hover:bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] focus-ring"
                >
                  Delete
                </button>
                <button
                  onClick={() => setConfirming(null)}
                  className="rounded-[var(--radius-sm)] px-1 py-0.5 text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
                >
                  Keep
                </button>
              </>
            ) : (
              <>
                <a
                  href={fileUrl(f.id)}
                  target="_blank"
                  rel="noreferrer"
                  title={`Open ${f.name}`}
                  className="inline-flex min-w-0 items-center gap-1.5 text-[var(--color-fg)] underline-offset-2 hover:underline focus-ring"
                >
                  <FileKindIcon contentType={f.contentType} />
                  <span className="max-w-[180px] truncate">{f.name}</span>
                </a>
                <span className="shrink-0 text-[10.5px] text-[var(--color-faint)]">{formatSize(f.size)}</span>
                <button
                  onClick={() => setConfirming(f.id)}
                  aria-label={`Delete ${f.name}`}
                  title="Delete"
                  className="rounded-[var(--radius-sm)] p-0.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
                >
                  <X size={11} />
                </button>
              </>
            )}
          </li>
        ))}
      </ul>
      {remove.error && <p className="text-[12px] text-[var(--color-danger-fg)]">{remove.error.message}</p>}
    </section>
  );
}
