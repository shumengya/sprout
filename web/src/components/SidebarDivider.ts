import { el } from "../lib/dom";
import { sidebarRanges, type Preferences } from "../lib/preferences";
import s from "./SidebarDivider.module.css";

type WidthKey = keyof typeof sidebarRanges;

export function sidebarDivider(panel: HTMLElement, key: WidthKey, update: (patch: Partial<Preferences>) => void) {
  const { min, max, share } = sidebarRanges[key];
  const root = el("div", s.divider);
  root.role = "separator";
  root.tabIndex = 0;
  root.ariaOrientation = "vertical";
  root.ariaLabel = key === "sidebarWidth" ? "会话侧栏宽度" : "设置侧栏宽度";
  root.title = "左右拖动调整宽度，双击恢复默认";
  root.ariaValueMin = String(min);
  panel.style.setProperty("--panel-cap", `${share}%`);
  let saved: Preferences[WidthKey] = "auto";
  let drag: { id: number; x: number; start: number; limit: number } | undefined;

  function limit() {
    return Math.min(max, Math.floor(panel.parentElement!.clientWidth * share / 100));
  }
  function describe() {
    root.ariaValueMax = String(limit());
    root.ariaValueNow = String(panel.offsetWidth);
  }
  function render(width: Preferences[WidthKey]) {
    if (width === "auto") panel.style.removeProperty("--panel-width");
    else panel.style.setProperty("--panel-width", `${width}px`);
  }
  function sync(width: Preferences[WidthKey]) {
    if (saved === width) return;
    saved = width;
    if (!drag) render(width);
  }
  function commit(width: Preferences[WidthKey]) {
    update({ [key]: width });
    describe();
  }
  root.onfocus = describe;
  root.onpointerdown = e => {
    if (drag || e.button !== 0 || !e.isPrimary) return;
    root.setPointerCapture(e.pointerId);
    drag = { id: e.pointerId, x: e.clientX, start: panel.offsetWidth, limit: limit() };
    root.classList.add(s.dragging);
  };
  // 拖动时只改局部宽度，不触发会话更新或写浏览器存储。
  root.onpointermove = e => {
    if (drag?.id !== e.pointerId) return;
    const width = Math.max(min, Math.min(drag.limit, Math.round(drag.start + e.clientX - drag.x)));
    render(width);
    root.ariaValueNow = String(width);
  };
  function finish(e: PointerEvent) {
    if (drag?.id !== e.pointerId) return;
    const { start } = drag;
    drag = undefined;
    root.classList.remove(s.dragging);
    if (e.type === "pointerup" && panel.offsetWidth !== start) commit(panel.offsetWidth);
    else { render(saved); describe(); }
  }
  root.onpointerup = root.onpointercancel = root.onlostpointercapture = finish;
  root.ondblclick = () => commit("auto");
  root.onkeydown = e => {
    if (drag) return;
    const step = e.shiftKey ? 1 : 8;
    let width: Preferences[WidthKey];
    switch (e.key) {
      case "ArrowLeft": width = Math.max(min, panel.offsetWidth - step); break;
      case "ArrowRight": width = Math.min(limit(), panel.offsetWidth + step); break;
      case "Home": width = min; break;
      case "End": width = limit(); break;
      case "Enter": width = "auto"; break;
      default: return;
    }
    e.preventDefault();
    commit(width);
  };
  return { root, sync };
}
