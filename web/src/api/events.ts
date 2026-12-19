import type { Info, QueueItem, ServerRequest, Snapshot, WireEvent } from "../protocol/types";
import type { Action } from "../state/app";
import { AuthError, rpc } from "./rpc";

// connectEvents 打开 GET /api/events 的 SSE 连接，把消息翻译成 Action。
// 断线时浏览器的 EventSource 会自己带着 Last-Event-ID 重连，后端补发缺的或重发快照（docs/m4-webui.md §4.3）。
//
// 流式增量很密，逐条 dispatch 会让页面每秒重绘上百次：内核事件先攒着，每一帧合成一批交给 reducer。
// 其他消息（快照、排队、表单）先把攒着的事件交出去再处理，前后顺序不变。
export function connectEvents(dispatch: (a: Action) => void): () => void {
  let buf: WireEvent[] = [];
  let times: number[] = []; // 每个事件的到达时刻
  let frame = 0;
  let closed = false;

  const flush = () => {
    if (frame) cancelAnimationFrame(frame);
    frame = 0;
    if (buf.length > 0) {
      const events = buf;
      const now = times;
      buf = [];
      times = [];
      dispatch({ type: "events", events, now });
    }
  };

  const histories: WireEvent[][] = [];
  const es = new EventSource("/api/events?history=slots", { withCredentials: true });

  es.addEventListener("snapshot", (m) => {
    // 快照已经包含攒着的那些事件，直接丢掉，免得重复。
    buf = [];
    times = [];
    if (frame) cancelAnimationFrame(frame);
    frame = 0;
    const snap = JSON.parse(m.data) as Snapshot & { historySlot?: number };
    const slot = snap.historySlot;
    if (slot !== undefined) {
      if (snap.history) histories[slot] = snap.history;
      else snap.history = histories[slot];
    }
    dispatch({ type: "snapshot", snap, now: Date.now() });
  });

  es.addEventListener("rpc", (m) => {
    const msg = JSON.parse(m.data) as { id?: string; method: string; params: unknown };
    if (msg.method === "event") {
      buf.push(msg.params as WireEvent);
      times.push(Date.now());
      if (!frame) frame = requestAnimationFrame(flush);
      return;
    }
    flush();
    if (msg.id !== undefined) {
      dispatch({ type: "request", req: msg as ServerRequest });
    } else if (msg.method === "chore") {
      dispatch({ type: "chore", name: (msg.params as { name: string }).name });
    } else if (msg.method === "chore/progress") {
      const { done, total } = msg.params as { done: number; total: number };
      dispatch({ type: "progress", done, total });
    } else if (msg.method === "queue") {
      dispatch({ type: "queue", items: (msg.params as { items: QueueItem[] }).items ?? [] });
    } else if (msg.method === "notice") {
      const { message, tone } = msg.params as { message: string; tone?: "warn" };
      dispatch({ type: "notice", text: message, tone });
    }
  });

  es.addEventListener("resolved", (m) => {
    flush();
    dispatch({ type: "resolved", id: (JSON.parse(m.data) as { id: string }).id });
  });

  es.addEventListener("info", (m) => {
    flush();
    dispatch({ type: "info", info: JSON.parse(m.data) as Info });
  });

  es.onopen = () => {
    histories.length = 0;
    dispatch({ type: "conn", conn: "open" });
  };
  es.onerror = () => {
    if (closed) return;
    dispatch({ type: "conn", conn: "reconnecting" });
    // EventSource 拿不到状态码：用一个只读请求看看是不是没登录，是的话就别再重连了。
    rpc.efforts().catch((err) => {
      if (err instanceof AuthError) {
        es.close();
        dispatch({ type: "conn", conn: "unauthorized" });
      }
    });
  };

  return () => {
    closed = true;
    flush();
    es.close();
  };
}
