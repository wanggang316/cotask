import { create } from "zustand";

/**
 * UI-only chat state. The active session lives in the route; persistent data
 * (sessions, messages, task stream) lives in TanStack Query. Zustand here only
 * holds ephemeral composer drafts.
 */
interface ChatUIState {
  drafts: Record<string, string>;

  setDraft: (sessionId: string, draft: string) => void;
  clearDraft: (sessionId: string) => void;
}

export const useChatStore = create<ChatUIState>((set) => ({
  drafts: {},

  setDraft: (sessionId, draft) =>
    set((s) => ({ drafts: { ...s.drafts, [sessionId]: draft } })),
  clearDraft: (sessionId) =>
    set((s) => {
      const next = { ...s.drafts };
      delete next[sessionId];
      return { drafts: next };
    }),
}));
