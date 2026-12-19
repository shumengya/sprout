import { expect, it, vi } from "vitest";
import { defaults } from "../../lib/preferences";
import type { Entry } from "../../state/transcript";
import { transcript } from "./Transcript";
import { entryNode } from "./entries";
import s from "./Transcript.module.css";

it("警告和错误各用独立颜色与图标，普通提示不加警示样式", () => {
  for (const kind of ["notice", "warn", "error"] as const) {
    const row = entryNode({ key: 1, kind, text: "<img src=x>" }, defaults, false, vi.fn());
    expect(row.classList.contains(s[kind])).toBe(true);
    expect(row.classList.contains(s.alert)).toBe(kind !== "notice");
    expect(!!row.querySelector("svg")).toBe(kind !== "notice");
    expect(row.querySelector("img")).toBeNull();
  }
});

it("长历史只挂载视口附近的块，思考折叠状态在离开视口后保留", () => {
  let notify: IntersectionObserverCallback;
  vi.stubGlobal("IntersectionObserver", class {
    constructor(callback: IntersectionObserverCallback) { notify = callback; }
    observe() {} unobserve() {} disconnect() {}
  });
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  const log = transcript();
  const dock = document.createElement("div");
  document.body.append(dock);
  try {
    const rows: Entry[] = Array.from({ length: 400 }, (_, key) => ({ key, kind: "notice", text: `行号 ${key}` }));
    rows[0] = { key: 0, kind: "thinking", streaming: false, text: "详细内容" };
    log.update(rows, defaults);
    log.attach(document.body, dock);
    const first = log.root.querySelector<HTMLElement>('[data-start="0"]')!;
    const rect = first.getBoundingClientRect();
    const intersect = (isIntersecting: boolean) => notify([{
      target: first, isIntersecting, boundingClientRect: rect, intersectionRect: rect, intersectionRatio: Number(isIntersecting), rootBounds: null, time: 0,
    }], {} as IntersectionObserver);
    expect(first.childElementCount).toBe(0);
    expect(log.root.textContent).toContain("行号 399");
    expect(log.root.textContent).not.toContain("行号 100");
    intersect(true);
    first.querySelector("button")!.click();
    expect(first.textContent).toContain("详细内容");
    intersect(false);
    expect(first.childElementCount).toBe(0);
    intersect(true);
    expect(first.textContent).toContain("详细内容");
    log.update(rows.slice(0, 2), defaults, true);
    expect(log.root.querySelectorAll("[data-start]")).toHaveLength(1);
    expect(first.textContent).not.toContain("详细内容");
  } finally {
    log.detach();
    dock.remove();
    vi.unstubAllGlobals();
  }
});
