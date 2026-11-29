import { ApiClient } from "@cotask/core";
import { clearToken, getToken } from "./token";
import { getCurrentTeam } from "./team";

const baseUrl = import.meta.env.VITE_API_URL ?? "http://localhost:8080/api";

/**
 * The address of the server for a connect command: the API address without
 * `/api`. A relative API address is on the origin of the page.
 */
export function serverAddress(): string {
  return new URL(baseUrl, window.location.origin).href.replace(/\/+$/, "").replace(/\/api$/, "");
}

/**
 * Callback registered by the auth layer so a 401 anywhere can force a logout.
 */
let unauthorizedHandler: (() => void) | null = null;

export function setUnauthorizedHandler(fn: (() => void) | null): void {
  unauthorizedHandler = fn;
}

export const api = new ApiClient({
  baseUrl,
  getToken,
  getTeam: getCurrentTeam,
  onUnauthorized: () => {
    clearToken();
    unauthorizedHandler?.();
  },
});
