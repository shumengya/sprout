// 整个页面的状态：连接、运行时信息、对话区、排队、待回答的服务端请求。
// 只有对话区由事件 reducer 驱动；其余是 SSE 的其他消息直接覆盖。

import type { Info, QueueItem, ServerRequest, Snapshot, WireEvent } from "../protocol/types";
import { applyEvents, emptyTranscript, replay, type Transcript } from "./transcript";

export type Conn = "connecting" | "open" | "reconnecting" | "unauthorized";

export interface AppState {
  conn: Conn;
  info: Info | null;
  t: Transcript;
  queue: QueueItem[];
  requests: ServerRequest[];
  compacting: boolean;
  // version 在每次重建对话区（新快照）时加一，侧栏据此重新拉会话列表。
  version: number;
}

export type Action =
  | { type: "conn"; conn: Conn }
  | { type: "snapshot"; snap: Snapshot; now: number }
  | { type: "events"; events: WireEvent[]; now: number[] }
  | { type: "notice"; text: string; tone?: "notice" | "warn" | "error" }
  | { type: "queue"; items: QueueItem[] }
  | { type: "request"; req: ServerRequest }
  | { type: "resolved"; id: string }
  | { type: "info"; info: Info }
  | { type: "compacting"; on: boolean };

export const initialState: AppState = {
  conn: "connecting",
  info: null,
  t: emptyTranscript(),
  queue: [],
  requests: [],
  compacting: false,
  version: 0,
};

export function reducer(s: AppState, a: Action): AppState {
  switch (a.type) {
    case "conn":
      return { ...s, conn: a.conn };
    case "snapshot": {
      // 启动时的提示（MCP 连接失败、工具不可用等）在 info.notices 里，由顶栏提示，详情见工作区。
      const t = replay(a.snap.history ?? [], a.snap.live ?? [], a.now);
      return {
        ...s,
        conn: "open",
        info: a.snap.info,
        t,
        queue: a.snap.queue?.items ?? [],
        requests: a.snap.requests ?? [],
        version: s.version + 1,
      };
    }
    case "events":
      return { ...s, t: applyEvents(s.t, a.events, a.now) };
    case "notice": {
      const t = s.t;
      return { ...s, t: { ...t, entries: [...t.entries, { kind: a.tone ?? "notice", key: t.nextKey, text: a.text }], nextKey: t.nextKey + 1 } };
    }
    case "queue":
      return { ...s, queue: a.items };
    case "request":
      return s.requests.some((r) => r.id === a.req.id) ? s : { ...s, requests: [...s.requests, a.req] };
    case "resolved":
      return { ...s, requests: s.requests.filter((r) => r.id !== a.id) };
    case "info":
      return { ...s, info: a.info };
    case "compacting":
      return { ...s, compacting: a.on };
  }
}
