import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { mountApp } from "./App";
import { connectEvents } from "./api/events";
import { rpc } from "./api/rpc";
import { defaults, readPreferences } from "./lib/preferences";
import type { Info, Snapshot } from "./protocol/types";

vi.mock("./api/events", () => ({ connectEvents: vi.fn() }));
vi.mock("./api/rpc", () => ({ rpc: {
  listSessions: vi.fn(async () => ({ sessions: [] })),
  title: vi.fn(async () => ({ notice: "已生成标题", failed: null })),
  tidy: vi.fn(async () => ({ notice: "整理完成", failed: null })),
  archive: vi.fn(async () => ({})), unarchive: vi.fn(async () => ({})),
  resume: vi.fn(async () => ({ notice: "" })),
  tree: vi.fn(async () => ({ current: 0, nodes: [] })),
  navigate: vi.fn(async () => ({ notice: "" })),
  pickWorkspace: vi.fn(async () => ({ supported: false })),
  workspaceRoots: vi.fn(async () => ({ roots: ["C:\\", "D:\\"], home: "C:\\Users\\smy" })),
  workspaceFolders: vi.fn(),
  newSession: vi.fn(async () => ({})),
  deleteModel: vi.fn(async () => ({ notice: "已删除" })),
  models: vi.fn(async () => ({ providers: ["test"], default: "test/model", fastModel: "", revision: "1", models: [{ ref: "test/model", provider: "test", model: "model", current: true, contextWindow: 10000 }] })),
  modelProvider: vi.fn(), discoverModels: vi.fn(), saveModels: vi.fn(async () => ({ notice: "已保存模型" })),
  switchModel: vi.fn(async () => ({ notice: "已切换" })),
  settings: vi.fn(),
  setEnabled: vi.fn(async () => ({ notice: "已保存" })),
  efforts: vi.fn(async () => ({ current: "low", levels: [{ name: "high", detail: "" }] })),
  setEffort: vi.fn(async () => ({ notice: "已切换" })),
  instructions: vi.fn(), saveInstruction: vi.fn(),
  memories: vi.fn(), readMemory: vi.fn(), saveMemory: vi.fn(), setMemory: vi.fn(),
  context: vi.fn(), setContext: vi.fn(), reloadSettings: vi.fn(),
  subagents: vi.fn(), sendSubagent: vi.fn(async () => ({})), cancelSubagent: vi.fn(async () => ({})),
  startWorkflow: vi.fn(async () => ({ turn: 1 })),
  stopWorkflow: vi.fn(async () => ({})),
  readPlan: vi.fn(async () => ({ id: "abc", text: "# 已审阅\n正文", path: "abc.md" })),
  executePlan: vi.fn(async () => ({ turn: 2 })),
  cron: vi.fn(), parseCron: vi.fn(),
  startTurn: vi.fn(async () => ({ turn: 1 })),
} }));

const info: Info = {
  protocolVersion: 1, version: "test", model: "test/model", provider: "test", cwd: "/project", dataDir: "/data",
  tools: ["read"], vision: false, effort: "low", available: true, notices: ["工具未启用"],
};
const snapshot: Snapshot = { seq: 1, sessionPath: "", info, history: [], live: [], queue: { items: [] }, requests: [] };
const host = document.createElement("div");
let dispose: (() => void) | undefined;
let dispatch: Parameters<typeof connectEvents>[0];

beforeEach(() => {
  vi.stubGlobal("IntersectionObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener: vi.fn(), removeEventListener: vi.fn() }));
  Object.assign(HTMLElement.prototype, { scrollIntoView: vi.fn() });
  // jsdom 还没有原生模态框方法；焦点与 Esc 在浏览器中验证。
  Object.assign(HTMLDialogElement.prototype, { showModal: vi.fn(), close: vi.fn() });
  vi.mocked(connectEvents).mockImplementation((send) => {
    dispatch = send;
    dispatch({ type: "snapshot", snap: snapshot, now: 0 });
    return () => {};
  });
  document.body.append(host);
});

afterEach(() => {
  dispose?.();
  dispose = undefined;
  host.remove();
  Reflect.deleteProperty(HTMLElement.prototype, "scrollIntoView");
  Reflect.deleteProperty(HTMLDialogElement.prototype, "showModal");
  Reflect.deleteProperty(HTMLDialogElement.prototype, "close");
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  localStorage.clear();
});

async function click(title: string) {
  const button = Array.from(host.querySelectorAll("button")).find((b) => b.textContent?.trim() === title || b.ariaLabel === title);
  expect(button, title).toBeDefined();
  button!.click();
  await Promise.resolve();
}

function paste(target: EventTarget, files: File[], items = files, text = "") {
  const event = Object.assign(new Event("paste", { bubbles: true, cancelable: true }), {
    clipboardData: { files, items: items.map(file => ({ kind: "file", getAsFile: () => file })), getData: () => text },
  });
  target.dispatchEvent(event);
  return event.defaultPrevented;
}

it("未聚焦输入框时可直接粘贴截图，files 和 items 不会重复添加，读取期间不会只发文字", async () => {
  dispose = mountApp(host);
  const input = host.querySelector("textarea")!;
  input.value = "看图";
  input.dispatchEvent(new Event("input"));
  const image = new File(["png"], "截图.png", { type: "image/png" });
  expect(paste(document.body, [image])).toBe(true);
  expect(document.activeElement).toBe(input);
  input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter" }));
  expect(rpc.startTurn).not.toHaveBeenCalled();
  await vi.waitFor(() => expect(host.querySelectorAll('img[alt="截图.png"]')).toHaveLength(1));
  await click("发送");
  expect(rpc.startTurn).toHaveBeenCalledWith({ text: "看图", images: [{ name: "截图.png", data: "cG5n" }] });
});

it("仅有剪贴板 items 时支持多图，移除一张后可只发图片", async () => {
  dispose = mountApp(host);
  const input = host.querySelector("textarea")!;
  input.focus();
  const images = [new File(["a"], "a.png", { type: "image/png" }), new File(["b"], "b.jpg", { type: "image/jpeg" })];
  expect(paste(input, [], images)).toBe(true);
  await vi.waitFor(() => expect(host.querySelectorAll('button[aria-label="移除"]')).toHaveLength(2));
  await click("移除");
  await click("发送");
  expect(rpc.startTurn).toHaveBeenCalledWith({ text: "", images: [{ name: "b.jpg", data: "Yg==" }] });
});

it("图片粘贴不抢搜索框和弹窗的焦点，纯文字仍走原生粘贴", async () => {
  dispose = mountApp(host);
  const image = new File(["png"], "截图.png", { type: "image/png" });
  const search = host.querySelector<HTMLInputElement>('input[placeholder="搜索会话"]')!;
  search.focus();
  expect(paste(search, [image])).toBe(false);
  expect(document.activeElement).toBe(search);
  expect(paste(host.querySelector("textarea")!, [], [], "文字")).toBe(false);
  await click("设置");
  expect(paste(document.body, [image])).toBe(false);
  await click("关闭设置");
  expect(paste(document.body, [new File(["svg"], "a.svg", { type: "image/svg+xml" })])).toBe(true);
  expect(host.textContent).toContain("不支持这种图片格式");
});

it("自定义快捷按钮保留多行提示词和顺序，点击只追加到已有草稿", async () => {
  dispose = mountApp(host);
  await click("了解项目");
  const input = host.querySelector("textarea")!, draft = input.value;
  await click("设置");
  await click("快捷按钮");
  await click("添加按钮");
  const name = host.querySelector<HTMLInputElement>("dialog input")!;
  const prompt = host.querySelector<HTMLTextAreaElement>("dialog textarea")!;
  name.value = "  补测试  ";
  prompt.value = "  ";
  prompt.dispatchEvent(new Event("input"));
  await click("保存按钮");
  expect(readPreferences().starters).toEqual(defaults.starters);
  prompt.value = "检查遗漏的分支。\n补充测试：\n";
  prompt.dispatchEvent(new Event("input"));
  await click("检查");
  await click("对话");
  await click("快捷按钮");
  expect(host.querySelector("dialog textarea")).toBe(prompt);
  await click("保存按钮");
  await click("上移 补测试");
  await click("下移 了解项目");
  await click("编辑 排查问题");
  host.querySelector<HTMLInputElement>("dialog input")!.value = "定位问题";
  await click("保存按钮");
  await click("关闭设置");
  const items = readPreferences().starters;
  expect(items.map(x => x.label)).toEqual(["审查改动", "了解项目", "补测试", "定位问题"]);
  expect(items[2]).toEqual({ label: "补测试", shape: "Check", prompt: prompt.value });
  expect(items[3].prompt).toBe(defaults.starters[2].prompt);
  await click("补测试");
  expect(input.value).toBe(`${draft}\n${prompt.value}`);
  expect(document.activeElement).toBe(input);
  expect(rpc.startTurn).not.toHaveBeenCalled();
  dispose();
  dispose = mountApp(host);
  await click("定位问题");
  expect(host.querySelector("textarea")!.value).toBe(items[3].prompt);
});

it("快捷按钮可以全部隐藏并恢复默认，取消编辑不改原文", async () => {
  vi.stubGlobal("confirm", vi.fn(() => true));
  dispose = mountApp(host);
  const group = host.querySelector(`button[title="${defaults.starters[0].prompt}"]`)!.parentElement!;
  await click("设置");
  await click("快捷按钮");
  await click("编辑 了解项目");
  host.querySelector<HTMLTextAreaElement>("dialog textarea")!.value = "未保存";
  await click("取消");
  expect(readPreferences().starters).toEqual(defaults.starters);
  for (const item of defaults.starters) await click(`删除 ${item.label}`);
  expect(readPreferences().starters).toEqual([]);
  expect(group.hidden).toBe(true);
  await click("恢复默认");
  expect(group.hidden).toBe(false);
  expect(Array.from(group.children, b => b.textContent)).toEqual(["了解项目", "审查改动", "排查问题"]);
});

it("忽略无效快捷按钮，不影响其他偏好", () => {
  for (const item of [null, { label: " ", prompt: "内容", shape: "Chat" }, { label: "按钮", prompt: "内容", shape: "constructor" }]) {
    localStorage.setItem("sprout.preferences", JSON.stringify({ starters: [item], fontSize: 18 }));
    expect(readPreferences()).toEqual({ ...defaults, fontSize: 18 });
  }
});

it("启动提示收进工作区，调整设置不会丢失草稿或触发请求", async () => {
  dispose = mountApp(host);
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
  select.dispatchEvent(new Event("change", { bubbles: true }));
  await click("关闭设置");
  expect(textarea.value).toBe(draft);
  const enter = async (props: KeyboardEventInit) => {
    textarea.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, ...props }));
  };
  await enter({});
  await enter({ ctrlKey: true, isComposing: true });
  await enter({ ctrlKey: true, shiftKey: true });
  expect(rpc.startTurn).not.toHaveBeenCalled();
  await enter({ ctrlKey: true });
  expect(rpc.startTurn).toHaveBeenCalledWith({ text: draft, images: [] });
});

