import type { InputImage } from "../../api/rpc";
import { fmtBytes } from "../../lib/format";
import { el, iconButton } from "../../lib/dom";
import { icon } from "../icons";
import s from "./Composer.module.css";

export interface Attachment extends InputImage {
  url: string;
  bytes: number;
}
export interface Draft { text: string; images: Attachment[]; reading?: number }

const imageTypes = ["image/png", "image/jpeg", "image/gif", "image/webp"];
const maxTotalBase64 = 30 << 20;

function readImage(file: File): Promise<Attachment> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onerror = () => reject(r.error);
    r.onload = () => {
      const url = String(r.result);
      resolve({ data: url.slice(url.indexOf(",") + 1), name: file.name || "粘贴的图片", url, bytes: file.size });
    };
    r.readAsDataURL(file);
  });
}

export function attachments(root: HTMLElement, input: HTMLTextAreaElement, draft: () => Draft, changed: () => void) {
  const files = el("input");
  files.type = "file";
  files.accept = imageTypes.join(",");
  files.multiple = files.hidden = true;
  const add = iconButton("添加图片", icon("Image", 18), () => files.click());
  add.title = "添加图片（也可直接按 Ctrl / ⌘ + V 粘贴）";
  const list = el("div", s.attachments);
  const note = el("div", s.note);
  root.append(list, note);
  function render(message = "") {
    const { images, reading } = draft();
    note.textContent = message || (reading ? "正在读取图片…" : "");
    note.hidden = !note.textContent;
    list.hidden = !images.length;
    list.replaceChildren(...images.map((a, i) => {
      const img = el("img");
      img.src = a.url;
      img.alt = a.name;
      return el("div", s.attachment, img, el("span", "", `${a.name} · ${fmtBytes(a.bytes)}`),
        iconButton("移除", icon("Close", 13), () => {
          images.splice(i, 1);
          render();
        }));
    }));
    changed();
  }
  async function attach(items: File[]) {
    const target = draft();
    const images = items.filter(f => imageTypes.includes(f.type));
    if (!images.length) {
      if (items.length) render("不支持这种图片格式，请使用 PNG、JPEG、GIF 或 WebP");
      return;
    }
    if (images.reduce((n, f) => n + Math.ceil(f.size / 3) * 4, 0) > maxTotalBase64) {
      return render("图片太大：一次发送的图片合计不能超过约 22 MB");
    }
    // 图片尚未读完时不能把草稿里的文字单独发出。
    target.reading = (target.reading ?? 0) + 1;
    render();
    let message = "";
    try {
      const read = await Promise.all(images.map(readImage));
      // 异步读取期间可以切换会话，不能把图片插进另一个草稿。
      const total = [...target.images, ...read].reduce((sum, a) => sum + a.data.length, 0);
      if (total <= maxTotalBase64) target.images.push(...read);
      else message = "图片太大：一次发送的图片合计不能超过约 22 MB";
    } catch (err) {
      message = `读取图片失败：${err}`;
    } finally {
      target.reading--;
      if (target === draft()) render(message);
    }
  }
  files.onchange = () => {
    void attach(Array.from(files.files ?? []));
    files.value = "";
  };
  function paste(e: ClipboardEvent) {
    const data = e.clipboardData;
    if (!data || e.defaultPrevented || add.disabled || input.readOnly) return;
    if (e.target !== input && e.target instanceof Element && e.target.closest("input, textarea, select, [contenteditable]")) return;
    // 同一张截图可能同时出现在 files 和 items，不能重复添加。
    const items = Array.from(data.files);
    if (!items.length) {
      for (const item of data.items) {
        if (item.kind !== "file") continue;
        const file = item.getAsFile();
        if (file) items.push(file);
      }
    }
    if (!items.some(file => file.type.startsWith("image/"))) return;
    if (e.target !== input || !data.getData("text/plain")) e.preventDefault();
    input.focus();
    void attach(items);
  }
  root.ondragover = e => e.preventDefault();
  root.ondrop = e => {
    e.preventDefault();
    if (!add.disabled && e.dataTransfer) void attach(Array.from(e.dataTransfer.files));
  };
  return { files, add, render, paste };
}
