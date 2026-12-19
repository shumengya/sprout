import { button, el, iconButton } from "../../lib/dom";
import { fmtBytes, fmtSeconds, fmtTokens } from "../../lib/format";
import type { Preferences } from "../../lib/preferences";
import { previewsFor } from "../../lib/previews";
import type { Entry } from "../../state/transcript";
import { icon, logo } from "../icons";
import { markdown } from "./Markdown";
import { toolCard } from "./ToolCard";
import s from "./Transcript.module.css";

function copyAnswer(text: string) {
  const btn = iconButton("复制回答", icon("Copy"), async () => {
    try {
      await navigator.clipboard.writeText(text);
      btn.replaceChildren(icon("Check"), "已复制");
    } catch { btn.replaceChildren(icon("Copy"), "复制失败"); }
    btn.ariaLabel = btn.textContent;
    window.setTimeout(() => {
      btn.replaceChildren(icon("Copy"));
      btn.ariaLabel = "复制回答";
    }, 1800);
  });
  btn.ariaLive = "polite";
  return btn;
}

function userMessage(entry: Extract<Entry, { kind: "user" }>) {
  const node = el("div", s.user);
  const local = previewsFor(entry.text);
  if (entry.images.length) {
    const images = el("div", s.images);
    entry.images.forEach((img, i) => {
      const src = img.path ? `/api/files/${img.path.split("/").map(encodeURIComponent).join("/")}` : local[i];
      if (src) {
        const thumb = el("img");
        thumb.src = src;
        thumb.alt = img.name;
        const link = el("a", s.thumb, thumb);
        link.href = src;
        link.target = "_blank";
        link.rel = "noopener noreferrer";
        images.append(link);
      } else images.append(el("span", s.imageChip, `[${img.name}] ${img.bytes > 0 ? fmtBytes(img.bytes) : ""}`));
    });
    node.append(images);
  }
  if (entry.text) node.append(el("div", s.userText, entry.text));
  return node;
}

function thinking(entry: Extract<Entry, { kind: "thinking" }>, open: boolean, toggle: () => void) {
  const parts = [entry.streaming ? "思考中…" : "思考"];
  if (entry.durationMs) parts.push(fmtSeconds(entry.durationMs));
  if (entry.tokens) parts.push(`${fmtTokens(entry.tokens)} token`);
  else if (entry.est) parts.push(`约 ${fmtTokens(entry.est)} token`);
  const btn = button(s.thinkHead, toggle, icon("Chevron", 14), parts.join(" · "));
  btn.ariaExpanded = String(open || entry.streaming);
  btn.disabled = entry.streaming;
  const node = el("div", s.thinking, btn);
  if (entry.streaming) node.append(el("div", s.thinkBody, entry.text.trimEnd().split("\n").slice(-4).join("\n")));
  else if (open) node.append(el("div", s.thinkBody, entry.text));
  return node;
}

export function entryNode(entry: Entry, prefs: Preferences, open: boolean, toggle: () => void, controls?: HTMLFormElement) {
  switch (entry.kind) {
    case "user": return userMessage(entry);
    case "assistant": {
      const author = el("div", s.author, logo(20), " Sprout");
      const root = el("div", s.assistant, author, markdown(entry.text, entry.streaming));
      if (entry.streaming) root.append(el("span", s.cursor));
      else author.append(copyAnswer(entry.text));
      return root;
    }
    case "thinking": return thinking(entry, open, toggle);
    case "tool": return toolCard(entry, prefs.previewTools, open, toggle, controls);
    case "notice": return el("div", s.notice, entry.text);
    case "warn":
    case "error": {
      const failed = entry.kind === "error";
      const row = el("div", `${s.notice} ${s.alert} ${failed ? s.error : s.warn}`, icon("Warning", 16),
        el("span", "", failed ? `错误：${entry.text}` : entry.text));
      row.role = failed ? "alert" : "status";
      return row;
    }
    case "stats": return el("div", s.stats, entry.text);
  }
}
