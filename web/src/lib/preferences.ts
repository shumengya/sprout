export const widthRange = { min: 720, max: 1920, step: 4 };
export const defaults = {
  fontSize: 16,
  contentWidth: 892 as number | "full",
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
      } else if (k === "contentWidth") {
        const width = stored[k];
        if (width === "full" || (Number.isInteger(width) && width >= widthRange.min && width <= widthRange.max && width % widthRange.step === 0)) {
          prefs[k] = width;
        } else if (stored.wide === true) prefs[k] = 1080;
      } else if (typeof stored[k] === "boolean") prefs[k] = stored[k];
    }
    return prefs;
  } catch {
    return defaults;
  }
}

export function savePreferences(prefs: Preferences) {
  try {
    localStorage.setItem(key, JSON.stringify(prefs));
  } catch {
    // 存不了只影响下次打开。
  }
}