it("输入框的模型菜单可以按渠道商搜索和键盘切换，保留原草稿", async () => {
  vi.mocked(rpc.models).mockResolvedValueOnce({ providers: ["test", "other"], default: "test/model", revision: "1", fastModel: "",
    models: ["test/model", "other/org/model"].map(ref => ({ ref, provider: ref.split("/")[0], model: ref.slice(ref.indexOf("/") + 1),
      protocol: "openai-chat", contextWindow: 100000, maxOutput: 2000, tools: true, vision: false, current: ref === "test/model" })) });
  dispose = mountApp(host);
  const draft = host.querySelector("textarea")!;
  draft.value = "草稿";
  draft.dispatchEvent(new Event("input"));
  await click("切换模型");
  expect(host.querySelector("dialog")).toBeNull();
  expect(rpc.efforts).not.toHaveBeenCalled();
  const list = host.querySelector('[role="listbox"][aria-label="切换模型"]')!;
  expect(list.querySelectorAll('[role="group"]')).toHaveLength(2);
  expect(list.querySelector('[aria-selected="true"]')?.ariaLabel).toBe("test/model");
  const search = host.querySelector<HTMLInputElement>('input[type="search"]')!;
  search.value = "OTHER";
  search.dispatchEvent(new Event("input"));
  expect(list.querySelectorAll('[role="option"]')).toHaveLength(1);
  search.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
  expect(rpc.switchModel).toHaveBeenCalledWith("other/org/model");
  expect(list.isConnected).toBe(false);
  expect(draft.value).toBe("草稿");
  expect(rpc.startTurn).not.toHaveBeenCalled();
});

it("思考程度独立加载，收起后旧菜单的请求不会覆盖新选择", async () => {
  let resolve!: (value: Awaited<ReturnType<typeof rpc.models>>) => void;
  vi.mocked(rpc.models).mockReturnValueOnce(new Promise(r => { resolve = r; }));
  dispose = mountApp(host);
  await click("切换模型");
  await click("思考程度");
  resolve({ providers: [], models: [], default: "", revision: "1", fastModel: "" });
  await Promise.resolve();
  expect(host.querySelector("dialog")).toBeNull();
  expect(host.querySelector('[role="listbox"][aria-label="思考程度"]')?.textContent).toContain("high");
  await click("high");
  expect(rpc.setEffort).toHaveBeenCalledWith("high");
  expect(host.querySelector('[aria-label="思考程度"]')?.ariaExpanded).toBe("false");
  expect(rpc.switchModel).not.toHaveBeenCalled();
  vi.mocked(rpc.efforts).mockResolvedValueOnce({ current: "", levels: [], unsupported: "未配置" });
  await click("思考程度");
  expect(host.textContent).toContain("当前模型不支持调整思考程度");
  document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  expect(document.activeElement?.ariaLabel).toBe("思考程度");
  expect(host.textContent).not.toContain("当前模型不支持调整思考程度");
});

it("模型菜单点外部收起，只有点管理模型才进入完整设置", async () => {
  dispose = mountApp(host);
  await click("切换模型");
  host.querySelector("textarea")!.dispatchEvent(new Event("pointerdown", { bubbles: true }));
  expect(host.querySelector('[aria-label="切换模型"]')?.ariaExpanded).toBe("false");
  await click("切换模型");
  await click("管理模型");
  expect(host.querySelector("dialog")?.textContent).toContain("添加渠道商");
});

it("运行期间快捷菜单禁用模型切换，思考档位可选，MCP 请求到达时收起", async () => {
  dispose = mountApp(host);
  dispatch({ type: "events", events: [{ kind: "turn.started", prompt: "测试", images: [] }], now: [1] });
  await click("切换模型");
  expect(host.querySelector<HTMLButtonElement>('[role="option"]')?.disabled).toBe(true);
  await click("思考程度");
  expect(host.querySelector<HTMLButtonElement>('[role="option"]')?.disabled).toBe(false);
  dispatch({ type: "request", req: { jsonrpc: "2.0", method: "mcp/elicitUrl", id: "q", params: { server: "fs", message: "授权", url: "https://example.org" } } });
  expect(host.querySelector('[aria-expanded="true"][aria-haspopup="listbox"]')).toBeNull();
  expect(host.textContent).toContain("拒绝");
});

