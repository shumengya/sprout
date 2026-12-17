// 对话区的状态：一个纯函数把事件依次应用到状态上。实时推送和历史重放（快照、恢复会话）都走这里，
// 规则以 TUI 的 onEvent 为准（internal/tui/turn.go），见 docs/m4-webui.md §7.2。
//
// now 是收到事件的时刻（毫秒）；重放历史时为 undefined：记录里没有当初的耗时，统计行只写 token。

import type { ToolResult, UsageFields, WireEvent, WireImage } from "../protocol/types";
import { commandOf, describeCompacted, fmtSeconds, fmtTokens, interruptNote, toolStatus } from "../lib/format";

export interface SubStep {
  id: string;
  name: string;
  command: string;
  running: boolean;
  result?: ToolResult;
}

export interface SubRun {
  agent: string;
  steps: SubStep[];
  output: number;
  error?: string;
}

export type ToolStatus = "running" | "background" | "done";

export type Entry =
  | { kind: "user"; key: number; text: string; images: WireImage[]; midTurn: boolean }
  | { kind: "assistant"; key: number; text: string; streaming: boolean }
  | {
      kind: "thinking";
      key: number;
      text: string;
      streaming: boolean;
      startedAt?: number;
      durationMs?: number;
      tokens?: number; // 服务端报告的思维链 token
      est?: number; // 内核估算，服务端没报告时显示
    }
  | { kind: "tool"; key: number; id: string; name: string; command: string; status: ToolStatus; result?: ToolResult; sub?: SubRun }
  | { kind: "notice" | "warn" | "error" | "stats"; key: number; text: string };

export interface Usage {
  input: number; // 没命中缓存的输入
  output: number;
  cacheRead: number;
  cacheWrite: number;
}

interface TurnStats {
  start?: number;
  first?: number;
  calls: number;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  genTokens: number;
  genMs: number;
}

export interface Transcript {
  entries: Entry[];
  tools: Record<string, number>; // tool call id → entries 下标
  running: boolean;
  // awaitingBg：最近一次模型调用没有请求工具。这时还有后台任务的话，内核在等它们，而不是在生成。
  awaitingBg: boolean;
  usage: Usage;
  ctxTokens: number;
  speed: number;
  cur: number; // 正在流式追加的回答，-1 表示没有
  think: number; // 正在流式追加的思维链
  callThink: number; // 本次模型调用的思维链条目
  usageThink: number; // 等 usage 补上思维链 token 的条目
  // retrying 是正在退避等待的那次重试；不进对话区，只显示在状态栏，收到别的事件就清掉（与 TUI 一致）。
  retrying?: { attempt: number; max: number; reason: string };
  thinkShown: boolean;
  genStart?: number;
  callStart?: number; // 这次模型请求发出的时刻：首个增量之前最后一个事件的时刻
  // 已经完成、但输出 token 还没算进速度的那些调用的时间：pendGenMs 从首个增量到完成，pendWholeMs 从请求发出到完成。
  // streamed 表示刚完成的这次调用收到过增量。算法与 TUI 的 updateSpeed 一致。
  pendGenMs: number;
  pendWholeMs: number;
  streamed: boolean;
  interrupted: boolean;
  stats: TurnStats;
  nextKey: number;
}

const emptyStats = (start?: number): TurnStats => ({
  start,
  calls: 0,
  input: 0,
  output: 0,
  cacheRead: 0,
  cacheWrite: 0,
  genTokens: 0,
  genMs: 0,
});

export function emptyTranscript(): Transcript {
  return {
    entries: [],
    tools: {},
    running: false,
    awaitingBg: false,
    usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
    ctxTokens: 0,
    speed: 0,
    cur: -1,
    think: -1,
    callThink: -1,
    usageThink: -1,
    thinkShown: false,
    pendGenMs: 0,
    pendWholeMs: 0,
    streamed: false,
    interrupted: false,
    stats: emptyStats(),
    nextKey: 1,
  };
}

