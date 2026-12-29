import { useEffect, useRef } from "react";
import { ArrowUp, Square } from "lucide-react";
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

  const canSend = !!draft.trim() && !busy;

  return (
    <div className="px-4 pb-3 pt-2">
      <div className="mx-auto flex max-w-3xl items-end gap-2 rounded-[22px] border border-[var(--color-border)] bg-[var(--color-panel)] py-1.5 pl-4 pr-1.5 shadow-[var(--shadow-md)] transition-[border-color,box-shadow] focus-within:border-[color-mix(in_srgb,var(--color-accent)_55%,var(--color-border))] focus-within:shadow-[var(--shadow-md),0_0_0_3px_color-mix(in_srgb,var(--color-accent)_14%,transparent)]">
        <textarea
          ref={ref}
          value={draft}
          onChange={(e) => setDraft(sessionId, e.target.value)}
          onKeyDown={onKeyDown}
          rows={1}
          placeholder={placeholder}
          autoFocus={autoFocus}
          className="max-h-[200px] min-h-[24px] flex-1 resize-none self-center bg-transparent py-1 text-[13.5px] leading-relaxed text-[var(--color-fg)] placeholder:text-[var(--color-faint)] outline-none"
        />
        {busy && onCancel ? (
          <button
            key="stop"
            type="button"
            onClick={onCancel}
            title="Stop the running task"
            aria-label="Stop"
            className="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-[var(--color-danger)] text-white transition-[filter] hover:brightness-110 focus-ring"
          >
            <Square size={12} fill="currentColor" />
          </button>
        ) : (
          <button
            key="send"
            type="button"
            onClick={submit}
            disabled={!canSend}
            title="Send"
            aria-label="Send"
            className={cn(
              "flex h-8 w-8 shrink-0 items-center justify-center rounded-full transition-colors focus-ring",
              canSend
                ? "bg-[var(--color-accent)] text-white hover:bg-[var(--color-accent-hover)]"
                : "bg-[var(--color-elevated)] text-[var(--color-faint)]",
            )}
          >
            <ArrowUp size={16} strokeWidth={2.25} />
          </button>
        )}
      </div>
      <div className="mx-auto mt-1.5 max-w-3xl px-4 text-[11px] text-[var(--color-faint)]">
        {sendOnEnter ? "Enter to send · Shift+Enter for newline" : "⌘/Ctrl+Enter to send"}
      </div>
    </div>
  );
}
