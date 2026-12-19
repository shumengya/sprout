// docs/rpc.md 的 TypeScript 版本。字段名与线上一致（camelCase），改协议时两边一起改。

export interface WireImage {
  name: string;
  mediaType: string;
  bytes: number;
  path?: string;
  source?: string;
}

export interface WireToolCall {
  id: string;
  name: string;
  arguments: string;
}

// edit、write 对一个文件的改动。lines 每行首字符是 "+"（新增）、"-"（删除）或 " "（上下文）。
export interface FileChange {
  path: string;
  created: boolean;
  added: number;
  removed: number;
  hunks: { oldStart: number; newStart: number; lines: string[] }[];
  truncated: boolean; // 改动太多，hunks 只保留了前一部分
}

export interface ToolResult {
  id: string;
  name: string;
  command: string;
  stdout: string;
  stderr: string;
  exitCode: number;
  truncated: boolean;
  timedOut: boolean;
  cancelled: boolean;
  durationMs: number;
  content: string;
  error: string;
  images: WireImage[];
  tokensEst: number; // 内核对 content 的 token 估算：这次结果占进上下文的大致长度
  change?: FileChange; // 只有 edit、write 成功时才有
}

export interface UsageFields {
  inputTokens: number;
  outputTokens: number;
  totalTokens: number;
  reasoningTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  // 内核认定的上下文占用：服务端用量明显不是单次请求的（如网关报整轮累计）时是内核的估算。旧会话为 0。
  contextTokens: number;
}

// event 通知的 params。实时推送带 turn；session/current、session/resume 重放出的没有。
export type WireEvent = { turn?: number } & (
  | { kind: "turn.started"; automatic?: boolean; prompt: string; images: WireImage[] }
  | { kind: "user.queued"; prompt: string; images: WireImage[] }
  | { kind: "message.delta"; text: string }
  | { kind: "reasoning.delta"; text: string }
  | {
      kind: "message.completed";
      content: string;
      reasoning: string;
      toolCalls: WireToolCall[];
      stopReason: string;
      reasoningTokensEst: number;
    }
  | { kind: "tool.requested"; id: string; name: string; arguments: string }
  | ({ kind: "tool.finished"; background: boolean } & ToolResult)
  | ({ kind: "background.finished"; message: string } & ToolResult)
  | ({ kind: "usage" } & UsageFields)
  | { kind: "retrying"; attempt: number; max: number; delayMs: number; reason: string }
  | {
      kind: "compacted";
      mode: string;
      tokensBefore: number;
      tokensAfter: number;
      dropped: number;
      summary: string;
      error: string;
      manual: boolean;
      splitTurn: boolean;
    }
  | { kind: "interrupted"; reason: string; content: string; reasoning: string; partial: boolean }
  | { kind: "error"; message: string; retryable: boolean }
  | { kind: "turn.finished"; reason: string }
  | { kind: "subagent"; id: string; agent: string; model?: string; price?: { known: boolean; input: number; output: number; cacheRead: number; cacheWrite: number }; event: WireEvent }
);

export type EventKind = WireEvent["kind"];

export type WorkflowKind = "goal" | "loop" | "plan";
export interface WorkflowInfo {
  kind: WorkflowKind;
  label: string;
  task?: string;
  path?: string;
  next?: string;
}

export type CronMethod = "cron/list" | "cron/create" | "cron/pause" | "cron/resume" | "cron/run" | "cron/delete" | "cron/logs";
export interface CronRequest { id?: number; schedule?: string; prompt?: string; timezone?: string }
export interface CronResult {
  jobs: { id: number; prompt: string; schedule: string; timezone?: string; cwd: string; enable: boolean; running: boolean; next?: string }[];
  logs?: { started: string; finished: string; session?: string; error?: string }[];
}

export interface Info {
  contextWindow?: number;
  cost?: string;
  chore?: string;
  workflow?: WorkflowInfo;
  skills?: string[];
  protocolVersion: number;
  version: string;
  model: string;
  provider: string;
  cwd: string;
  dataDir: string;
  tools: string[];
  vision: boolean;
  effort: string;
  available: boolean;
  disabled?: string;
  notices: string[];
}

export interface QueueItem {
  text: string;
  images: WireImage[];
}

