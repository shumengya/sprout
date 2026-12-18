import { useLayoutEffect, useRef, useState } from "react";
import type { Transcript as T } from "../../state/transcript";
import type { Preferences } from "../../lib/preferences";
import { EntryView } from "./entries";
import styles from "./Transcript.module.css";

// Transcript 是对话区。默认跟随底部；用户往上翻时停止跟随，有新内容时提示一下。
export function Transcript({ t, prefs }: { t: T; prefs: Preferences }) {
  const ref = useRef<HTMLDivElement>(null);
  const [follow, setFollow] = useState(true);
  const [unseen, setUnseen] = useState(false);
  const last = useRef(t.entries);

  useLayoutEffect(() => {
    const el = ref.current;
    const changed = last.current !== t.entries;
    last.current = t.entries;
    if (!el) return;
    if (follow) {
      el.scrollTop = el.scrollHeight;
      setUnseen(false);
    } else if (changed) {
      setUnseen(true);
    }
  }, [t.entries, follow, prefs]);

  // 多行草稿、图片和排队条会挤小对话区；只在原本跟随时保持最后一行可见。
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || !follow) return;
    const observer = new ResizeObserver(() => { el.scrollTop = el.scrollHeight; });
    observer.observe(el);
    return () => observer.disconnect();
  }, [follow]);

  const onScroll = () => {
    const el = ref.current;
    if (!el) return;
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 48;
    if (atBottom !== follow) setFollow(atBottom);
  };

  const jump = () => {
    setFollow(true);
    const el = ref.current;
    if (el) el.scrollTop = el.scrollHeight;
  };

  return (
    <div className={styles.wrap}>
      <div ref={ref} className={styles.scroll} onScroll={onScroll}>
        <div className={styles.column} style={{ fontSize: prefs.fontSize }}>
          {t.entries.map((e) => (
            <EntryView key={e.key} entry={e} expandThinking={prefs.expandThinking} previewTools={prefs.previewTools} />
          ))}
        </div>
      </div>
      {!follow && unseen && (
        <button type="button" className={styles.jump} onClick={jump}>
          ↓ 有新内容
        </button>
      )}
    </div>
  );
}
