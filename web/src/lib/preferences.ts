export const widthRange = { min: 720, max: 1920, step: 4 };
export const sidebarRanges = {
  sidebarWidth: { min: 224, max: 520, share: 45 },
  settingsWidth: { min: 164, max: 360, share: 36 },
};
export const starterIcons = {
  Folder: "文件夹", Branch: "分支", Code: "代码", Chat: "对话", Search: "搜索", File: "文档", Lightbulb: "灵感", Check: "检查",
};
export type Starter = { label: string; shape: keyof typeof starterIcons; prompt: string };

export const defaults = {
  starters: [
    { label: "了解项目", shape: "Folder", prompt: "请阅读当前项目，介绍它的用途、目录结构和主要入口。" },
    { label: "审查改动", shape: "Branch", prompt: "请审查当前 Git 改动，指出潜在问题和缺少的测试，先不要修改文件。" },
    { label: "排查问题", shape: "Code", prompt: "请帮我定位下面的问题，分析原因并给出修复建议：\n" },
  ] as Starter[],
  sidebarWidth: "auto" as number | "auto",
  settingsWidth: "auto" as number | "auto",
  compact: false,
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
      if (k === "starters") {
        const items = stored[k];
        if (Array.isArray(items) && items.every(item => typeof item?.label === "string" && item.label.trim()
          && typeof item.prompt === "string" && item.prompt.trim()
          && typeof item.shape === "string" && Object.hasOwn(starterIcons, item.shape))) prefs[k] = items;
      } else if (k === "fontSize") {
        if ([14, 16, 18].includes(stored[k])) prefs[k] = stored[k];
      } else if (k === "sidebarWidth" || k === "settingsWidth") {
        const { min, max } = sidebarRanges[k];
        const width = stored[k];
        if (Number.isInteger(width) && width >= min && width <= max) prefs[k] = width;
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
