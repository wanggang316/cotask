import { create } from "zustand";

/**
 * UI-only chat state. The active session lives in the route; persistent data
 * (sessions, messages, task stream) lives in TanStack Query. Zustand here only
 * holds ephemeral composer drafts and the new-session modal toggle.
 */
interface ChatUIState {
  drafts: Record<string, string>;
  newSessionOpen: boolean;

  setDraft: (sessionId: string, draft: string) => void;
  clearDraft: (sessionId: string) => void;
  openNewSession: () => void;
  closeNewSession: () => void;
}

export const useChatStore = create<ChatUIState>((set) => ({
  drafts: {},
  newSessionOpen: false,

  setDraft: (sessionId, draft) =>
    set((s) => ({ drafts: { ...s.drafts, [sessionId]: draft } })),
  clearDraft: (sessionId) =>
    set((s) => {
      const next = { ...s.drafts };
      delete next[sessionId];
      return { drafts: next };
    }),
  openNewSession: () => set({ newSessionOpen: true }),
  closeNewSession: () => set({ newSessionOpen: false }),
}));
