import type { InputImage } from "../../api/rpc";
import { fmtBytes } from "../../lib/format";
import { el, iconButton } from "../../lib/dom";
import { icon } from "../icons";
import s from "./Composer.module.css";

export interface Attachment extends InputImage {
  url: string;
  bytes: number;
}
export interface Draft { text: string; images: Attachment[] }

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
  const list = el("div", s.attachments);
  const note = el("div", s.note);
  root.append(list, note);
  function render(message = "") {
    note.textContent = message;
    note.hidden = !message;
    const { images } = draft();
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
    if (!images.length) return;
    if (images.reduce((n, f) => n + Math.ceil(f.size / 3) * 4, 0) > maxTotalBase64) {
      return render("图片太大：一次发送的图片合计不能超过约 22 MB");
    }
    try {
      const read = await Promise.all(images.map(readImage));
      // 异步读取期间可以切换会话，不能把图片插进另一个草稿。
      const total = [...target.images, ...read].reduce((sum, a) => sum + a.data.length, 0);
      if (total <= maxTotalBase64) target.images.push(...read);
      if (target === draft()) render(total > maxTotalBase64 ? "图片太大：一次发送的图片合计不能超过约 22 MB" : "");
    } catch (err) {
      if (target === draft()) render(`读取图片失败：${err}`);
    }
  }
  files.onchange = () => {
    void attach(Array.from(files.files ?? []));
    files.value = "";
  };
  input.onpaste = e => {
    if (add.disabled) return;
    const items = Array.from(e.clipboardData?.files ?? []);
    if (!items.some(f => imageTypes.includes(f.type))) return;
    if (!e.clipboardData?.getData("text")) e.preventDefault();
    void attach(items);
  };
  root.ondragover = e => e.preventDefault();
  root.ondrop = e => {
    e.preventDefault();
    if (!add.disabled && e.dataTransfer) void attach(Array.from(e.dataTransfer.files));
  };
  return { files, add, render };
}