it("运行中禁止切换模型，仍可切换思考档位；MCP 请求优先显示", async () => {
  dispose = mountApp(host);
  dispatch({ type: "events", events: [{ kind: "turn.started", prompt: "测试", images: [] }], now: [1] });
  await click("设置");
  await click("模型");
  expect(host.querySelector<HTMLButtonElement>('dialog button[aria-pressed="true"]')?.disabled).toBe(true);
  await click("high");
  expect(rpc.setEffort).toHaveBeenCalledWith("high");
  dispatch({ type: "request", req: { jsonrpc: "2.0", method: "mcp/elicitUrl", id: "q", params: { server: "fs", message: "授权", url: "https://example.org" } } });
  expect(host.querySelector("dialog")).toBeNull();
  expect(host.textContent).toContain("拒绝");
  dispatch({ type: "resolved", id: "q" });
  expect(host.querySelector("dialog")?.textContent).toContain("切换模型");
});

it("模型按供应商分组，筛选和搜索组合后用完整引用切换同名模型", async () => {
  dispose = mountApp(host);
  vi.mocked(rpc.models).mockResolvedValueOnce({ providers: ["one", "two"], default: "one/a", fastModel: "", revision: "1", models: ["one/a", "two/a", "two/b"].map(ref => ({
    ref, provider: ref.split("/")[0], model: ref.split("/")[1], protocol: "openai-chat", contextWindow: 1000, maxOutput: 100,
    tools: true, vision: false, current: ref === "one/a",
  })) });
  await click("设置");
  await click("模型");
  const section = host.querySelector("dialog section")!;
  expect(section.querySelectorAll("details")).toHaveLength(2);
  const provider = section.querySelector("select")!;
  provider.value = "two";
  provider.dispatchEvent(new Event("change"));
  const search = section.querySelector("input")!;
  search.value = "A";
  search.dispatchEvent(new Event("input"));
  const matches = section.querySelectorAll("details button[aria-pressed]");
  expect(matches).toHaveLength(1);
  (matches[0] as HTMLButtonElement).click();
  expect(rpc.switchModel).toHaveBeenCalledWith("two/a");
});

it("拉取模型不回传旧密钥，保留已有参数和锁定项，批量操作只影响筛选结果", async () => {
  const connection = { name: "test", baseUrl: "https://example.test/v1", protocol: "openai-chat", revision: "1" };
  vi.mocked(rpc.modelProvider).mockResolvedValueOnce({ ...connection, usesEnv: false, hasKey: true,
    locked: { model: "当前模型" }, models: { model: { contextWindow: 999 }, local: {} } });
  vi.mocked(rpc.discoverModels).mockResolvedValueOnce({ models: {
    model: { contextWindow: 123, vision: true }, "group/a": { maxOutput: 4096 }, "group/b": {}, unselected: {},
  } });
  dispose = mountApp(host);
  await click("设置");
  await click("模型");
  await click("拉取 test 的模型");
  await vi.waitFor(() => expect(host.textContent).toContain("拉取到 4 个模型"));
  expect(rpc.discoverModels).toHaveBeenCalledWith(connection);
  const dialog = host.querySelector("dialog dialog")!;
  expect(dialog.querySelector<HTMLInputElement>('input[type="password"]')!.value).toBe("");
  expect(dialog.querySelector<HTMLInputElement>('input[aria-label="model"]')!.disabled).toBe(true);
  await click("model 参数");
  expect(dialog.querySelector<HTMLInputElement>('input[type="number"]')!.value).toBe("999");
  await click("采用拉取值");
  expect(dialog.querySelector<HTMLInputElement>('input[type="number"]')!.value).toBe("123");
  const search = dialog.querySelector<HTMLInputElement>('input[type="search"]')!;
  search.value = "group";
  search.dispatchEvent(new Event("input"));
  await click("全选");
  expect(dialog.textContent).toContain("已选 4 / 共 5");
  await click("全不选");
  expect(dialog.textContent).toContain("已选 2 / 共 5");
  dialog.querySelector<HTMLInputElement>('input[aria-label="group/a"]')!.click();
  await click("group/a 参数");
  const field = dialog.querySelector<HTMLInputElement>('input[type="number"]')!;
  field.value = "128000";
  field.dispatchEvent(new Event("input"));
  await click("应用");
  expect(rpc.saveModels).toHaveBeenCalledWith({ ...connection, models: {
    model: { contextWindow: 123, vision: true }, local: {}, "group/a": { maxOutput: 4096, contextWindow: 128000 },
  } });
  expect(rpc.models).toHaveBeenCalledTimes(2);
});

it("可以先保存空渠道商，无需拉取模型", async () => {
  dispose = mountApp(host);
  await click("设置");
  await click("模型");
  await click("添加渠道商");
  const dialog = host.querySelector("dialog dialog")!;
  dialog.querySelector<HTMLInputElement>('input[placeholder="例如 my-api"]')!.value = "new";
  dialog.querySelector<HTMLInputElement>('input[type="url"]')!.value = "https://example.test/v1";
  dialog.querySelector<HTMLInputElement>('input[type="password"]')!.value = "dummy";
  await click("保存渠道商");
  expect(rpc.saveModels).toHaveBeenCalledWith(expect.objectContaining({ name: "new", models: {} }));
  expect(rpc.discoverModels).not.toHaveBeenCalled();
});

it("删除独立于切换，确认后更新引用，空渠道商仍能管理或删除", async () => {
  const confirm = vi.fn().mockReturnValueOnce(false).mockReturnValue(true);
  vi.stubGlobal("confirm", confirm);
  const current = { ref: "test/model", provider: "test", model: "model", protocol: "openai-chat", contextWindow: 1000, maxOutput: 100,
    tools: true, vision: false, current: true };
  const index = { providers: ["test", "other"], default: current.ref, fastModel: "", revision: "2", models: [current] };
  vi.mocked(rpc.models).mockResolvedValueOnce({ ...index, revision: "1", default: "other/org/a",
    models: [current, { ...current, provider: "other", ref: "other/org/a", model: "org/a", current: false }] }).mockResolvedValueOnce(index);
  dispose = mountApp(host);
  await click("设置");
  await click("模型");
  await click("删除渠道商 test");
  await click("删除模型 test/model");
  expect(confirm).not.toHaveBeenCalled();
  await click("删除模型 other/org/a");
  expect(confirm).toHaveBeenCalledWith(expect.stringContaining("默认模型将改为当前模型「test/model」"));
  expect(rpc.deleteModel).not.toHaveBeenCalled();
  await click("删除模型 other/org/a");
  expect(rpc.deleteModel).toHaveBeenCalledWith({ kind: "model", name: "other", model: "org/a", revision: "1", replacement: current.ref });
  await vi.waitFor(() => expect(host.textContent).toContain("暂无模型"));
  expect(host.querySelector('[aria-label="拉取 other 的模型"]')).not.toBeNull();
  await click("删除渠道商 other");
  expect(rpc.deleteModel).toHaveBeenLastCalledWith({ kind: "provider", name: "other", revision: "2" });
  await vi.waitFor(() => expect(host.querySelector('[aria-label="删除渠道商 other"]')).toBeNull());
  expect(rpc.switchModel).not.toHaveBeenCalled();
});

