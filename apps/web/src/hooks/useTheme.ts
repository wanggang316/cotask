import { useCallback, useEffect, useState } from "react";
import type { Theme } from "@cotask/core";
import { useSettings, useUpdateSettings } from "./queries";

export type ResolvedTheme = "light" | "dark";

const STORAGE_KEY = "cotask_theme";

function readStoredPreference(): Theme {
  try {
    const v = localStorage.getItem(STORAGE_KEY);
    if (v === "light" || v === "dark" || v === "system") return v;
  } catch {
    /* ignore */
  }
  return "system";
}

function systemTheme(): ResolvedTheme {
  return window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
}

function resolve(pref: Theme): ResolvedTheme {
  return pref === "system" ? systemTheme() : pref;
}

function apply(resolved: ResolvedTheme): void {
  document.documentElement.dataset.theme = resolved;
}

/**
 * Theme preference (light | dark | system) backed by the server settings, with
 * a localStorage cache that the inline boot script in index.html reads for a
 * flash-free first paint. `system` resolves through matchMedia and tracks OS
 * changes live. Mutating the preference persists it via PATCH /settings.
 */
export function useTheme() {
  const [theme, setThemeState] = useState<Theme>(readStoredPreference);
  const [resolved, setResolved] = useState<ResolvedTheme>(() =>
    resolve(readStoredPreference()),
  );
  const settings = useSettings();
  const updateSettings = useUpdateSettings();

  // Apply the resolved theme whenever the preference changes.
  useEffect(() => {
    const r = resolve(theme);
    setResolved(r);
    apply(r);
  }, [theme]);

  // Track OS changes while following the system preference.
  useEffect(() => {
    if (theme !== "system") return;
    const mq = window.matchMedia("(prefers-color-scheme: light)");
    const onChange = () => {
      const r: ResolvedTheme = mq.matches ? "light" : "dark";
      setResolved(r);
      apply(r);
    };
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, [theme]);

  // Server is the source of truth: adopt its preference once loaded and refresh
  // the localStorage cache for the next first paint.
  const serverTheme = settings.data?.theme;
  useEffect(() => {
    if (!serverTheme) return;
    setThemeState(serverTheme);
    try {
      localStorage.setItem(STORAGE_KEY, serverTheme);
    } catch {
      /* ignore */
    }
  }, [serverTheme]);

  // Keep multiple tabs in sync.
  useEffect(() => {
    function onStorage(e: StorageEvent) {
      if (
        e.key === STORAGE_KEY &&
        (e.newValue === "light" || e.newValue === "dark" || e.newValue === "system")
      ) {
        setThemeState(e.newValue);
      }
    }
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
  }, []);

  const setTheme = useCallback(
    (next: Theme) => {
      setThemeState(next);
      try {
        localStorage.setItem(STORAGE_KEY, next);
      } catch {
        /* ignore */
      }
      updateSettings.mutate({ theme: next });
    },
    [updateSettings],
  );

  const toggle = useCallback(() => {
    setTheme(resolved === "dark" ? "light" : "dark");
  }, [resolved, setTheme]);

  return { theme, resolved, setTheme, toggle };
}
