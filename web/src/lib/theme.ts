export type Theme = "system" | "light" | "dark";
const key = "sprout.theme";

export function readTheme(): Theme {
  try {
    const value = localStorage.getItem(key);
    if (value === "light" || value === "dark") return value;
  } catch {
    // 隐私模式下仍可在本页切换。
  }
  return "system";
}

export function applyTheme(theme: Theme) {
  document.documentElement.dataset.theme = theme === "system"
    ? (window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light")
    : theme;
}

export function saveTheme(theme: Theme) {
  applyTheme(theme);
  try {
    localStorage.setItem(key, theme);
  } catch {
    // 存不了只影响下次打开。
  }
}