it("按模型搜索后删除渠道商仍提示全部模型和隐藏的快捷引用", async () => {
  const confirm = vi.fn(() => false);
  vi.stubGlobal("confirm", confirm);
  vi.mocked(rpc.models).mockResolvedValueOnce({ providers: ["test", "other"], revision: "3", default: "test/chat", fastModel: "other/mini",
    models: ["test/chat", "other/chat", "other/mini"].map(ref => ({ ref, provider: ref.split("/")[0], model: ref.split("/")[1],
      protocol: "openai-chat", contextWindow: 1000, maxOutput: 100, tools: true, vision: false, current: ref === "test/chat" })) });
  dispose = mountApp(host);
  await click("设置");
  await click("模型");
  const search = host.querySelector<HTMLInputElement>('dialog input[type="search"]')!;
  search.value = "other/chat";
  search.dispatchEvent(new Event("input"));
  await click("删除渠道商 other");
  expect(confirm).toHaveBeenCalledWith(expect.stringMatching(/全部 2 个模型.*\n快捷模型将改为当前模型「test\/chat」/));
  expect(rpc.deleteModel).not.toHaveBeenCalled();
});

it("新供应商拉取失败仍能手动添加，取消不会写入", async () => {
  vi.mocked(rpc.discoverModels).mockRejectedValueOnce(new Error("HTTP 404"));
  dispose = mountApp(host);
  await click("设置");
  await click("模型");
  await click("添加渠道商");
  const dialog = host.querySelector("dialog dialog")!;
  dialog.querySelector<HTMLInputElement>('input[placeholder="例如 my-api"]')!.value = "new";
  dialog.querySelector<HTMLInputElement>('input[type="url"]')!.value = "https://example.test/v1";
  dialog.querySelector<HTMLInputElement>('input[type="password"]')!.value = "dummy";
  Array.from(dialog.querySelectorAll("button")).find(b => b.textContent === "拉取模型")!.click();
  await vi.waitFor(() => expect(dialog.textContent).toContain("HTTP 404"));
  await click("手动添加");
  dialog.querySelector<HTMLInputElement>('input[placeholder="输入模型 ID"]')!.value = "org/m";
  await click("添加");
  expect(dialog.textContent).toContain("已选 1 / 共 1");
  await click("取消");
  expect(rpc.saveModels).not.toHaveBeenCalled();
});

it("设置按全局和项目级分区，插件组件随插件归组且没有独立开关", async () => {
  const plugin = { name: "项目插件", id: "demo", scope: "项目", version: "", enabled: true, description: "", error: "",
    hooks: 1, skills: ["demo:guide"], servers: ["demo:fs"], prompts: [], agents: [] };
  const server = { transport: "stdio", version: "", enabled: true, status: "connected" as const, tools: [{ name: "read", enabled: true }] };
  const skill = { path: "", description: "", enabled: true, broken: "" };
  vi.mocked(rpc.settings).mockResolvedValueOnce({
    tools: [{ name: "write", builtin: true, enabled: true, active: true }], plugins: [plugin], instructions: [],
    mcp: [{ ...server, name: "demo:fs", scope: "插件", pluginScope: "项目" }, { ...server, name: "docs", scope: "全局" },
      { ...server, name: "local", scope: "项目" }],
    skills: [{ ...skill, name: "demo:guide", scope: "插件", pluginScope: "项目" }, { ...skill, name: "review", scope: "全局" }],
    hooks: [{ event: "PreToolUse", name: "检查", matcher: "read", scope: "插件", pluginScope: "项目", dir: "/demo", timeoutMs: 5000, async: false, sequential: false }],
  });
  dispose = mountApp(host);
  await click("设置");
  const section = host.querySelector("dialog section")!;
  const group = (label: string) => section.querySelector(`[role="group"][aria-label="${label}"]`)!;
  await click("MCP");
  expect(Array.from(section.querySelectorAll("h3"), h => h.textContent)).toEqual(["全局", "项目级"]);
  expect(section.querySelector('[role="group"] + hr + [role="group"]')).toBe(group("项目级"));
  expect(section.textContent?.match(/全局|项目级/g)).toEqual(["全局", "项目级"]);
  expect(group("全局").textContent).toContain("docs");
  expect(group("项目级").textContent).toMatch(/demo:fs.*local/);
  expect(group("项目级").querySelectorAll("input")).toHaveLength(2);
  expect(group("项目级").querySelector('[aria-label="local / read"]')).not.toBeNull();
  await click("Skills");
  expect(group("项目级").textContent).toContain("demo:guide");
  expect(group("项目级").querySelector("input")).toBeNull();
  expect(group("全局").textContent).toContain("review");
  await click("Hooks");
  expect(group("项目级").textContent).toContain("检查");
  expect(group("全局").textContent).toContain("没有启用的钩子");
  await click("插件");
  expect(group("项目级").querySelector('[aria-label="demo"]')).not.toBeNull();
  await click("工具");
  expect(group("全局").textContent).toContain("write");
  expect(group("项目级").querySelector("input")).toBeNull();
  expect(group("项目级").textContent).toContain("MCP 页面");
});

it("扩展设置按需加载，开关写回后刷新；Hooks 只读、AGENTS.md 按纯文本显示", async () => {
  const data = {
    tools: [], plugins: [],
    mcp: [{ name: "fs", transport: "stdio", version: "v1", scope: "项目", enabled: true, status: "connected" as const, tools: [{ name: "read", enabled: true }] }],
    skills: [{ name: "demo", path: "demo/SKILL.md", description: "演示技能", enabled: true, scope: "全局", broken: "" }],
    hooks: [{ event: "PreToolUse", name: "检查", matcher: "read", scope: "项目", dir: "/work/.sprout", timeoutMs: 5000, async: false, sequential: false }],
    instructions: [{ scope: "项目", path: "/work/AGENTS.md", text: "<img src=x>规则" }],
  };
  vi.mocked(rpc.settings).mockResolvedValue(data);
  dispose = mountApp(host);
  await click("设置");
  expect(rpc.settings).not.toHaveBeenCalled();
  const section = host.querySelector("dialog section")!;
  await click("MCP");
  expect(section.textContent).toContain("已连接");
  section.querySelector<HTMLInputElement>('input[aria-label="fs / read"]')!.click();
  expect(rpc.setEnabled).toHaveBeenCalledWith({ kind: "mcp", name: "fs", tool: "read", enabled: false });
  await vi.waitFor(() => expect(section.textContent).toContain("已保存"));
  await click("Skills");
  expect(section.textContent).toContain("演示技能");
  dispatch({ type: "compacting", on: true });
  expect(section.querySelector("input")!.disabled).toBe(true);
  dispatch({ type: "compacting", on: false });
  section.querySelector("input")!.click();
  expect(rpc.setEnabled).toHaveBeenLastCalledWith({ kind: "skill", name: "demo", enabled: false });
  await click("Hooks");
  expect(section.textContent).toContain("PreToolUse");
  expect(section.querySelector("input")).toBeNull();
  vi.mocked(rpc.instructions).mockResolvedValueOnce({ files: data.instructions });
  await click("AGENTS.md");
  expect(section.querySelector("pre")?.textContent).toBe("<img src=x>规则");
  expect(section.querySelector("img")).toBeNull();
  expect(rpc.settings).toHaveBeenCalledTimes(3);
});

it("界面密度默认标准，紧凑即时生效并独立保留，不清空草稿或改变字号与宽度", async () => {
  localStorage.setItem("sprout.preferences", JSON.stringify({ fontSize: 14, contentWidth: 1100 }));
  dispose = mountApp(host);
  const input = host.querySelector("textarea")!;
  await click("了解项目");
  const draft = input.value;
  await click("设置");
  expect(host.firstElementChild!.hasAttribute("data-compact")).toBe(false);
  await click("紧凑");
  expect(host.firstElementChild!.hasAttribute("data-compact")).toBe(true);
  expect(readPreferences()).toMatchObject({ compact: true, fontSize: 14, contentWidth: 1100 });
  await click("关闭设置");
  expect(input.value).toBe(draft);
  dispose();
  dispose = mountApp(host);
  expect(host.firstElementChild!.hasAttribute("data-compact")).toBe(true);
  await click("设置");
  expect(Array.from(host.querySelectorAll('dialog button[aria-pressed="true"]'), b => b.textContent)).toContain("紧凑");
  await click("标准");
  expect(host.firstElementChild!.hasAttribute("data-compact")).toBe(false);
  expect(readPreferences()).toMatchObject({ compact: false, fontSize: 14, contentWidth: 1100 });
});