// replay 从空状态重建：快照、恢复会话时用。历史部分没有时间，live 部分是这一轮已经推送过的事件。
export function replay(history: WireEvent[], live: WireEvent[] = [], now?: number): Transcript {
  let t = applyEvents(emptyTranscript(), history, undefined);
  t = applyEvents(t, live, now);
  return t;
}

// applyEvents 依次应用一批事件，返回新状态。内部在一份拷贝上修改，被改动的条目都换成新对象，
// React 据此只重绘变了的条目。now 可以是每个事件各自的到达时刻：页面按帧合批处理事件，
// 用处理时刻算速度会把一帧里到的增量当成同时生成的。
export function applyEvents(state: Transcript, events: WireEvent[], now: number | number[] | undefined): Transcript {
  if (events.length === 0) return state;
  const d: Transcript = {
    ...state,
    entries: state.entries.slice(),
    tools: { ...state.tools },
    usage: { ...state.usage },
    stats: { ...state.stats },
  };
  events.forEach((e, i) => apply(d, e, Array.isArray(now) ? now[i] : now));
  return d;
}

// NewEntry 是去掉 key 的条目；Omit 对联合类型不分配，要手动分配一次。
type NewEntry = Entry extends unknown ? (Entry extends infer E ? (E extends Entry ? Omit<E, "key"> : never) : never) : never;

function add(d: Transcript, e: NewEntry): number {
  d.entries.push({ ...e, key: d.nextKey++ } as Entry);
  return d.entries.length - 1;
}

function patch<K extends Entry["kind"]>(d: Transcript, i: number, p: Partial<Extract<Entry, { kind: K }>>) {
  d.entries[i] = { ...d.entries[i], ...p } as Entry;
}

// 与 TUI 的 burstSpeed 一致：有的网关攒完整段回答才把增量一次性吐出来，首个增量到完成只有几十毫秒，
// 按它算出来是上万 token/s（现实里最快的推理服务约 3000），这时改按整次调用的时间算。
const burstSpeed = 5000;

function markGen(d: Transcript, now?: number) {
  if (now === undefined || d.genStart !== undefined) return;
  d.genStart = now;
  if (d.stats.first === undefined && d.stats.start !== undefined) d.stats.first = now;
}

function endThink(d: Transcript, now?: number) {
  if (d.think < 0) return;
  const t = d.entries[d.think];
  if (t.kind === "thinking") {
    patch<"thinking">(d, d.think, {
      streaming: false,
      durationMs: t.startedAt !== undefined && now !== undefined ? now - t.startedAt : t.durationMs,
    });
  }
  d.think = -1;
}

function endAnswer(d: Transcript) {
  if (d.cur >= 0 && d.entries[d.cur].kind === "assistant") patch<"assistant">(d, d.cur, { streaming: false });
  d.cur = -1;
}

function countUsage(d: Transcript, u: UsageFields) {
  const input = Math.max(u.inputTokens - u.cacheReadTokens - u.cacheWriteTokens, 0);
  d.usage.input += input;
  d.usage.output += u.outputTokens;
  d.usage.cacheRead += u.cacheReadTokens;
  d.usage.cacheWrite += u.cacheWriteTokens;
}

