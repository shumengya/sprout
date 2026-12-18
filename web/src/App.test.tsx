import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "./App";
import { connectEvents } from "./api/events";
import { rpc } from "./api/rpc";
import { defaults, readPreferences } from "./lib/preferences";
import type { Info, Snapshot } from "./protocol/types";

vi.mock("./api/events", () => ({ connectEvents: vi.fn() }));
vi.mock("./api/rpc", () => ({ rpc: {
  listSessions: vi.fn(async () => ({ sessions: [] })),
  models: vi.fn(async () => ({ models: [{ ref: "test/model", current: true, contextWindow: 10000 }] })),
  efforts: vi.fn(async () => ({ current: "low", levels: [{ name: "high", detail: "" }] })),
  setEffort: vi.fn(async () => ({ notice: "已切换" })),
  startTurn: vi.fn(async () => ({ turn: 1 })),
} }));

const info: Info = {
  protocolVersion: 1, version: "test", model: "test/model", provider: "test", cwd: "/project", dataDir: "/data",
  tools: ["read"], vision: false, effort: "low", available: true, notices: ["工具未启用"],
};
const snapshot: Snapshot = { seq: 1, info, history: [], live: [], queue: { items: [] }, requests: [] };
const host = document.createElement("div");
let root: ReturnType<typeof createRoot>;
let dispatch: Parameters<typeof connectEvents>[0];

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener: vi.fn(), removeEventListener: vi.fn() }));
  // jsdom 还没有原生模态框方法；焦点与 Esc 在浏览器中验证。
  Object.assign(HTMLDialogElement.prototype, { showModal: vi.fn(), close: vi.fn() });
  vi.mocked(connectEvents).mockImplementation((send) => {
    dispatch = send;
    dispatch({ type: "snapshot", snap: snapshot, now: 0 });
    return () => {};
  });
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  Reflect.deleteProperty(HTMLDialogElement.prototype, "showModal");
  Reflect.deleteProperty(HTMLDialogElement.prototype, "close");
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  localStorage.clear();
});

async function click(title: string) {
  const button = Array.from(host.querySelectorAll("button")).find((b) => b.textContent?.trim() === title || b.ariaLabel === title);
  expect(button, title).toBeDefined();
  await act(async () => button!.click());
}

it("启动提示收进工作区，调整设置不会丢失草稿或触发请求", async () => {
  await act(async () => root.render(<App />));
  await click("了解项目");
  const textarea = host.querySelector("textarea")!;
  const draft = textarea.value;
  expect(draft).toContain("目录结构");
  expect(host.textContent).not.toContain("工具未启用");
  await click("1 条启动提示");
  expect(host.querySelector("dialog")?.textContent).toContain("工具未启用");
  await click("外观");
  await click("深色");
  await click("18");
  expect(document.documentElement.dataset.theme).toBe("dark");
  expect(readPreferences().fontSize).toBe(18);
  await click("对话");
  const select = host.querySelector("select")!;
  select.value = "modifier";
  act(() => { select.dispatchEvent(new Event("change", { bubbles: true })); });
  await click("关闭设置");
  expect(textarea.value).toBe(draft);
  const enter = async (props: KeyboardEventInit) => act(async () => {
    textarea.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, ...props }));
  });
  await enter({});
  await enter({ ctrlKey: true, isComposing: true });
  await enter({ ctrlKey: true, shiftKey: true });
  expect(rpc.startTurn).not.toHaveBeenCalled();
  await enter({ ctrlKey: true });
  expect(rpc.startTurn).toHaveBeenCalledWith({ text: draft, images: [] });
});

it("运行中禁止切换模型，仍可切换思考档位；MCP 请求优先显示", async () => {
  await act(async () => root.render(<App />));
  await act(async () => dispatch({ type: "events", events: [{ kind: "turn.started", prompt: "测试", images: [] }], now: [1] }));
  await click("切换模型");
  expect(host.querySelector<HTMLButtonElement>('dialog button[aria-pressed="true"]')?.disabled).toBe(true);
  await click("high");
  expect(rpc.setEffort).toHaveBeenCalledWith("high");
  act(() => dispatch({ type: "request", req: { jsonrpc: "2.0", method: "mcp/elicitUrl", id: "q", params: { server: "fs", message: "授权", url: "https://example.org" } } }));
  expect(host.querySelector("dialog")).toBeNull();
  expect(host.textContent).toContain("拒绝");
  await act(async () => dispatch({ type: "resolved", id: "q" }));
  expect(host.querySelector("dialog")?.textContent).toContain("切换模型");
});

it("读偏好时忽略损坏的 JSON 和无效字号，保留有效开关", () => {
  localStorage.setItem("sprout.preferences", "{");
  expect(readPreferences()).toEqual(defaults);
  localStorage.setItem("sprout.preferences", JSON.stringify({ wide: true, fontSize: -8, previewTools: "false" }));
  expect(readPreferences()).toEqual({ ...defaults, wide: true });
});

it("思考和工具预览按偏好展示，关闭预览后仍可展开原文", async () => {
  localStorage.setItem("sprout.preferences", JSON.stringify({ expandThinking: true, previewTools: false }));
  await act(async () => root.render(<App />));
  act(() => dispatch({ type: "events", now: [1, 2, 3, 4], events: [
    { kind: "turn.started", prompt: "查看文件", images: [] },
    { kind: "message.completed", content: "", reasoning: "查看仓库", toolCalls: [], stopReason: "tool_calls", reasoningTokensEst: 12 },
    { kind: "tool.requested", name: "bash", id: "tool", arguments: '{"command":"ls"}' },
    { kind: "tool.finished", name: "bash", id: "tool", command: "ls", stdout: "README.md", stderr: "", background: false,
      exitCode: 0, truncated: false, timedOut: false, cancelled: false, durationMs: 20, content: "", error: "", images: [], tokensEst: 4 },
  ] }));
  expect(host.textContent).toContain("查看仓库");
  expect(host.textContent).not.toContain("README.md");
  expect(host.textContent).toContain("成功");
  expect(host.textContent).toContain("约 4 token");
  await click("展开剩余 1 行");
  expect(host.textContent).toContain("README.md");
  expect(host.textContent).not.toContain("展开剩余");
  await act(async () => host.querySelector<HTMLButtonElement>('button[title="ls"]')!.click());
  expect(host.textContent).not.toContain("README.md");
});