it("拖动内容宽度实时生效，铺满和恢复默认会保存且不丢失草稿", async () => {
  dispose = mountApp(host);
  await click("了解项目");
  const draft = host.querySelector("textarea")!.value;
  const width = () => host.querySelector("main")!.style.getPropertyValue("--content-w");
  expect(width()).toBe("892px");
  await click("设置");
  const slider = host.querySelector<HTMLInputElement>('input[type="range"]')!;
  for (const size of [1080, 1320]) {
    slider.value = String(size);
    slider.dispatchEvent(new Event("input"));
    expect(slider.isConnected).toBe(true);
    expect(slider.ariaValueText).toBe(`${size} px`);
    expect(width()).toBe(`${size}px`);
  }
  expect(readPreferences().contentWidth).toBe(1320);
  await click("铺满");
  expect(width()).toBe("100%");
  expect(slider.value).toBe(slider.max);
  expect(readPreferences().contentWidth).toBe("full");
  await click("默认");
  expect(width()).toBe("892px");
  expect(readPreferences().contentWidth).toBe(defaults.contentWidth);
  await click("关闭设置");
  expect(host.querySelector("textarea")!.value).toBe(draft);
});

it("会话和设置侧栏独立拖动，松手才保存，取消和恢复默认不丢草稿", async () => {
  dispose = mountApp(host);
  await click("了解项目");
  const draft = host.querySelector("textarea")!.value;
  function handle(name: string, initial: number, available: number) {
    const grip = host.querySelector<HTMLElement>(`[role="separator"][aria-label="${name}"]`)!;
    const panel = grip.previousElementSibling as HTMLElement;
    Object.defineProperty(grip.parentElement, "clientWidth", { value: available });
    Object.defineProperty(panel, "offsetWidth", { get: () => parseInt(panel.style.getPropertyValue("--panel-width")) || initial });
    grip.setPointerCapture = vi.fn();
    const pointer = (type: string, clientX: number) => grip.dispatchEvent(new PointerEvent(type, { pointerId: 1, isPrimary: true, clientX }));
    return { grip, panel, pointer };
  }
  const main = handle("会话侧栏宽度", 284, 1200);
  main.pointer("pointerdown", 284);
  main.pointer("pointermove", 380);
  expect(main.panel.offsetWidth).toBe(380);
  expect(readPreferences().sidebarWidth).toBe("auto");
  main.pointer("pointerup", 380);
  expect(readPreferences().sidebarWidth).toBe(380);
  main.pointer("pointerdown", 380);
  main.pointer("pointermove", 40);
  expect(main.panel.offsetWidth).toBe(224);
  main.pointer("pointercancel", 40);
  expect(main.panel.offsetWidth).toBe(380);
  await click("设置");
  const settings = handle("设置侧栏宽度", 220, 800);
  settings.pointer("pointerdown", 510);
  settings.pointer("pointermove", 950);
  settings.pointer("pointerup", 950);
  expect(settings.panel.offsetWidth).toBe(288);
  settings.grip.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft" }));
  expect(readPreferences()).toMatchObject({ sidebarWidth: 380, settingsWidth: 280 });
  settings.grip.dispatchEvent(new MouseEvent("dblclick"));
  expect(settings.panel.offsetWidth).toBe(220);
  expect(readPreferences()).toMatchObject({ sidebarWidth: 380, settingsWidth: "auto" });
  await click("关闭设置");
  main.grip.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter" }));
  expect(main.panel.offsetWidth).toBe(284);
  expect(host.querySelector("textarea")!.value).toBe(draft);
});

it("读偏好时忽略损坏的 JSON 和无效宽度，保留旧宽屏和有效开关", () => {
  localStorage.setItem("sprout.preferences", "{");
  expect(readPreferences()).toEqual(defaults);
  localStorage.setItem("sprout.preferences", JSON.stringify({ wide: true, fontSize: -8, previewTools: "false" }));
  expect(readPreferences()).toEqual({ ...defaults, contentWidth: 1080 });
  localStorage.setItem("sprout.preferences", JSON.stringify({ contentWidth: -1, sidebarWidth: 9999, settingsWidth: false, collapsed: true }));
  expect(readPreferences()).toEqual({ ...defaults, collapsed: true });
});

it("思考和工具预览按偏好展示，关闭预览后仍可展开原文", async () => {
  localStorage.setItem("sprout.preferences", JSON.stringify({ expandThinking: true, previewTools: false }));
  dispose = mountApp(host);
  dispatch({ type: "events", now: [1, 2, 3, 4], events: [
    { kind: "turn.started", prompt: "查看文件", images: [] },
    { kind: "message.completed", content: "", reasoning: "查看仓库", toolCalls: [], stopReason: "tool_calls", reasoningTokensEst: 12 },
    { kind: "tool.requested", name: "bash", id: "tool", arguments: '{"command":"ls"}' },
    { kind: "tool.finished", name: "bash", id: "tool", command: "ls", stdout: "README.md", stderr: "", background: false,
      exitCode: 0, truncated: false, timedOut: false, cancelled: false, durationMs: 20, content: "", error: "", images: [], tokensEst: 4 },
  ] });
  expect(host.textContent).toContain("查看仓库");
  expect(host.textContent).not.toContain("README.md");
  expect(host.textContent).toContain("成功");
  expect(host.textContent).toContain("约 4 token");
  await click("展开剩余 1 行");
  expect(host.textContent).toContain("README.md");
  expect(host.textContent).not.toContain("展开剩余");
  host.querySelector<HTMLButtonElement>('button[title="ls"]')!.click();
  expect(host.textContent).not.toContain("README.md");
});

it("工具失败时整行可展开，长路径和多行错误只在详情显示，收起后不占状态栏", () => {
  dispose = mountApp(host);
  const path = String.raw`D:\工作区\.sprout\memory\MEMORY.md`;
  const error = `无法访问 ${path}: GetFileAttributesEx ${path}\n\x1b[31mThe system cannot find the path specified.\x1b[0m`;
  dispatch({ type: "events", now: [1, 2, 3], events: [
    { kind: "turn.started", prompt: "检查记忆", images: [] },
    { kind: "tool.requested", id: "read-1", name: "read", arguments: JSON.stringify({ path }) },
    { kind: "tool.finished", id: "read-1", name: "read", command: path, stdout: "", stderr: "", error,
      background: false, exitCode: 0, truncated: false, timedOut: false, cancelled: false, durationMs: 1, content: error, images: [], tokensEst: 30 },
  ] });
  const head = () => Array.from(host.querySelectorAll("button")).find(b => b.title === path)!;
  expect(head().textContent).toBe(`read${path}失败`);
  expect(host.textContent).not.toContain("GetFileAttributesEx");
  head().querySelector("span:last-child > span")!.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  expect(host.querySelector("pre")?.textContent).toBe(`无法访问 ${path}: GetFileAttributesEx ${path}\nThe system cannot find the path specified.`);
  head().click();
  expect(host.textContent).not.toContain("GetFileAttributesEx");
});