function apply(d: Transcript, e: WireEvent, now?: number) {
  // usage 紧跟在同一次调用的 message.completed 之后；中间隔了别的事件就不再属于那次调用。
  const pending = d.usageThink;
  d.usageThink = -1;
  // 退避结束后的任何事件都说明这次重试已经有了结果。
  if (e.kind !== "retrying") d.retrying = undefined;
  switch (e.kind) {
    case "reasoning.delta":
    case "message.delta":
    case "tool.requested":
    case "user.queued":
    case "background.finished":
      d.awaitingBg = false;
  }
  // 还没开始输出时，最后收到的那个事件（本轮开始、上一批工具结束、排队消息送达）之后紧跟着就是模型请求。
  // message.completed 是这次请求的结果：只有工具调用的回应没有增量，它一来就到这里。
  if (d.genStart === undefined && e.kind !== "reasoning.delta" && e.kind !== "message.delta" && e.kind !== "message.completed") {
    d.callStart = now;
  }

  switch (e.kind) {
    case "turn.started":
      add(d, { kind: "user", text: e.prompt, images: e.images ?? [], midTurn: false });
      d.running = true;
      d.stats = emptyStats(now);
      break;
    case "user.queued":
      add(d, { kind: "user", text: e.prompt, images: e.images ?? [], midTurn: true });
      break;
    case "reasoning.delta": {
      markGen(d, now);
      if (d.think < 0) {
        d.think = add(d, { kind: "thinking", text: "", streaming: true, startedAt: now });
        d.callThink = d.think;
        d.thinkShown = true;
      }
      const t = d.entries[d.think] as Extract<Entry, { kind: "thinking" }>;
      patch<"thinking">(d, d.think, { text: t.text + e.text });
      break;
    }
    case "message.delta": {
      markGen(d, now);
      endThink(d, now);
      if (d.cur < 0) d.cur = add(d, { kind: "assistant", text: "", streaming: true });
      const a = d.entries[d.cur] as Extract<Entry, { kind: "assistant" }>;
      patch<"assistant">(d, d.cur, { text: a.text + e.text });
      break;
    }
    case "message.completed": {
      d.streamed = d.genStart !== undefined;
      if (now !== undefined) {
        if (d.genStart !== undefined) d.pendGenMs += now - d.genStart;
        if (d.callStart !== undefined) d.pendWholeMs += now - d.callStart;
      }
      d.genStart = undefined;
      d.awaitingBg = (e.toolCalls ?? []).length === 0;
      endThink(d, now);
      // 没收到增量（非流式服务或历史重放）时，用完整内容补上思维链和正文。
      if (!d.thinkShown && e.reasoning) {
        d.callThink = add(d, { kind: "thinking", text: e.reasoning, streaming: false });
      }
      if (d.callThink >= 0) patch<"thinking">(d, d.callThink, { est: e.reasoningTokensEst });
      d.thinkShown = false;
      d.usageThink = d.callThink;
      d.callThink = -1;
      if (d.cur < 0 && e.content) add(d, { kind: "assistant", text: e.content, streaming: false });
      else if (d.cur >= 0) patch<"assistant">(d, d.cur, { text: e.content || (d.entries[d.cur] as { text: string }).text, streaming: false });
      d.cur = -1;
      break;
    }
    case "tool.requested":
      endThink(d, now);
      endAnswer(d);
      d.tools[e.id] = add(d, { kind: "tool", id: e.id, name: e.name, command: commandOf(e.name, e.arguments), status: "running" });
      break;
    case "tool.finished": {
      let i = d.tools[e.id];
      if (i === undefined) {
        // 被取消而没来得及执行的调用没有 tool.requested
        i = add(d, { kind: "tool", id: e.id, name: e.name, command: e.command, status: "running" });
        d.tools[e.id] = i;
      }
      const t = d.entries[i] as Extract<Entry, { kind: "tool" }>;
      patch<"tool">(d, i, {
        status: e.background ? "background" : "done",
        result: e.background ? undefined : e,
        command: t.command || e.command,
      });
      break;
    }
    case "background.finished": {
      let i = d.tools[e.id];
      if (i === undefined) {
        i = add(d, { kind: "tool", id: e.id, name: e.name, command: e.command, status: "done" });
        d.tools[e.id] = i;
      }
      const t = d.entries[i] as Extract<Entry, { kind: "tool" }>;
      patch<"tool">(d, i, { status: "done", result: e });
      const what = t.command ? `${e.name}(${t.command.split(/\s+/).join(" ")})` : e.name;
      add(d, { kind: "notice", text: `后台任务已结束：${clip(what, 80)} · ${toolStatus(e).text}` });
      break;
    }
    case "usage": {
      countUsage(d, e);
      const s = d.stats;
      s.calls++;
      s.input += Math.max(e.inputTokens - e.cacheReadTokens - e.cacheWriteTokens, 0);
      s.output += e.outputTokens;
      s.cacheRead += e.cacheReadTokens;
      s.cacheWrite += e.cacheWriteTokens;
      // 与 TUI 一致：优先内核认定的值，旧会话没有它时退回服务端报告的输入。
      const ctx = e.contextTokens || e.inputTokens;
      if (ctx > 0) d.ctxTokens = ctx;
      // 没报告输出的调用（把 agent 包成模型接口的网关，最后一次才报整轮累计）先把时间记着，和后面报告了输出的那次一起算。
      if (e.outputTokens > 0) {
        let ms = d.pendGenMs;
        if (e.outputTokens > burstSpeed * (ms / 1000)) ms = d.pendWholeMs;
        d.pendGenMs = d.pendWholeMs = 0;
        if (d.streamed && ms > 0) {
          d.speed = e.outputTokens / (ms / 1000);
          s.genTokens += e.outputTokens;
          s.genMs += ms;
        }
      }
      if (pending >= 0 && e.reasoningTokens > 0) patch<"thinking">(d, pending, { tokens: e.reasoningTokens });
      break;
    }
    case "compacted":
      add(d, { kind: "notice", text: describeCompacted(e) });
      if (!e.error) d.ctxTokens = e.tokensAfter;
      break;
    case "retrying":
      // 重试是暂时状态，不写进对话区；重试成功后的输出、或最终失败的报错才是对话的一部分。
      d.retrying = { attempt: e.attempt, max: e.max, reason: e.reason };
      if (now !== undefined) d.callStart = now + e.delayMs; // 退避结束才重新发请求
      break;
    case "interrupted": {
      endThink(d, now);
      endAnswer(d);
      // 正文已经流式显示过（partial），只补一行说明；一个字都没收到时，把写进历史的那条消息显示出来。
      if (!e.partial && e.content) {
        d.interrupted = true;
        add(d, { kind: "assistant", text: e.content, streaming: false });
      } else {
        const note = interruptNote(e.content);
        if (note) {
          d.interrupted = true;
          add(d, { kind: "notice", text: note });
        }
      }
      break;
    }
    case "error":
      add(d, { kind: "error", text: e.message });
      break;
    case "subagent":
      onSubagent(d, e.id, e.agent, e.event);
      break;
    case "turn.finished":
      finishTurn(d, e.reason, now);
      break;
  }
}

