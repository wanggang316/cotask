import { ApiClient } from "@cotask/core";
import { clearToken, getToken } from "./token";

const baseUrl = import.meta.env.VITE_API_URL ?? "http://localhost:8080/api";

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
  onUnauthorized: () => {
    clearToken();
    unauthorizedHandler?.();
  },
});