it("热切换先预览、等快照才允许发送，失败恢复原会话和草稿", async () => {
  const sessions = ["A", "B"].map(path => ({ path, id: path, prompt: path, cwd: info.cwd, name: "", provider: "p", model: "m",
    turns: 1, current: path === "A", updated: "2026-12-18T12:00:00Z" }));
  vi.mocked(rpc.listSessions).mockResolvedValueOnce({ sessions });
  dispose = mountApp(host);
  const show = (path: string) => dispatch({ type: "snapshot", now: 1, snap: { ...snapshot, sessionPath: path, history: [
    { kind: "turn.started", prompt: `问题 ${path}`, images: [] }, { kind: "turn.finished", reason: "stop" },
  ] } });
  show("A");
  await Promise.resolve();
  const textarea = host.querySelector("textarea")!;
  const draft = (text: string) => { textarea.value = text; textarea.dispatchEvent(new Event("input")); };
  const session = (path: string) => host.querySelector<HTMLButtonElement>(`aside button[title^="${path}"]`)!;
  const send = () => host.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!;
  draft("A 草稿");
  session("B").click();
  await Promise.resolve();
  expect(send().disabled).toBe(true);
  show("B");
  expect(textarea.value).toBe("");
  draft("B 草稿");
  vi.mocked(rpc.resume).mockRejectedValueOnce(new Error("恢复失败"));
  session("A").click();
  expect(host.querySelector("main")?.textContent).toContain("问题 A");
  expect(textarea.value).toBe("A 草稿");
  expect(send().disabled).toBe(true);
  await vi.waitFor(() => expect(host.textContent).toContain("恢复失败"));
  expect(textarea.value).toBe("B 草稿");
  expect(host.querySelector("main")?.textContent).toContain("问题 B");
  expect(send().disabled).toBe(false);
  session("A").click();
  show("A");
  expect(textarea.value).toBe("A 草稿");
  expect(send().disabled).toBe(false);
  await click("会话树");
  await click("会话");
  await click("会话树");
  expect(rpc.tree).toHaveBeenCalledTimes(1);
  expect(rpc.listSessions).toHaveBeenCalledTimes(1);
});

it("冷切时可以写目标草稿，连点只请求首尾，旧快照不闪回也不解锁发送", async () => {
  const sessions = ["A", "B", "C", "D"].map(path => ({ path, id: path, prompt: `会话 ${path}`, cwd: info.cwd, name: "", provider: "p", model: "m",
    turns: 1, current: path === "A", updated: "2026-12-18T12:00:00Z" }));
  vi.mocked(rpc.listSessions).mockResolvedValueOnce({ sessions });
  dispose = mountApp(host);
  const show = (path: string) => dispatch({ type: "snapshot", now: 1, snap: { ...snapshot, sessionPath: path, history: [
    { kind: "turn.started", prompt: `问题 ${path}`, images: [] }, { kind: "turn.finished", reason: "stop" },
  ] } });
  show("A");
  await Promise.resolve();
  const select = (path: string) => host.querySelector<HTMLButtonElement>(`aside button[title^="会话 ${path}"]`)!.click();
  const main = host.querySelector("main")!, input = main.querySelector("textarea")!;
  const send = main.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!;
  select("B");
  select("C");
  select("D");
  expect(rpc.resume).toHaveBeenCalledTimes(1);
  expect(rpc.resume).toHaveBeenCalledWith("B");
  expect(main.textContent).not.toContain("问题 A");
  expect(main.textContent).toContain("会话 D");
  expect(input.readOnly || input.disabled).toBe(false);
  input.value = "写给 D";
  input.dispatchEvent(new Event("input"));
  expect(send.disabled).toBe(true);
  show("B");
  expect(rpc.resume).toHaveBeenCalledTimes(2);
  expect(rpc.resume).toHaveBeenLastCalledWith("D");
  expect(main.textContent).not.toContain("问题 B");
  expect(input.value).toBe("写给 D");
  expect(send.disabled).toBe(true);
  input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter" }));
  expect(rpc.startTurn).not.toHaveBeenCalled();
  show("D");
  expect(main.textContent).toContain("问题 D");
  expect(input.value).toBe("写给 D");
  expect(send.disabled).toBe(false);

  vi.mocked(rpc.resume).mockRejectedValueOnce(new Error("B 恢复失败"));
  select("B");
  select("A");
  await vi.waitFor(() => expect(rpc.resume).toHaveBeenLastCalledWith("A"));
  expect(input.value).toBe("");
  show("A");
  select("B");
  select("D");
  vi.mocked(rpc.resume).mockRejectedValueOnce(new Error("D 恢复失败"));
  show("B");
  await vi.waitFor(() => expect(main.textContent).toContain("问题 B"));
  expect(input.value).toBe("");
  select("D");
  expect(input.value).toBe("写给 D");
  show("D");
  send.click();
  expect(rpc.startTurn).toHaveBeenCalledWith({ text: "写给 D", images: [] });
});

it("会话树改问在分支快照后填入原问题，新建会话清空草稿", async () => {
  vi.mocked(rpc.tree).mockResolvedValueOnce({ current: 1, nodes: [{ turn: 1, parent: 0, prompt: "原问题", reply: "回答", images: 0, time: "" }] });
  dispose = mountApp(host);
  const snap = { ...snapshot, sessionPath: "A" };
  dispatch({ type: "snapshot", snap, now: 1 });
  await click("会话树");
  await click("改问这一轮");
  expect(rpc.navigate).toHaveBeenCalledWith(0);
  const input = host.querySelector("textarea")!;
  expect(input.value).toBe("");
  dispatch({ type: "snapshot", snap, now: 2 });
  expect(input.value).toBe("原问题");
  await click("新会话");
  await click("选择 /project");
  expect(input.value).toBe("");
  input.value = "新会话草稿";
  input.dispatchEvent(new Event("input"));
  dispatch({ type: "snapshot", snap: snapshot, now: 3 });
  expect(input.value).toBe("新会话草稿");
  await click("新会话");
  await click("选择 /project");
  dispatch({ type: "snapshot", snap: snapshot, now: 4 });
  expect(input.value).toBe("");
});

it("流式增量只替换正在生成的行，保留上方已完成的回答和子代理输入", () => {
  dispose = mountApp(host);
  dispatch({ type: "events", now: [1, 2, 3], events: [
    { kind: "turn.started", prompt: "检查", images: [] },
    { kind: "message.completed", content: "## 计划", reasoning: "", toolCalls: [], stopReason: "tool_calls", reasoningTokensEst: 0 },
    { kind: "tool.requested", id: "a", name: "agent", arguments: "{}" },
  ] });
  const heading = host.querySelector("main h2");
  expect(heading?.textContent).toBe("计划");
  const form = host.querySelector("main form")!;
  const input = form.querySelector("input")!;
  input.value = "补充";
  expect(form.querySelector<HTMLButtonElement>('button[type="button"]')?.hidden).toBe(true);
  dispatch({ type: "events", now: [4, 5], events: [
    { kind: "tool.finished", id: "a", name: "agent", command: "", stdout: "", stderr: "", exitCode: 0,
      truncated: false, timedOut: false, cancelled: false, durationMs: 4, content: "", error: "", images: [], tokensEst: 0, background: true },
    { kind: "message.delta", text: "接着" },
  ] });
  dispatch({ type: "events", now: [6], events: [{ kind: "message.delta", text: "处理" }] });
  expect(host.textContent).toContain("接着处理");
  expect(host.querySelector("main h2")).toBe(heading);
  expect(host.querySelector("main form input")).toBe(input);
  expect(input.value).toBe("补充");
  expect(form.querySelector<HTMLButtonElement>('button[type="button"]')?.hidden).toBe(false);
});