export interface SessionInfo {
  id: string;
  path: string;
  prompt: string;
  name: string;
  cwd: string;
  provider: string;
  model: string;
  updated: string;
  turns: number;
  current: boolean;
}

export interface TreeNode {
  turn: number;
  parent: number;
  prompt: string;
  reply: string;
  images: number;
  time: string;
}

export interface Tree {
  current: number;
  nodes: TreeNode[];
}

export interface ModelParams {
  contextWindow?: number;
  maxOutput?: number;
  tools?: boolean;
  vision?: boolean;
  maxTokensParam?: string;
}
export interface ProviderConfig {
  name: string;
  protocol: string;
  baseUrl: string;
  revision: string;
}
export interface ProviderSettings extends ProviderConfig {
  hasKey: boolean;
  usesEnv: boolean;
  locked: Record<string, string>;
  models: Record<string, ModelParams>;
}

export interface ModelList {
  providers: string[];
  revision: string;
  default: string;
  fastModel: string;
  models: ModelInfo[];
}
export type ModelDeletion = { name: string; revision: string; replacement?: string } &
  ({ kind: "model"; model: string } | { kind: "provider" });

export interface ModelInfo {
  ref: string;
  provider: string;
  model: string;
  protocol: string;
  contextWindow: number;
  maxOutput: number;
  tools: boolean;
  vision: boolean;
  current: boolean;
}

export interface EffortList {
  current: string;
  levels: { name: string; detail: string }[];
  unsupported?: string;
}

export interface MemoryScope { scope: string; dir: string; enabled: boolean; auto: boolean; files: string[] }
export interface ContextReport {
  current: number; estimated: number; window: number; modelWindow: number; budget: number; limit: number;
  parts: { name: string; tokens: number }[]; tools: { name: string; tokens: number }[] | null;
  model: string; messages: number; toolCount: number;
}
export type ReloadKind = "skills" | "plugins" | "mcp";
export interface InstructionFile {
  scope: string;
  path: string;
  text: string;
  readOnly?: string;
}

export interface RuntimeSettings {
  tools: { name: string; enabled: boolean; builtin: boolean; active: boolean }[];
  plugins: {
    id: string; name: string; scope: string; version: string; enabled: boolean; description: string; error: string;
    hooks: number; skills: string[] | null; servers: string[] | null; prompts: string[] | null; agents: string[] | null;
  }[];
  mcp: {
    name: string; scope: string; pluginScope?: string; transport: string; version: string; enabled: boolean;
    status: "connected" | "connecting" | "disconnected" | "failed" | "disabled" | "unsupported";
    tools: { name: string; enabled: boolean }[];
  }[];
  skills: { name: string; scope: string; pluginScope?: string; description: string; path: string; enabled: boolean; broken: string }[];
  hooks: { event: string; name: string; scope: string; pluginScope?: string; dir: string; matcher: string; async: boolean; sequential: boolean; timeoutMs: number }[];
  instructions: InstructionFile[];
}

export interface SettingChange {
  kind: "mcp" | "skill" | "plugin" | "tool";
  name: string;
  tool?: string;
  enabled: boolean;
}

// 服务端发给页面的请求（MCP 的 elicitation / sampling），见 docs/rpc.md「服务端请求」。
export interface ElicitField {
  name: string;
  title?: string;
  description?: string;
  kind: "string" | "number" | "integer" | "boolean" | "enum";
  choices?: string[];
  labels?: string[];
  required: boolean;
  default?: unknown;
}

export type ServerRequest =
  | { jsonrpc: "2.0"; id: string; method: "mcp/elicit"; params: { server: string; message: string; fields: ElicitField[] } }
  | { jsonrpc: "2.0"; id: string; method: "mcp/elicitUrl"; params: { server: string; message: string; url: string; elicitationId?: string } }
  | { jsonrpc: "2.0"; id: string; method: "mcp/sample"; params: { server: string; message: string } };

export interface Snapshot {
  seq: number;
  sessionPath: string;
  info: Info;
  history: WireEvent[];
  live: WireEvent[];
  queue: { items: QueueItem[] };
  requests: ServerRequest[];
}

// JSON-RPC 错误码（docs/rpc.md「错误码」）。
export const CodeBusy = -32001;
export const CodeUnavailable = -32002;
