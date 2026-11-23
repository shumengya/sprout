// 回答的 Markdown 渲染。模型输出可以被提示注入控制，所以按不可信内容处理（docs/m4-webui.md §6.1）：
// 原始 HTML 一律转义，渲染结果再过一遍 DOMPurify；外部图片不加载，改成链接，防止用图片地址把数据带出去。

import DOMPurify from "dompurify";
import { Marked, type Tokens } from "marked";
import hljs from "highlight.js/lib/core";
import bash from "highlight.js/lib/languages/bash";
import c from "highlight.js/lib/languages/c";
import cpp from "highlight.js/lib/languages/cpp";
import css from "highlight.js/lib/languages/css";
import diff from "highlight.js/lib/languages/diff";
import dockerfile from "highlight.js/lib/languages/dockerfile";
import go from "highlight.js/lib/languages/go";
import ini from "highlight.js/lib/languages/ini";
import java from "highlight.js/lib/languages/java";
import javascript from "highlight.js/lib/languages/javascript";
import json from "highlight.js/lib/languages/json";
import makefile from "highlight.js/lib/languages/makefile";
import markdown from "highlight.js/lib/languages/markdown";
import powershell from "highlight.js/lib/languages/powershell";
import python from "highlight.js/lib/languages/python";
import rust from "highlight.js/lib/languages/rust";
import shell from "highlight.js/lib/languages/shell";
import sql from "highlight.js/lib/languages/sql";
import typescript from "highlight.js/lib/languages/typescript";
import xml from "highlight.js/lib/languages/xml";
import yaml from "highlight.js/lib/languages/yaml";

const languages = {
  bash, c, cpp, css, diff, dockerfile, go, ini, java, javascript, json, makefile, markdown,
  powershell, python, rust, shell, sql, typescript, xml, yaml,
};
for (const [name, lang] of Object.entries(languages)) hljs.registerLanguage(name, lang);
hljs.registerAliases(["sh", "zsh", "console"], { languageName: "bash" });
hljs.registerAliases(["ps1", "pwsh"], { languageName: "powershell" });
hljs.registerAliases(["js", "jsx", "mjs"], { languageName: "javascript" });
hljs.registerAliases(["ts", "tsx"], { languageName: "typescript" });
hljs.registerAliases(["html", "svg"], { languageName: "xml" });
hljs.registerAliases(["toml"], { languageName: "ini" });
hljs.registerAliases(["py"], { languageName: "python" });
hljs.registerAliases(["yml"], { languageName: "yaml" });
hljs.registerAliases(["md"], { languageName: "markdown" });
hljs.registerAliases(["golang"], { languageName: "go" });

export function escapeHtml(s: string): string {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;").replace(/'/g, "&#39;");
}

// 只显示会话自己的图片（/api/files 下）和内联的 data:image；其余图片改成链接。
function localImage(src: string): boolean {
  return src.startsWith("/api/files/") || /^data:image\/(png|jpeg|gif|webp);/i.test(src);
}

const md = new Marked({
  gfm: true,
  breaks: false,
  renderer: {
    html({ text }: Tokens.HTML | Tokens.Tag) {
      return escapeHtml(text);
    },
    code({ text, lang }: Tokens.Code) {
      const name = (lang ?? "").trim().split(/\s+/)[0].toLowerCase();
      if (name && hljs.getLanguage(name)) {
        const out = hljs.highlight(text, { language: name, ignoreIllegals: true }).value;
        return `<pre><code class="hljs language-${escapeHtml(name)}">${out}</code></pre>\n`;
      }
      return `<pre><code class="hljs">${escapeHtml(text)}</code></pre>\n`;
    },
    image({ href, text }: Tokens.Image) {
      if (localImage(href)) return `<img src="${escapeHtml(href)}" alt="${escapeHtml(text)}">`;
      const label = text ? `图片：${text}` : "图片";
      return `<a href="${escapeHtml(href)}">[${escapeHtml(label)}]</a>`;
    },
  },
});

let hooked = false;

function sanitize(html: string): string {
  if (!hooked) {
    // 链接在新窗口打开，不带来源；渲染层漏掉的外部图片在这里再拦一次。
    DOMPurify.addHook("afterSanitizeAttributes", (node) => {
      if (node.tagName === "A") {
        node.setAttribute("target", "_blank");
        node.setAttribute("rel", "noopener noreferrer");
      }
      if (node.tagName === "IMG" && !localImage(node.getAttribute("src") ?? "")) {
        node.removeAttribute("src");
      }
    });
    hooked = true;
  }
  return DOMPurify.sanitize(html, {
    ADD_ATTR: ["target"],
    FORBID_TAGS: ["style", "form", "input", "button", "textarea", "select", "iframe", "object", "embed"],
    ALLOW_DATA_ATTR: false,
  });
}

// renderMarkdown 把回答渲染成安全的 HTML。
export function renderMarkdown(text: string): string {
  return sanitize(md.parse(text, { async: false }) as string);
}
