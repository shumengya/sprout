import type { ContextReport, InstructionFile, MemoryScope, ReloadKind, CronMethod, CronRequest, CronResult, WorkflowInfo, WorkflowKind, EffortList, ModelList, ModelDeletion, ModelParams, ProviderConfig, ProviderSettings, RuntimeSettings, SessionInfo, SettingChange, Tree } from "../protocol/types";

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

// 长任务没有固定的响应时限。服务端请求的回答返回 202，没有 JSON 正文。
async function post(message: object) {
  const headers: Record<string, string> = { "Content-Type": "application/json", "X-Sprout": "1" };
  if ("method" in message && (message.method === "session/resume" || message.method === "session/navigate")) {
    headers.Prefer = "return=minimal";
  }
  const res = await fetch("/api/rpc", {
    method: "POST",
    headers,
    body: JSON.stringify({ jsonrpc: "2.0", ...message }),
  });
  if (res.status === 401) throw new AuthError();
  if (!res.ok) {
    const body = await res.json().catch(() => null);
    throw new Error(body?.error || `HTTP ${res.status}`);
  }
  return res;
}

export async function call<T>(method: string, params?: unknown): Promise<T> {
  const res = await post({ id: ++nextId, method, params });
  const data = await res.json();
  if (data.error) throw new RpcError(data.error.code, data.error.message);
  return data.result as T;
}

export async function respond(id: string, result: unknown): Promise<void> {
  await post({ id, result });
}

export interface WorkspaceFolder { name: string; path: string }

export interface InputImage {
  data: string; // base64，不含 data: 前缀
  name: string;
}

export interface TurnParams {
  invokeSkill?: boolean;
  text: string;
  images?: InputImage[];
}

// 按 docs/rpc.md 的方法逐个封装，参数和结果都有类型。
export const rpc = {
  startWorkflow: (kind: WorkflowKind, text: string) => call<{ turn?: number }>("workflow/start", { kind, text }),
  stopWorkflow: (kind: WorkflowKind) => call<object>("workflow/stop", { kind }),
  workflow: () => call<{ workflow: WorkflowInfo | null }>("workflow/status"),
  readPlan: () => call<{ id: string; text: string; path: string }>("plan/read"),
  executePlan: (id: string, text: string) => call<{ turn: number }>("plan/execute", { id, text }),
  parseCron: (text: string) => call<{ method: CronMethod; params: CronRequest }>("cron/parse", { text }),
  cron: (method: CronMethod, params?: CronRequest) => call<CronResult>(method, params),
  startTurn: (p: TurnParams) => call<{ turn: number }>("turn/start", p),
  queueTurn: (p: TurnParams) => call<{ queued?: number; turn?: number }>("turn/queue", p),
  unqueue: () => call<{ removed: number }>("turn/unqueue"),
  cancel: () => call<{ cancelled: boolean }>("turn/cancel"),
  subagents: () => call<{
    types: { name: string; description: string; source: string; scope: string; model: string }[];
    tasks: { id: string; description: string; background: boolean }[];
  }>("subagent/list"),
  context: () => call<ContextReport>("context/get"),
  setContext: (limit: string) => call<{ notice: string }>("context/set", { limit }),
  reloadSettings: (kind: ReloadKind) => call<{ notice: string }>("settings/reload", { kind }),
  instructions: () => call<{ files: InstructionFile[] }>("instructions/list"),
  saveInstruction: (path: string, before: string, text: string) => call<object>("instructions/save", { path, before, text }),
  memories: () => call<{ scopes: MemoryScope[] }>("memory/list"),
  setMemory: (scope: string, options: { enabled: boolean } | { auto: boolean }) => call<object>("memory/set", { scope, ...options }),
  readMemory: (scope: string, name: string) => call<{ text: string }>("memory/read", { scope, name }),
  saveMemory: (scope: string, name: string, before: string, text: string) => call<object>("memory/save", { scope, name, before, text }),
  deleteMemory: (scope: string, name: string) => call<object>("memory/delete", { scope, name }),
  organizeMemory: (scope: string) => call<{ notice: string }>("memory/organize", { scope }),
  sendSubagent: (id: string, text: string) => call<object>("subagent/send", { id, text }),
  cancelSubagent: (id: string) => call<object>("subagent/cancel", { id }),
  pickWorkspace: () => call<{ supported: boolean; path?: string }>("workspace/pick"),
  workspaceRoots: () => call<{ roots: string[]; home: string }>("workspace/list"),
  workspaceFolders: (path: string) => call<{ trail: WorkspaceFolder[]; folders: WorkspaceFolder[] }>("workspace/list", { path }),
  newSession: (cwd?: string) => call<object>("session/new", cwd ? { cwd } : undefined),
  listSessions: (all = false, archived = false) => call<{ sessions: SessionInfo[] }>("session/list", { all, archived }),
  archive: (path: string) => call<object>("session/archive", { path }),
  unarchive: (path: string) => call<object>("session/unarchive", { path }),
  title: (all: boolean) => call<{ notice: string; failed: string[] | null }>("session/title", { all }),
  tidy: () => call<{ notice: string; failed: string[] | null }>("session/tidy"),
  resume: (selector: string) => call<{ notice: string }>("session/resume", { selector }),
  tree: () => call<Tree>("session/tree"),
  navigate: (turn: number) => call<{ notice: string }>("session/navigate", { turn }),
  rename: (path: string, name: string) => call<object>("session/rename", { path, name }),
  remove: (path: string) => call<object>("session/delete", { path }),
  compact: (focus: string, keepLast: boolean) =>
    call<{ tokensBefore: number; tokensAfter: number; dropped: number }>("session/compact", { focus, keepLast }),
  modelProvider: (name: string) => call<ProviderSettings>("model/provider", { name }),
  discoverModels: (params: ProviderConfig & { apiKey?: string }) => call<{ models: Record<string, ModelParams> }>("model/discover", params),
  saveModels: (params: ProviderConfig & { apiKey?: string; models: Record<string, ModelParams> }) => call<{ notice: string }>("model/save", params),
  deleteModel: (params: ModelDeletion) => call<{ notice: string }>("model/delete", params),
  models: () => call<ModelList>("model/list"),
  settings: () => call<RuntimeSettings>("settings/list"),
  setEnabled: (change: SettingChange) => call<{ notice: string }>("settings/set", change),
  switchModel: (ref: string) => call<{ model: string; effort: string; notice: string }>("model/switch", { ref }),
  efforts: () => call<EffortList>("effort/list"),
  setEffort: (name: string) => call<{ effort: string; notice: string }>("effort/set", { name }),
};
