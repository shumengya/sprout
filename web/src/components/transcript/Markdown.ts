import { button, el } from "../../lib/dom";
import { renderMarkdown } from "../../lib/markdown";
import s from "./Transcript.module.css";

// 缓存净化后的成品，不缓存不断变化的流式前缀。按文本量和条目数同时限制。
const cache = new Map<string, string>();
let chars = 0;
function htmlFor(text: string, streaming: boolean) {
  if (streaming) return renderMarkdown(text);
  let html = cache.get(text);
  if (html !== undefined) cache.delete(text);
  else {
    html = renderMarkdown(text);
    chars += text.length + html.length;
  }
  cache.set(text, html);
  while (chars > 2_000_000 || cache.size > 128) {
    const [key, value] = cache.entries().next().value!;
    chars -= key.length + value.length;
    cache.delete(key);
  }
  return html;
}

export function markdown(text: string, streaming: boolean) {
  const root = el("div", s.markdown);
  root.innerHTML = htmlFor(text, streaming);
  for (const pre of root.querySelectorAll("pre")) {
    const copy = button(s.copy, async () => {
      try {
        await navigator.clipboard.writeText(pre.querySelector("code")?.textContent ?? "");
        copy.textContent = "已复制";
      } catch { copy.textContent = "复制失败"; }
      window.setTimeout(() => copy.textContent = "复制", 1500);
    }, "复制");
    pre.append(copy);
  }
  return root;
}