function onSubagent(d: Transcript, callID: string, agent: string, inner: WireEvent) {
  if (inner.kind === "usage") countUsage(d, inner);
  const i = d.tools[callID];
  if (i === undefined) return; // 恢复会话时用量记录排在工具卡片之前，只记花费
  const t = d.entries[i] as Extract<Entry, { kind: "tool" }>;
  const sub: SubRun = t.sub ? { ...t.sub, steps: t.sub.steps.slice() } : { agent, steps: [], output: 0 };
  switch (inner.kind) {
    case "tool.requested":
      sub.steps.push({ id: inner.id, name: inner.name, command: commandOf(inner.name, inner.arguments), running: true });
      break;
    case "tool.finished": {
      const j = sub.steps.findIndex((s) => s.id === inner.id);
      const step: SubStep = { id: inner.id, name: inner.name, command: inner.command, running: false, result: inner };
      if (j < 0) sub.steps.push(step);
      else sub.steps[j] = { ...sub.steps[j], running: false, result: inner };
      break;
    }
    case "usage":
      sub.output += inner.outputTokens;
      break;
    case "error":
      sub.error = inner.message;
      break;
    default:
      return;
  }
  patch<"tool">(d, i, { sub });
}

function finishTurn(d: Transcript, reason: string, now?: number) {
  endThink(d, now);
  endAnswer(d);
  d.running = false;
  d.awaitingBg = false;
  d.thinkShown = false;
  d.callThink = d.usageThink = -1;
  d.genStart = undefined;
  d.pendGenMs = d.pendWholeMs = 0;
  // 轮次异常结束时可能还有卡片停在“运行中”，不能让它一直转下去。
  d.entries.forEach((e, i) => {
    if (e.kind === "tool" && e.status !== "done" && !(e.name === "agent" && e.status === "background")) {
      patch<"tool">(d, i, {
        status: "done",
        result: { ...(e.result ?? blankResult(e.id, e.name)), cancelled: true, error: "已取消" },
      });
    }
  });
  if (reason === "cancelled" && !d.interrupted) add(d, { kind: "notice", text: "已取消本轮对话。" });
  if (reason === "length") add(d, { kind: "notice", text: "模型输出被长度上限截断，回答可能不完整。" });
  d.interrupted = false;
  const line = statsLine(d.stats, now);
  if (line) add(d, { kind: "stats", text: line });
  d.stats = emptyStats();
}

