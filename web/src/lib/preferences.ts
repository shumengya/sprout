import { useState } from "react";

export const defaults = {
  fontSize: 16,
  wide: false,
  modifierEnter: false,
  expandThinking: false,
  previewTools: true,
  showUsage: true,
  collapsed: false,
};
export type Preferences = typeof defaults;
const key = "sprout.preferences";

export function readPreferences(): Preferences {
  try {
    const stored = JSON.parse(localStorage.getItem(key) ?? "{}");
    const prefs = { ...defaults };
    for (const k of Object.keys(defaults) as (keyof Preferences)[]) {
      if (k === "fontSize") {
        if ([14, 16, 18].includes(stored[k])) prefs[k] = stored[k];
      } else if (typeof stored[k] === "boolean") prefs[k] = stored[k];
    }
    return prefs;
  } catch {
    return defaults;
  }
}

export function usePreferences() {
  const [prefs, setPrefs] = useState(readPreferences);
  const update = (patch: Partial<Preferences>) => {
    const next = { ...prefs, ...patch };
    setPrefs(next);
    try {
      localStorage.setItem(key, JSON.stringify(next));
    } catch {
      // 存不了只影响下次打开。
    }
  };
  return { prefs, update };
}
