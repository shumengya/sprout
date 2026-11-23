// 主题存在 localStorage（每个浏览器自己的偏好，不进 webui.jsonc）。默认深色。

const key = "sprout.theme";

export function applyTheme() {
  let t = "dark";
  try {
    t = localStorage.getItem(key) === "light" ? "light" : "dark";
  } catch {
    // 隐私模式下读不了，就用默认
  }
  document.documentElement.dataset.theme = t;
}

export function toggleTheme() {
  const next = document.documentElement.dataset.theme === "light" ? "dark" : "light";
  document.documentElement.dataset.theme = next;
  try {
    localStorage.setItem(key, next);
  } catch {
    // 存不了只影响下次打开
  }
}
