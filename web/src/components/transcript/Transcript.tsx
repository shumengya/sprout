import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import type { Transcript as T } from "../../state/transcript";
import { EntryView } from "./entries";
import styles from "./Transcript.module.css";

// Transcript 是对话区。默认跟随底部；用户往上翻时停止跟随，有新内容时提示一下。
export function Transcript({ t, notices, empty }: { t: T; notices: string[]; empty: ReactNode }) {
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
  }, [t.entries, follow]);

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
        <div className={styles.column}>
          {notices.map((n, i) => (
            <div key={`n${i}`} className={styles.notice}>
              {n}
            </div>
          ))}
          {t.entries.length === 0 && empty}
          {t.entries.map((e) => (
            <EntryView key={e.key} entry={e} />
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
