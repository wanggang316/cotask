import type { StreamHandle } from "@cotask/core";

/**
 * Ties a stream of the API to the page (ADR 0017): it connects again at once
 * when the page becomes visible or the network comes back. Returns the
 * cleanup of an effect, which closes the stream.
 */
export function followStream(handle: StreamHandle): () => void {
  const onVisible = () => {
    if (document.visibilityState === "visible") handle.wake();
  };
  const onOnline = () => handle.wake();
  document.addEventListener("visibilitychange", onVisible);
  window.addEventListener("online", onOnline);
  return () => {
    document.removeEventListener("visibilitychange", onVisible);
    window.removeEventListener("online", onOnline);
    handle.close();
  };
}
