import { useEffect, useRef } from "react";
import { ArrowUp, StopCircle } from "lucide-react";
import { useSettings } from "@/hooks/queries";
import { useChatStore } from "@/store/useChatStore";
import { cn } from "@/lib/cn";

export function Composer({
  sessionId,
  onSend,
  onCancel,
  busy,
  placeholder = "Message the agent…",
  autoFocus,
}: {
  sessionId: string;
  placeholder?: string;
  autoFocus?: boolean;
  onSend: (content: string) => void;
  onCancel?: () => void;
  busy: boolean;
}) {
  const draft = useChatStore((s) => s.drafts[sessionId] ?? "");
  const setDraft = useChatStore((s) => s.setDraft);
  const settings = useSettings();
  const sendOnEnter =
    typeof settings.data?.preferences?.chatSendOnEnter === "boolean"
      ? (settings.data.preferences.chatSendOnEnter as boolean)
      : true;
  const ref = useRef<HTMLTextAreaElement>(null);

  // Auto-grow the textarea up to a cap.
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 200)}px`;
  }, [draft]);

  function submit() {
    const content = draft.trim();
    if (!content || busy) return;
    onSend(content);
    setDraft(sessionId, "");
  }

  function onKeyDown(e: React.KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key !== "Enter") return;
    if (sendOnEnter && !e.shiftKey) {
      e.preventDefault();
      submit();
    } else if (!sendOnEnter && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      submit();
    }
  }

  return (
    <div className="border-t border-[var(--color-border)] bg-[var(--color-surface)]/70 px-4 py-3 backdrop-blur-sm">
      <div className="mx-auto flex max-w-3xl items-end gap-2 rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-panel)] px-3 py-2 shadow-[inset_0_1px_2px_#00000026] focus-within:border-[var(--color-accent)] focus-within:shadow-[inset_0_1px_2px_#00000026,0_0_0_3px_color-mix(in_srgb,var(--color-accent)_18%,transparent)]">
        <textarea
          ref={ref}
          value={draft}
          onChange={(e) => setDraft(sessionId, e.target.value)}
          onKeyDown={onKeyDown}
          rows={1}
          placeholder={placeholder}
          autoFocus={autoFocus}
          className="max-h-[200px] min-h-[24px] flex-1 resize-none bg-transparent text-[13px] leading-relaxed text-[var(--color-fg)] placeholder:text-[var(--color-faint)] outline-none"
        />
        {busy && onCancel ? (
          <button
            onClick={onCancel}
            title="Stop the running task"
            className="flex h-7 w-7 shrink-0 items-center justify-center rounded-[var(--radius-md)] border border-[var(--color-border)] text-[var(--color-danger)] transition-colors hover:bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] focus-ring"
          >
            <StopCircle size={16} />
          </button>
        ) : (
          <button
            onClick={submit}
            disabled={!draft.trim() || busy}
            title="Send"
            className={cn(
              "flex h-7 w-7 shrink-0 items-center justify-center rounded-[var(--radius-md)] text-white transition-[filter,opacity] focus-ring",
              "bg-gradient-to-b from-[var(--color-accent-hover)] to-[var(--color-accent)] shadow-[var(--shadow-sm),inset_0_1px_0_0_#ffffff33] hover:brightness-110",
              "disabled:opacity-40 disabled:pointer-events-none",
            )}
          >
            <ArrowUp size={16} />
          </button>
        )}
      </div>
      <div className="mx-auto mt-1.5 max-w-3xl px-1 text-[11px] text-[var(--color-faint)]">
        {sendOnEnter ? "Enter to send · Shift+Enter for newline" : "⌘/Ctrl+Enter to send"}
      </div>
    </div>
  );
}
