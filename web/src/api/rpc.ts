import axios, { AxiosError } from "axios";
import type { EffortList, ModelInfo, SessionInfo, Tree } from "../protocol/types";

// 所有业务请求都是 POST /api/rpc 上的一条 JSON-RPC 消息。X-Sprout 头是后端防跨站调用的要求之一（docs/m4-webui.md §6）。
// 不设超时：session/compact 要等模型生成摘要，可能几十秒。
const http = axios.create({
  baseURL: "/",
  headers: { "Content-Type": "application/json", "X-Sprout": "1" },
  timeout: 0,
  withCredentials: true,
});

export class RpcError extends Error {
  constructor(
    public code: number,
    message: string,
  ) {
    super(message);
    this.name = "RpcError";
  }
}

// AuthError 表示没有登录 Cookie：页面不是从终端打印的带令牌地址打开的，或者 sprout web 重启过。
export class AuthError extends Error {
  constructor() {
    super("未登录：请用启动 sprout web 时终端里打印的地址重新打开");
    this.name = "AuthError";
  }
}

let nextId = 0;

export async function call<T>(method: string, params?: unknown): Promise<T> {
  const id = ++nextId;
  try {
    const { data } = await http.post("/api/rpc", { jsonrpc: "2.0", id, method, params });
    if (data?.error) {
      throw new RpcError(data.error.code, data.error.message);
    }
    return data.result as T;
  } catch (err) {
    throw normalize(err);
  }
}

// respond 回答服务端发来的请求（mcp/elicit、mcp/sample）。
export async function respond(id: string, result: unknown): Promise<void> {
  try {
    await http.post("/api/rpc", { jsonrpc: "2.0", id, result });
  } catch (err) {
    throw normalize(err);
  }
}

function normalize(err: unknown): Error {
  if (err instanceof RpcError) return err;
  if (err instanceof AxiosError) {
    if (err.response?.status === 401) return new AuthError();
    const msg = (err.response?.data as { error?: string } | undefined)?.error;
    return new Error(msg ?? err.message);
  }
  return err instanceof Error ? err : new Error(String(err));
}

export interface InputImage {
  data: string; // base64，不含 data: 前缀
  name: string;
}

export interface TurnParams {
  text: string;
  images?: InputImage[];
}

// 按 docs/rpc.md 的方法逐个封装，参数和结果都有类型。
export const rpc = {
  startTurn: (p: TurnParams) => call<{ turn: number }>("turn/start", p),
  queueTurn: (p: TurnParams) => call<{ queued?: number; turn?: number }>("turn/queue", p),
  unqueue: () => call<{ removed: number }>("turn/unqueue"),
  cancel: () => call<{ cancelled: boolean }>("turn/cancel"),
  sendSubagent: (id: string, text: string) => call<object>("subagent/send", { id, text }),
  cancelSubagent: (id: string) => call<object>("subagent/cancel", { id }),
  newSession: () => call<object>("session/new"),
  listSessions: (all = false) => call<{ sessions: SessionInfo[] }>("session/list", { all }),
  resume: (selector: string) => call<{ notice: string }>("session/resume", { selector }),
  tree: () => call<Tree>("session/tree"),
  navigate: (turn: number) => call<{ notice: string }>("session/navigate", { turn }),
  rename: (path: string, name: string) => call<object>("session/rename", { path, name }),
  remove: (path: string) => call<object>("session/delete", { path }),
  compact: (focus: string, keepLast: boolean) =>
    call<{ tokensBefore: number; tokensAfter: number; dropped: number }>("session/compact", { focus, keepLast }),
  models: () => call<{ models: ModelInfo[] }>("model/list"),
  switchModel: (ref: string) => call<{ model: string; effort: string; notice: string }>("model/switch", { ref }),
  efforts: () => call<EffortList>("effort/list"),
  setEffort: (name: string) => call<{ effort: string; notice: string }>("effort/set", { name }),
};
