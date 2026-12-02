import { useEffect, useRef, useState, type ClipboardEvent, type DragEvent, type KeyboardEvent } from "react";
import type { InputImage } from "../../api/rpc";
import { fmtBytes } from "../../lib/format";
import type { QueueItem } from "../../protocol/types";
import { IconClose, IconImage } from "../icons";
import { slashMatches } from "./commands";
import styles from "./Composer.module.css";

export interface Attachment extends InputImage {
  url: string; // 预览用的 object URL
  bytes: number;
}

interface Props {
  value: string;
  onChange: (v: string) => void;
  running: boolean;
  disabled: string; // 非空表示不能对话（缺 API Key 等），值是原因
  queue: QueueItem[];
  onSubmit: (text: string, images: Attachment[]) => Promise<boolean>;
  onCancel: () => void;
  onUnqueue: () => void;
}

const imageTypes = ["image/png", "image/jpeg", "image/gif", "image/webp"];
// 所有图片的 base64 加起来不能超过后端的请求体上限（32 MB），留一点余量。
const maxTotalBase64 = 30 << 20;

function readImage(file: File): Promise<Attachment> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onerror = () => reject(r.error);
    r.onload = () => {
      const s = String(r.result);
      resolve({ data: s.slice(s.indexOf(",") + 1), name: file.name || "粘贴的图片", url: URL.createObjectURL(file), bytes: file.size });
    };
    r.readAsDataURL(file);
  });
}

export function Composer({ value, onChange, running, disabled, queue, onSubmit, onCancel, onUnqueue }: Props) {
  const [images, setImages] = useState<Attachment[]>([]);
  const [pick, setPick] = useState(0);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const ta = useRef<HTMLTextAreaElement>(null);
  const file = useRef<HTMLInputElement>(null);
  const matches = slashMatches(value);

  // 输入框随内容长高，最多到视口的四成。
  useEffect(() => {
    const el = ta.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = Math.min(el.scrollHeight, window.innerHeight * 0.4) + "px";
  }, [value]);

  useEffect(() => setPick(0), [matches.length]);

  const attach = async (files: File[]) => {
    const list = files.filter((f) => imageTypes.includes(f.type));
    if (list.length === 0) return false;
    try {
      const read = await Promise.all(list.map(readImage));
      const total = [...images, ...read].reduce((n, a) => n + a.data.length, 0);
      if (total > maxTotalBase64) {
        setNote("图片太大：一次发送的图片合计不能超过约 22 MB");
        read.forEach((a) => URL.revokeObjectURL(a.url));
        return true;
      }
      setNote("");
      setImages((prev) => [...prev, ...read]);
    } catch (err) {
      setNote("读取图片失败：" + String(err));
    }
    return true;
  };

  const submit = async () => {
    const text = value.trim();
    if ((!text && images.length === 0) || busy || disabled) return;
    setBusy(true);
    try {
      if (await onSubmit(text, images)) {
        setImages([]); // object URL 留着：对话区还要用它显示刚发出的图片
        onChange("");
      }
    } finally {
      setBusy(false);
    }
  };

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    // 输入法组字时的 Enter 是确认候选词，不是发送。
    if (e.nativeEvent.isComposing || e.keyCode === 229) return;
    if (matches.length > 0) {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        setPick((p) => (p + (e.key === "ArrowDown" ? 1 : matches.length - 1)) % matches.length);
        return;
      }
      if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey && matches[pick] && value !== "/" + matches[pick].name)) {
        e.preventDefault();
        onChange("/" + matches[pick].name + (matches[pick].hint ? " " : ""));
        return;
      }
    }
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      void submit();
    } else if (e.key === "Escape" && running) {
      e.preventDefault();
      onCancel();
    }
  };

  const onPaste = (e: ClipboardEvent<HTMLTextAreaElement>) => {
    const files = Array.from(e.clipboardData.files);
    if (files.some((f) => imageTypes.includes(f.type))) {
      // 只有图片没有文字时才拦下默认粘贴；网页里复制的图文两样都要。
      if (!e.clipboardData.getData("text")) e.preventDefault();
      void attach(files);
    }
  };

  const onDrop = (e: DragEvent<HTMLDivElement>) => {
    if (e.dataTransfer.files.length === 0) return;
    e.preventDefault();
    void attach(Array.from(e.dataTransfer.files));
  };

  const remove = (i: number) =>
    setImages((prev) => {
      URL.revokeObjectURL(prev[i].url);
      return prev.filter((_, j) => j !== i);
    });

  const placeholder = disabled
    ? disabled
    : running
      ? "继续输入会排队，当前这批工具执行完后交给模型（Esc 取消本轮）"
      : "输入问题，Enter 发送，Shift+Enter 换行；可以粘贴或拖入图片，/ 打开命令";

  return (
    <div className={styles.wrap} onDragOver={(e) => e.preventDefault()} onDrop={onDrop}>
      {queue.length > 0 && (
        <div className={styles.queue}>
          <span className={styles.queueHead}>排队中 {queue.length} 条，当前步骤完成后发送</span>
          {queue.map((q, i) => (
            <div key={i} className={styles.queueItem}>
              {q.text || "(图片)"}
              {q.images.length > 0 && ` [${q.images.length} 张图片]`}
            </div>
          ))}
          <button type="button" className={styles.link} onClick={onUnqueue}>
            清空排队
          </button>
        </div>
      )}
      {matches.length > 0 && (
        <div className={styles.menu} role="listbox">
          {matches.map((c, i) => (
            <button
              type="button"
              key={c.name}
              className={`${styles.menuItem} ${i === pick ? styles.active : ""}`}
              onMouseEnter={() => setPick(i)}
              onClick={() => {
                onChange("/" + c.name + (c.hint ? " " : ""));
                ta.current?.focus();
              }}
            >
              <span className={styles.cmd}>
                /{c.name} {c.hint}
              </span>
              <span className={styles.cmdDesc}>{c.desc}</span>
            </button>
          ))}
        </div>
      )}
      {images.length > 0 && (
        <div className={styles.attachments}>
          {images.map((a, i) => (
            <div key={a.url} className={styles.attachment}>
              <img src={a.url} alt={a.name} />
              <span>
                {a.name} · {fmtBytes(a.bytes)}
              </span>
              <button type="button" onClick={() => remove(i)} aria-label="移除">
                <IconClose size={13} />
              </button>
            </div>
          ))}
        </div>
      )}
      {note && <div className={styles.note}>{note}</div>}
      <div className={styles.box}>
        <button type="button" className={styles.icon} title="添加图片" aria-label="添加图片" onClick={() => file.current?.click()} disabled={!!disabled}>
          <IconImage size={18} />
        </button>
        <input
          ref={file}
          type="file"
          accept={imageTypes.join(",")}
          multiple
          hidden
          onChange={(e) => {
            void attach(Array.from(e.target.files ?? []));
            e.target.value = "";
          }}
        />
        <textarea
          ref={ta}
          className={styles.input}
          rows={1}
          value={value}
          placeholder={placeholder}
          disabled={!!disabled}
          onChange={(e) => onChange(e.target.value)}
          onKeyDown={onKeyDown}
          onPaste={onPaste}
          autoFocus
        />
        {running && (
          <button type="button" className={styles.stop} onClick={onCancel} title="取消本轮（Esc）">
            停止
          </button>
        )}
        <button type="button" className={styles.send} onClick={() => void submit()} disabled={!!disabled || busy || (!value.trim() && images.length === 0)}>
          {running ? "排队" : "发送"}
        </button>
      </div>
    </div>
  );
}
