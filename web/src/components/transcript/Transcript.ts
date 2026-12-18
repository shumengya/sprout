import { button, el } from "../../lib/dom";
import type { Preferences } from "../../lib/preferences";
import type { Entry } from "../../state/transcript";
import { entryNode } from "./entries";
import s from "./Transcript.module.css";

// 用固定条数分块，不假设 Markdown、图片和展开的工具卡有相同高度。
const pageSize = 8;
const estimatedHeight = 110;

export function transcript() {
  const column = el("div", s.column);
  const scroll = el("div", s.scroll, column);
  const jump = button(s.jump, bottom, "↓ 有新内容");
  jump.hidden = true;
  const root = el("div", s.wrap, scroll, jump);
  const pages: HTMLDivElement[] = [];
  const mounted = new Set<HTMLDivElement>();
  const folded = new Map<number, boolean>();
  const controls = new Map<string, HTMLFormElement>();
  let entries: Entry[] = [], prefs: Preferences;
  let follow = true, position = 0;

  function draw(page: HTMLDivElement, previous: Entry[] = []) {
    const start = Number(page.dataset.start);
    page.style.height = "";
    mounted.add(page);
    for (let i = start; i < Math.min(start + pageSize, entries.length); i++) {
      const old = page.children[i - start];
      const entry = entries[i];
      const prior = previous[i];
      if (old && (prior === entry || (entry.kind === "assistant" && prior?.kind === "assistant"
        && !entry.streaming && !prior.streaming && entry.text === prior.text))) continue;
      function renderRow() {
        const open = folded.get(entry.key) ?? (entry.kind === "thinking" && prefs.expandThinking);
        const toggle = () => {
          folded.set(entry.key, !open);
          renderRow();
        };
        const form = entry.kind === "tool" ? controls.get(entry.id) : undefined;
        const focus = form?.contains(document.activeElement) ? document.activeElement as HTMLElement : null;
        const node = entryNode(entry, prefs, open, toggle, form);
        const current = page.children[i - start];
        if (current) current.replaceWith(node);
        else page.append(node);
        if (entry.kind === "tool") {
          const task = node.querySelector("form");
          if (task) controls.set(entry.id, task);
          else controls.delete(entry.id);
        }
        focus?.focus({ preventScroll: true });
      }
      renderRow();
    }
    while (page.children.length > entries.length - start) page.lastElementChild!.remove();
  }

  // 只为视口附近的块创建正文。卸载时保留实测高度，上翻时以视口顶部的块为锚。
  const observer = new IntersectionObserver(changes => {
    if (!root.isConnected) return;
    const top = scroll.getBoundingClientRect().top;
    const anchor = !follow && [...mounted].find(p => {
      const rect = p.getBoundingClientRect();
      return rect.bottom > top && rect.top <= top + 20;
    });
    const before = anchor ? anchor.offsetTop : 0;
    for (const change of changes) {
      const page = change.target as HTMLDivElement;
      if (page.parentNode !== column) continue;
      if (change.isIntersecting) {
        if (!mounted.has(page)) draw(page);
      } else if (mounted.has(page) && !page.contains(document.activeElement)) {
        page.style.height = `${page.offsetHeight}px`;
        page.replaceChildren();
        mounted.delete(page);
      }
    }
    if (follow) scroll.scrollTop = scroll.scrollHeight;
    else if (anchor) scroll.scrollTop += anchor.offsetTop - before;
  }, { root: scroll, rootMargin: "500px 0px" });
  const resize = new ResizeObserver(() => {
    if (follow && root.isConnected) scroll.scrollTop = scroll.scrollHeight;
  });
  function bottom() {
    follow = true;
    jump.hidden = true;
    const last = pages.at(-1);
    if (last && !mounted.has(last)) draw(last);
    const prev = pages.at(-2);
    if (prev && last && last.childElementCount < 4 && !mounted.has(prev)) draw(prev);
    scroll.scrollTop = scroll.scrollHeight;
  }
  scroll.onscroll = () => {
    if (!root.isConnected) return;
    follow = scroll.scrollHeight - scroll.scrollTop - scroll.clientHeight < 48;
    if (follow) jump.hidden = true;
  };
  function update(next: Entry[], options: Preferences, reset = false) {
    const changed = entries !== next;
    const force = !prefs || prefs.expandThinking !== options.expandThinking || prefs.previewTools !== options.previewTools;
    if (prefs && prefs.expandThinking !== options.expandThinking) {
      for (const e of entries) if (e.kind === "thinking") folded.delete(e.key);
    }
    if (prefs?.fontSize !== options.fontSize) column.style.fontSize = `${options.fontSize}px`;
    prefs = options;
    if (!changed && !force && !reset) return;
    const previous = entries;
    entries = next;
    if (reset) {
      folded.clear();
      controls.clear();
      follow = true;
      position = 0;
    }
    const count = Math.ceil(entries.length / pageSize);
    while (pages.length > count) {
      const page = pages.pop()!;
      observer.unobserve(page);
      mounted.delete(page);
      page.remove();
    }
    while (pages.length < count) {
      const page = el("div", s.page);
      page.dataset.start = String(pages.length * pageSize);
      page.style.height = `${pageSize * estimatedHeight}px`;
      pages.push(page);
      column.append(page);
      if (root.isConnected) observer.observe(page);
    }
    for (const page of mounted) draw(page, force || reset ? [] : previous);
    const tail = entries.at(-1);
    if (follow) bottom();
    else if (entries.length > previous.length || (tail && "streaming" in tail && tail.streaming)) jump.hidden = false;
  }
  function attach(parent: HTMLElement, before: HTMLElement) {
    parent.insertBefore(root, before);
    for (const page of pages) observer.observe(page);
    resize.observe(scroll);
    resize.observe(column);
    if (follow) bottom();
    else scroll.scrollTop = position;
  }
  function detach() {
    position = scroll.scrollTop;
    observer.disconnect();
    resize.disconnect();
    root.remove();
  }
  return { root, update, attach, detach };
}
