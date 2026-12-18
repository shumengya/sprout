import { useLayoutEffect, useState } from "react";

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

export function useTheme() {
  const [theme, setTheme] = useState(readTheme);
  useLayoutEffect(() => {
    applyTheme(theme);
    if (theme !== "system") return;
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const sync = () => applyTheme(theme);
    media.addEventListener("change", sync);
    return () => media.removeEventListener("change", sync);
  }, [theme]);

  const changeTheme = (next: Theme) => {
    setTheme(next);
    try {
      localStorage.setItem(key, next);
    } catch {
      // 存不了只影响下次打开。
    }
  };
  const toggleTheme = () => changeTheme(document.documentElement.dataset.theme === "light" ? "dark" : "light");
  return { theme, changeTheme, toggleTheme };
}