it("工作流由服务端驱动，计划只能在阅读全文后明确确认", async () => {
  dispose = mountApp(host);
  const input = host.querySelector("textarea")!;
  input.value = "/goal 验证构建";
  input.dispatchEvent(new Event("input"));
  await click("发送");
  expect(rpc.startWorkflow).toHaveBeenCalledWith("goal", "验证构建");
  expect(rpc.startTurn).not.toHaveBeenCalled();
  dispatch({ type: "info", info: { ...info, workflow: { kind: "goal", label: "第 1 轮", task: "验证构建" } } });
  await click("停止任务");
  expect(rpc.stopWorkflow).toHaveBeenCalledWith("goal");
  dispatch({ type: "info", info: { ...info, workflow: { kind: "plan", label: "只读调研", path: "abc.md" } } });
  await click("查看计划");
  expect(host.querySelector("dialog pre")?.textContent).toBe("# 已审阅\n正文");
  await click("继续讨论");
  expect(rpc.executePlan).not.toHaveBeenCalled();
  await click("查看计划");
  await click("确认执行");
  expect(rpc.executePlan).toHaveBeenCalledWith("abc", "# 已审阅\n正文");
});

it("技能候选尊重内置命令，发送保留原文供服务端展开", async () => {
  dispose = mountApp(host);
  dispatch({ type: "info", info: { ...info, skills: ["demo:check", "goal"] } });
  const input = host.querySelector("textarea")!;
  input.value = "/";
  input.dispatchEvent(new Event("input"));
  expect(host.textContent?.match(/\/goal /g)).toHaveLength(1);
  expect(host.textContent).toContain("/demo:check");
  input.value = "/demo:check 审查";
  input.dispatchEvent(new Event("input"));
  await click("发送");
  expect(rpc.startTurn).toHaveBeenCalledWith({ text: "/demo:check 审查", images: [], invokeSkill: true });
});

it("定时任务复用 cron 接口、取消删除不提交请求", async () => {
  const job = { id: 7, prompt: "整理日报", schedule: "daily 08:00", enable: true, running: false, cwd: "/project" };
  vi.mocked(rpc.cron).mockResolvedValue({ jobs: [job] });
  vi.stubGlobal("confirm", vi.fn(() => false));
  dispose = mountApp(host);
  await click("定时任务");
  expect(host.querySelector("dialog")?.textContent).toContain("整理日报");
  await click("删除");
  expect(window.confirm).toHaveBeenCalled();
  expect(rpc.cron).toHaveBeenCalledTimes(1);
  await click("暂停");
  expect(rpc.cron).toHaveBeenLastCalledWith("cron/pause", { id: 7 });
});

it("编辑说明保留原稿和换行；切标签不丢草稿，冲突后可以继续编辑", async () => {
  const doc = { scope: "项目", path: "/work/AGENTS.md", text: "旧规则\r\n" };
  vi.mocked(rpc.instructions).mockResolvedValueOnce({ files: [
    { scope: "全局", path: "/global/AGENTS.md", text: "预览", readOnly: "超过 32 KiB" }, doc,
  ] });
  vi.mocked(rpc.saveInstruction).mockRejectedValueOnce(new Error("文件已变化")).mockResolvedValueOnce({});
  dispose = mountApp(host);
  await click("设置");
  await click("AGENTS.md");
  const section = host.querySelector("dialog section")!;
  expect(section.querySelector('[aria-label="项目级"] pre')?.textContent).toContain("旧规则");
  expect(section.querySelector('[aria-label="全局"]')?.textContent).toContain("超过 32 KiB");
  await click("编辑");
  const input = section.querySelector("textarea")!;
  expect(input.value).toBe("旧规则\n");
  input.value = "新规则\n";
  input.dispatchEvent(new Event("input"));
  await click("外观");
  await click("AGENTS.md");
  expect(section.querySelector("textarea")).toBe(input);
  dispatch({ type: "compacting", on: true });
  await click("保存");
  expect(rpc.saveInstruction).not.toHaveBeenCalled();
  dispatch({ type: "compacting", on: false });
  input.dispatchEvent(new KeyboardEvent("keydown", { key: "s", ctrlKey: true }));
  await vi.waitFor(() => expect(section.textContent).toContain("文件已变化"));
  expect(input.value).toBe("新规则\n");
  expect(rpc.saveInstruction).toHaveBeenCalledWith(doc.path, "旧规则\r\n", "新规则\r\n");
  await click("保存");
  await vi.waitFor(() => expect(section.textContent).toContain("已保存，下轮生效"));
  expect(section.querySelectorAll("pre")[1].textContent).toContain("新规则");
});

it("记忆按层加载，保存时保留原稿和 Windows 换行", async () => {
  vi.mocked(rpc.memories).mockResolvedValueOnce({ scopes: [{ scope: "项目", dir: "/project/.sprout/memory", enabled: true, auto: false, files: ["MEMORY.md"] }] });
  vi.mocked(rpc.readMemory).mockResolvedValueOnce({ text: "原文\r\n" });
  vi.mocked(rpc.saveMemory).mockResolvedValueOnce({});
  dispose = mountApp(host);
  await click("设置");
  await click("记忆");
  expect(host.querySelector('[aria-label="项目级"] button[aria-label="MEMORY.md"]')?.textContent).toContain("编辑");
  await click("MEMORY.md");
  const input = host.querySelector<HTMLTextAreaElement>("dialog textarea")!;
  expect(input.value).toBe("原文\n");
  input.value = "新内容\n";
  await click("保存");
  expect(rpc.saveMemory).toHaveBeenCalledWith("项目", "MEMORY.md", "原文\r\n", "新内容\r\n");
});

it("无运行任务时也按作用域展示服务端加载的内置、自定义和插件子代理", async () => {
  vi.mocked(rpc.subagents).mockResolvedValueOnce({ tasks: [], types: [
    { name: "general", description: "通用子代理", scope: "全局", source: "内置", model: "" },
    { name: "explore", description: "只读调查", scope: "全局", source: "内置", model: "" },
    { name: "review", description: "审查项目", scope: "项目", source: "项目", model: "test/reviewer" },
    { name: "demo:guide", description: "插件向导", scope: "项目", source: "插件", model: "" },
  ] });
  dispose = mountApp(host);
  await click("设置");
  await click("子代理");
  const section = host.querySelector("dialog section")!;
  expect(section.textContent).toContain("当前没有运行中的子代理");
  expect(section.querySelector('[aria-label="全局"]')?.textContent).toMatch(/general内置 · 跟随主模型.*explore内置.*只读调查/);
  expect(section.querySelector('[aria-label="项目级"]')?.textContent).toMatch(/review自定义 · test\/reviewer.*demo:guide插件/);
  expect(section.querySelector("input")).toBeNull();
});

it("上下文按需获取，子代理只允许取消后台任务", async () => {
  vi.mocked(rpc.context).mockResolvedValue({ current: 400, estimated: 420, window: 8000, budget: 7000, limit: 8000, modelWindow: 9000,
    model: "p/m", messages: 2, toolCount: 0, parts: [{ name: "用户消息", tokens: 120 }], tools: null });
  vi.mocked(rpc.setContext).mockResolvedValue({ notice: "已设置" });
  vi.mocked(rpc.subagents).mockResolvedValueOnce({ types: [], tasks: [{ id: "a", description: "前台任务", background: false }, { id: "b", description: "后台任务", background: true }] });
  dispose = mountApp(host);
  await click("设置");
  await click("上下文");
  expect(host.querySelector("dialog progress")?.getAttribute("value")).toBe("120");
  await click("取消上限");
  expect(rpc.setContext).toHaveBeenCalledWith("off");
  await click("子代理");
  const input = host.querySelector<HTMLInputElement>('dialog input[aria-label="补充任务 a"]')!;
  input.value = "补充内容";
  input.closest("label")!.nextElementSibling!.dispatchEvent(new MouseEvent("click"));
  expect(rpc.sendSubagent).toHaveBeenCalledWith("a", "补充内容");
  await click("取消任务");
  expect(rpc.cancelSubagent).toHaveBeenCalledWith("b");
});

