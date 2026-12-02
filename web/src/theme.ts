export type Theme = "light" | "dark";

const KEY = "didban-theme";

function isTheme(v: unknown): v is Theme {
  return v === "light" || v === "dark";
}

/** The stored choice, else the system preference. Storage may be blocked, so failures are ignored. */
export function initialTheme(): Theme {
  try {
    const stored = localStorage.getItem(KEY);
    if (isTheme(stored)) return stored;
  } catch {
    // Private mode or blocked storage: fall through to the system preference.
  }
  return window.matchMedia("(prefers-color-scheme: dark)").matches
    ? "dark"
    : "light";
}

/** `data-theme` drives our own rules and the chart colours; SakaniUI themes itself from the `dark` class. */
export function applyTheme(theme: Theme) {
  const root = document.documentElement;
  root.dataset.theme = theme;
  root.classList.toggle("dark", theme === "dark");
}

export function saveTheme(theme: Theme) {
  try {
    localStorage.setItem(KEY, theme);
  } catch {
    // The choice then lasts only for this page view.
  }
}