function blankResult(id: string, name: string): ToolResult {
  return {
    id,
    name,
    command: "",
    stdout: "",
    stderr: "",
    exitCode: 0,
    truncated: false,
    timedOut: false,
    cancelled: false,
    durationMs: 0,
    content: "",
    error: "",
    images: [],
    tokensEst: 0,
  };
}

// statsLine 是每轮回答下方的统计行；没有任何用量时不显示。
function statsLine(s: TurnStats, now?: number): string {
  if (s.calls === 0) return "";
  const parts: string[] = [];
  if (s.start !== undefined && now !== undefined) parts.push("耗时 " + fmtSeconds(now - s.start));
  if (s.first !== undefined && s.start !== undefined) parts.push("首字 " + fmtSeconds(s.first - s.start));
  if (s.genTokens > 0 && s.genMs > 0) parts.push(`${(s.genTokens / (s.genMs / 1000)).toFixed(1)} token/s`);
  parts.push("输入 " + fmtTokens(s.input), "输出 " + fmtTokens(s.output));
  if (s.cacheRead + s.cacheWrite > 0) parts.push(`缓存 ${fmtTokens(s.cacheRead)}/${fmtTokens(s.cacheWrite)}`);
  parts.push("合计 " + fmtTokens(s.input + s.cacheRead + s.cacheWrite + s.output));
  return parts.join(" · ");
}

function clip(s: string, n: number): string {
  const r = Array.from(s);
  return r.length <= n ? s : r.slice(0, n).join("") + "…";
}

// busyLabel 描述正在做的事，与 TUI 状态栏的说法一致；空闲时返回空串。
export function busyLabel(t: Transcript, compacting: boolean): string {
  let running = 0;
  let bg = 0;
  let one = "";
  for (const e of t.entries) {
    if (e.kind !== "tool") continue;
    if (e.status === "running") {
      running++;
      one = e.name;
    } else if (e.status === "background") bg++;
  }
  let label = "";
  if (compacting) label = "压缩上下文";
  else if (running === 1) label = "执行 " + one;
  else if (running > 1) label = `并行执行 ${running} 个工具`;
  else if (t.running && t.retrying) label = `请求失败，重试中（${t.retrying.attempt}/${t.retrying.max}）：${t.retrying.reason}`;
  else if (t.think >= 0) label = "思考中";
  else if (t.running && t.awaitingBg && bg > 0) return `等待 ${bg} 个后台任务`;
  else if (t.running) label = "生成中";
  if (bg > 0) label += `${label ? " · " : ""}后台 ${bg} 个`;
  return label;
}