it("归档区单独加载，只移回不直接恢复对话", async () => {
  const row = { path: "old", id: "old", prompt: "旧对话", cwd: info.cwd, name: "", provider: "p", model: "m",
    turns: 1, current: false, updated: "2026-12-18T12:00:00Z" };
  vi.mocked(rpc.listSessions).mockResolvedValueOnce({ sessions: [row] }).mockResolvedValueOnce({ sessions: [] })
    .mockResolvedValueOnce({ sessions: [{ ...row, path: "archived/old" }] });
  dispose = mountApp(host);
  await Promise.resolve();
  await click("归档会话");
  expect(rpc.archive).toHaveBeenCalledWith("old");
  await click("归档");
  expect(rpc.listSessions).toHaveBeenLastCalledWith(true, true);
  await click("移回会话");
  expect(rpc.unarchive).toHaveBeenCalledWith("archived/old");
  expect(rpc.resume).not.toHaveBeenCalled();
});

it("批量标题不作为聊天发送，结束时刷新会话", async () => {
  dispose = mountApp(host);
  const input = host.querySelector("textarea")!;
  input.value = "/title all";
  input.dispatchEvent(new Event("input"));
  await click("发送");
  expect(rpc.title).toHaveBeenCalledWith(true);
  expect(rpc.startTurn).not.toHaveBeenCalled();
  dispatch({ type: "chore", name: "生成标题" });
  dispatch({ type: "progress", done: 2, total: 3 });
  expect(host.textContent).toContain("生成标题 2/3");
  dispatch({ type: "chore", name: "" });
  expect(rpc.listSessions).toHaveBeenCalledTimes(2);
});

it("新会话先选择工作区，可搜索历史目录、关闭或从组头直接新建", async () => {
  vi.mocked(rpc.listSessions).mockResolvedValueOnce({ sessions: [{ path: "A", id: "A", cwd: "/work/sprout", name: "", prompt: "任务",
    provider: "p", model: "m", turns: 1, current: false, updated: "2026-12-19T01:00:00Z" }] });
  dispose = mountApp(host);
  await click("了解项目");
  const draft = host.querySelector("textarea")!.value;
  await click("新会话");
  expect(rpc.newSession).not.toHaveBeenCalled();
  const input = host.querySelector<HTMLInputElement>("dialog input")!;
  input.value = "sprout";
  input.dispatchEvent(new Event("input"));
  expect(host.querySelector("dialog")?.textContent).not.toContain("/project");
  await click("关闭工作区选择");
  expect(host.querySelector("textarea")!.value).toBe(draft);
  await click("新会话");
  await click("选择 /work/sprout");
  expect(rpc.newSession).toHaveBeenCalledWith("/work/sprout");
  dispatch({ type: "snapshot", snap: { ...snapshot, info: { ...info, cwd: "/work/sprout" } }, now: 1 });
  expect(host.querySelector("header")?.textContent).toContain("sprout");
  await click("在 /work/sprout 新建会话");
  expect(rpc.newSession).toHaveBeenCalledTimes(2);
});

it("可粘贴含空格的工作目录，切换失败时保留原来的草稿和工作区", async () => {
  dispose = mountApp(host);
  await click("了解项目");
  const draft = host.querySelector("textarea")!.value;
  vi.mocked(rpc.newSession).mockRejectedValueOnce(new Error("目录不存在"));
  await click("新会话");
  const input = host.querySelector<HTMLInputElement>("dialog input")!;
  input.value = "D:\\新 项目";
  input.dispatchEvent(new Event("input"));
  input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter" }));
  expect(rpc.newSession).toHaveBeenCalledWith(input.value);
  await vi.waitFor(() => expect(host.textContent).toContain("目录不存在"));
  expect(host.querySelector("header")?.textContent).toContain("project");
  expect(host.querySelector("textarea")!.value).toBe(draft);
});

it("从盘符逐级浏览，点击上一级或面包屑不切换会话，确认才新建", async () => {
  const disk = { name: "D:\\", path: "D:\\" };
  const work = { name: "项目", path: "D:\\项目" };
  const target = { name: "新 文件夹", path: "D:\\项目\\新 文件夹" };
  vi.mocked(rpc.workspaceFolders).mockImplementation(async path => {
    if (path === disk.path) return { trail: [disk], folders: [work] };
    if (path === work.path) return { trail: [disk, work], folders: [target] };
    return { trail: [disk, work, target], folders: [] };
  });
  dispose = mountApp(host);
  await click("新会话");
  await click(disk.path);
  await vi.waitFor(() => expect(host.querySelector('button[aria-label="打开 项目"]')).not.toBeNull());
  await click("打开 项目");
  await click("打开 新 文件夹");
  expect(host.textContent).toContain("没有子文件夹");
  await click("上一级");
  expect(rpc.workspaceFolders).toHaveBeenLastCalledWith(work.path);
  await click("打开 新 文件夹");
  await click("项目");
  expect(rpc.workspaceFolders).toHaveBeenLastCalledWith(work.path);
  await click("打开 新 文件夹");
  expect(rpc.newSession).not.toHaveBeenCalled();
  await click("在此新建会话");
  expect(rpc.newSession).toHaveBeenCalledWith(target.path);
  expect(host.querySelector("dialog")).toBeNull();
});

it("浏览目录失败可继续选择，离开后晚到的目录列表不会覆盖最近项目", async () => {
  vi.mocked(rpc.workspaceFolders).mockRejectedValueOnce(new Error("无法访问磁盘"));
  dispose = mountApp(host);
  await click("新会话");
  await click("C:\\");
  await vi.waitFor(() => expect(host.textContent).toContain("无法访问磁盘"));
  type Listing = Awaited<ReturnType<typeof rpc.workspaceFolders>>;
  let finish!: (listing: Listing) => void;
  const slow = new Promise<Listing>(resolve => { finish = resolve; });
  vi.mocked(rpc.workspaceFolders).mockReturnValueOnce(slow);
  await click("主目录");
  await click("最近");
  finish({ trail: [{ path: "/home", name: "home" }], folders: [] });
  await slow;
  expect(host.textContent).toContain("最近工作区");
  expect(host.textContent).not.toContain("没有子文件夹");
  expect(rpc.newSession).not.toHaveBeenCalled();
});

it("本机直接选用系统文件夹，跳过网页弹窗，选好才新建", async () => {
  const path = "D:\\SmyProjects\\GitHub";
  vi.mocked(rpc.pickWorkspace).mockResolvedValueOnce({ supported: true, path });
  dispose = mountApp(host);
  await click("新会话");
  await vi.waitFor(() => expect(rpc.newSession).toHaveBeenCalledWith(path));
  expect(rpc.workspaceRoots).not.toHaveBeenCalled();
  expect(host.querySelector("dialog")).toBeNull();
});

it("取消系统文件夹选择不再弹网页窗口，不清空草稿", async () => {
  vi.mocked(rpc.pickWorkspace).mockResolvedValueOnce({ supported: true, path: "" });
  dispose = mountApp(host);
  await click("了解项目");
  const draft = host.querySelector("textarea")!.value;
  await click("新会话");
  expect(rpc.pickWorkspace).toHaveBeenCalledOnce();
  expect(rpc.newSession).not.toHaveBeenCalled();
  expect(rpc.workspaceRoots).not.toHaveBeenCalled();
  expect(host.querySelector("dialog")).toBeNull();
  expect(host.querySelector("textarea")!.value).toBe(draft);
});
