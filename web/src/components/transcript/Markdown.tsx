import { memo, useEffect, useMemo, useRef } from "react";
import { renderMarkdown } from "../../lib/markdown";
import styles from "./Transcript.module.css";

// Markdown 渲染一段回答，给每个代码块加一个复制按钮。HTML 已经过 DOMPurify 净化（lib/markdown.ts）。
export const Markdown = memo(function Markdown({ text }: { text: string }) {
  const html = useMemo(() => renderMarkdown(text), [text]);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    root.querySelectorAll("pre").forEach((pre) => {
      if (pre.querySelector(`.${styles.copy}`)) return;
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = styles.copy;
      btn.textContent = "复制";
      btn.addEventListener("click", () => {
        const code = pre.querySelector("code")?.textContent ?? "";
        navigator.clipboard?.writeText(code).then(
          () => {
            btn.textContent = "已复制";
            setTimeout(() => (btn.textContent = "复制"), 1500);
          },
          () => (btn.textContent = "复制失败"),
        );
      });
      pre.appendChild(btn);
    });
  }, [html]);

  return <div ref={ref} className={styles.markdown} dangerouslySetInnerHTML={{ __html: html }} />;
});
