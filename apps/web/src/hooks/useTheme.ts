import { useEffect, useState } from "react";

export type Theme = "light" | "dark";

const STORAGE_KEY = "cotask_theme";

function currentTheme(): Theme {
  const attr = document.documentElement.dataset.theme;
  return attr === "light" ? "light" : "dark";
}

/**
 * Reads/sets the active theme. The initial value is applied before paint by an
 * inline script in index.html (system preference unless the user has chosen),
 * so this hook only mirrors and mutates `<html data-theme>` + localStorage.
 */
export function useTheme() {
  const [theme, setThemeState] = useState<Theme>(currentTheme);

  // Keep in sync if another tab toggles the theme.
  useEffect(() => {
    function onStorage(e: StorageEvent) {
      if (e.key === STORAGE_KEY && (e.newValue === "light" || e.newValue === "dark")) {
        document.documentElement.dataset.theme = e.newValue;
        setThemeState(e.newValue);
      }
    }
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
  }, []);

  function setTheme(next: Theme) {
    document.documentElement.dataset.theme = next;
    try {
      localStorage.setItem(STORAGE_KEY, next);
    } catch {
      /* ignore quota/availability errors */
    }
    setThemeState(next);
  }

  return {
    theme,
    setTheme,
    toggle: () => setTheme(theme === "dark" ? "light" : "dark"),
  };
}
