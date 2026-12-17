import { describe, expect, it } from "vitest";
import { commandOf, grepPreview } from "../lib/format";
import type { ToolResult, WireEvent } from "../protocol/types";
import { applyEvents, busyLabel, emptyTranscript, replay, type Entry } from "./transcript";

const result = (id: string, over: Partial<ToolResult> = {}): ToolResult => ({
  id,
  name: "bash",
  command: "ls",
  stdout: "a\nb",
  stderr: "",
  exitCode: 0,
  truncated: false,
  timedOut: false,
  cancelled: false,
  durationMs: 1200,
  content: "",
  error: "",
  images: [],
  tokensEst: 0,
  ...over,
});

const usage = (input: number, output: number, reasoning = 0, context = 0): WireEvent => ({
  kind: "usage",
  contextTokens: context,
  inputTokens: input,
  outputTokens: output,
  totalTokens: input + output,
  reasoningTokens: reasoning,
  cacheReadTokens: 0,
  cacheWriteTokens: 0,
});

const completed = (content: string, toolCalls: { id: string; name: string; arguments: string }[] = [], reasoning = ""): WireEvent => ({
  kind: "message.completed",
  content,
  reasoning,
  toolCalls,
  stopReason: toolCalls.length ? "tool_calls" : "stop",
  reasoningTokensEst: reasoning ? 10 : 0,
});

const kinds = (entries: Entry[]) => entries.map((e) => e.kind);

describe("transcript reducer", () => {
  it("搜索卡片显示条件，只在 grep 预览里省略目录", () => {
    const args = JSON.stringify({ pattern: "find  me", path: "D:\\repo", literal: true, ignore_case: true, glob: "*.go" });
    const stdout = "D:\\repo\\nested\\service.go:54:find  me /a/b:23: text";
    const t = applyEvents(emptyTranscript(), [
      { kind: "tool.requested", id: "g", name: "grep", arguments: args },
      { kind: "tool.finished", background: false, ...result("g", { name: "grep", command: "rg", stdout }) },
    ], 1000);
    expect(t.entries[0]).toMatchObject({ command: "「find  me」 · 字面匹配 · 忽略大小写 · glob=*.go · D:\\repo", result: { stdout } });
    expect(grepPreview(stdout)).toBe("service.go:54:find  me /a/b:23: text");
    expect(grepPreview("src/a.go:2:x")).toBe("a.go:2:x");
    expect(grepPreview("没有匹配结果。")).toBe("没有匹配结果。");
    expect(commandOf("glob", '{"pattern":"**/*.go","path":"src"}')).toBe("「**/*.go」 · src");
    expect(commandOf("read", '{"path":"src/a.go"}')).toBe("src/a.go");
  });

  it("命令结束后仍能展开查看 stdin 的原始缩进", () => {
    const args = JSON.stringify({ command: "cat", stdin: "  a\nb" });
    const t = applyEvents(emptyTranscript(), [
      { kind: "tool.requested", id: "c1", name: "bash", arguments: args },
      { kind: "tool.finished", background: false, ...result("c1", { command: "cat" }) },
    ], 1000);
    expect(t.entries[0]).toMatchObject({ command: "cat\n--- stdin ---\n  a\nb" });
  });

  it("一轮完整的对话：思维链、工具、回答、统计行", () => {
    let t = emptyTranscript();
    t = applyEvents(t, [{ kind: "turn.started", prompt: "看看目录", images: [] }], 1000);
    expect(t.running).toBe(true);
    t = applyEvents(t, [{ kind: "reasoning.delta", text: "想一" }, { kind: "reasoning.delta", text: "想" }], 1500);
    expect(busyLabel(t, false)).toBe("思考中");
    t = applyEvents(
      t,
      [
        completed("", [{ id: "c1", name: "bash", arguments: '{"command":"ls"}' }], "想一想"),
        usage(100, 20, 8),
        { kind: "tool.requested", id: "c1", name: "bash", arguments: '{"command":"ls"}' },
      ],
      2000,
    );
    expect(busyLabel(t, false)).toBe("执行 bash");
    t = applyEvents(t, [{ kind: "tool.finished", background: false, ...result("c1") }], 3000);
    t = applyEvents(t, [{ kind: "message.delta", text: "有 a" }, { kind: "message.delta", text: " 和 b" }], 3500);
    t = applyEvents(t, [completed("有 a 和 b"), usage(150, 10), { kind: "turn.finished", reason: "stop" }], 4000);

    expect(kinds(t.entries)).toEqual(["user", "thinking", "tool", "assistant", "stats"]);
    const think = t.entries[1] as Extract<Entry, { kind: "thinking" }>;
    expect(think.text).toBe("想一想");
    expect(think.tokens).toBe(8);
    expect(think.streaming).toBe(false);
    const tool = t.entries[2] as Extract<Entry, { kind: "tool" }>;
    expect(tool.status).toBe("done");
    expect(tool.command).toBe("ls");
    expect((t.entries[3] as Extract<Entry, { kind: "assistant" }>).text).toBe("有 a 和 b");
    const stats = (t.entries[4] as { text: string }).text;
    expect(stats).toContain("耗时 3.0s");
    expect(stats).toContain("首字 0.5s");
    expect(stats).toContain("输入 250");
    expect(t.running).toBe(false);
    expect(t.ctxTokens).toBe(150);
    expect(busyLabel(t, false)).toBe("");
  });

  it("增量一次性吐出来的网关：速度按整次调用的时间算", () => {
    let t = emptyTranscript();
    t = applyEvents(t, [{ kind: "turn.started", prompt: "问", images: [] }], 0);
    // 请求发出 10 秒后，思维链、正文、完成在 200 毫秒里到齐。
    t = applyEvents(t, [{ kind: "reasoning.delta", text: "想" }], 9800);
    t = applyEvents(t, [{ kind: "message.delta", text: "答" }], 9900);
    t = applyEvents(t, [completed("答", [{ id: "c1", name: "bash", arguments: "{}" }]), usage(100, 2000)], 10000);
    expect(t.speed).toBeCloseTo(200);
    // 工具执行的 5 秒不算；重试的退避也不算，请求是退避结束才重新发的。
    t = applyEvents(t, [{ kind: "tool.requested", id: "c1", name: "bash", arguments: "{}" }], 10000);
    t = applyEvents(t, [{ kind: "tool.finished", background: false, ...result("c1") }], 15000);
    t = applyEvents(t, [{ kind: "retrying", attempt: 1, max: 7, delayMs: 3000, reason: "503" }], 16000);
    t = applyEvents(t, [{ kind: "message.delta", text: "好" }], 23900);
    t = applyEvents(t, [completed("好"), usage(100, 2000)], 24000);
    expect(t.speed).toBeCloseTo(400);
    t = applyEvents(t, [{ kind: "turn.finished", reason: "stop" }], 24000);
    expect((t.entries[t.entries.length - 1] as { text: string }).text).toContain(" · 266.7 token/s · ");
  });

  it("最后一次调用才报整轮累计输出的网关：速度除以这几次调用的时间之和", () => {
    let t = emptyTranscript();
    t = applyEvents(t, [{ kind: "turn.started", prompt: "问", images: [] }], 0);
    // 第一次调用 4 秒：有一句话，报告输出 0。
    t = applyEvents(t, [{ kind: "message.delta", text: "我来查" }], 3900);
    t = applyEvents(t, [completed("我来查", [{ id: "c1", name: "bash", arguments: "{}" }]), usage(1000, 0)], 4000);
    expect(t.speed).toBe(0);
    t = applyEvents(t, [{ kind: "tool.requested", id: "c1", name: "bash", arguments: "{}" }], 4000);
    t = applyEvents(t, [{ kind: "tool.finished", background: false, ...result("c1") }], 9000);
    // 第二次调用 2 秒：只有工具调用，没有增量，报告输出 0。
    t = applyEvents(t, [completed("", [{ id: "c2", name: "bash", arguments: "{}" }]), usage(1200, 0)], 11000);
    t = applyEvents(t, [{ kind: "tool.requested", id: "c2", name: "bash", arguments: "{}" }], 11000);
    t = applyEvents(t, [{ kind: "tool.finished", background: false, ...result("c2") }], 16000);
    // 第三次调用 4 秒：报告整轮累计的 2000 token。
    t = applyEvents(t, [{ kind: "message.delta", text: "好了" }], 19900);
    t = applyEvents(t, [completed("好了"), usage(1400, 2000)], 20000);
    expect(t.speed).toBeCloseTo(200);
    t = applyEvents(t, [{ kind: "turn.finished", reason: "stop" }], 20000);
    expect((t.entries[t.entries.length - 1] as { text: string }).text).toContain(" · 200.0 token/s · ");

    // 没算完的时间不带进下一轮。
    t = applyEvents(t, [{ kind: "turn.started", prompt: "问", images: [] }], 20000);
    t = applyEvents(t, [completed("", [{ id: "c3", name: "bash", arguments: "{}" }]), usage(1000, 0)], 24000);
    t = applyEvents(t, [{ kind: "turn.finished", reason: "cancelled" }], 24000);
    t = applyEvents(t, [{ kind: "turn.started", prompt: "问", images: [] }], 24000);
    t = applyEvents(t, [{ kind: "message.delta", text: "好" }], 25900);
    t = applyEvents(t, [completed("好"), usage(1000, 2000)], 26000);
    expect(t.speed).toBeCloseTo(1000);
  });

  it("重放历史：没有时间，统计行只写 token；完整消息补上思维链", () => {
    const t = replay([
      { kind: "turn.started", prompt: "问", images: [] },
      completed("答", [], "思考"),
      usage(10, 5),
      { kind: "turn.finished", reason: "stop" },
    ]);
    expect(kinds(t.entries)).toEqual(["user", "thinking", "assistant", "stats"]);
    const stats = (t.entries[3] as { text: string }).text;
    expect(stats).not.toContain("耗时");
    expect(stats).toContain("合计 15");
  });

  it("上下文占用优先用内核认定的值：网关报整轮累计时不照搬；旧会话没有它时退回输入", () => {
    const turn = (u: WireEvent) =>
      replay([{ kind: "turn.started", prompt: "问", images: [] }, completed("答"), u, { kind: "turn.finished", reason: "stop" }]);
    expect(turn(usage(482152, 5, 0, 65000)).ctxTokens).toBe(65000);
    expect(turn(usage(1200, 5)).ctxTokens).toBe(1200);
  });

  it("后台任务：卡片显示后台运行中，模型答完后状态是等待后台任务，结果送达后补一行说明", () => {
    let t = replay([], [{ kind: "turn.started", prompt: "q", images: [] }], 0);
    t = applyEvents(
      t,
      [
        completed("", [{ id: "a1", name: "agent", arguments: '{"description":"查找","agent":"explore","prompt":"p"}' }]),
        { kind: "tool.requested", id: "a1", name: "agent", arguments: '{"description":"查找","agent":"explore","prompt":"p"}' },
        { kind: "tool.finished", background: true, ...result("a1", { name: "agent", content: "已转入后台执行" }) },
        { kind: "subagent", id: "a1", agent: "explore", event: { kind: "tool.requested", id: "s1", name: "read", arguments: '{"path":"x.go"}' } },
        { kind: "subagent", id: "a1", agent: "explore", event: usage(500, 70) },
        completed("等报告"),
      ],
      10,
    );
    const card = t.entries.find((e) => e.kind === "tool") as Extract<Entry, { kind: "tool" }>;
    expect(card.status).toBe("background");
    expect(card.command).toBe("explore: 查找");
    expect(card.sub?.steps.map((s) => s.name)).toEqual(["read"]);
    expect(card.sub?.output).toBe(70);
    expect(busyLabel(t, false)).toBe("等待 1 个后台任务");
    expect(t.usage.output).toBe(70); // 子代理的用量计入总量
    expect(t.ctxTokens).toBe(0); // 但不是主对话的上下文占用

    t = applyEvents(t, [{ kind: "background.finished", message: "[后台任务已结束]", ...result("a1", { name: "agent", stdout: "报告" }) }], 20);
    const done = t.entries.find((e) => e.kind === "tool") as Extract<Entry, { kind: "tool" }>;
    expect(done.status).toBe("done");
    expect(done.result?.stdout).toBe("报告");
    expect((t.entries[t.entries.length - 1] as { text: string }).text).toContain("后台任务已结束：agent(explore: 查找)");
    expect(busyLabel(t, false)).toBe("生成中");
  });

  it("后台子代理跨轮显示，迟到的报告更新原卡片，不重新进入生成中", () => {
    const history: WireEvent[] = [
      { kind: "turn.started", prompt: "派出", images: [] },
      { kind: "tool.finished", background: true, ...result("sub", { name: "agent" }) },
      { kind: "turn.finished", reason: "stop" },
      { kind: "turn.started", prompt: "另一件事", images: [] },
      { kind: "turn.finished", reason: "cancelled" },
    ];
    const t = replay(history);
    expect(t.running).toBe(false);
    expect(busyLabel(t, false)).toBe("后台 1 个");
    const done = applyEvents(t, [{ kind: "background.finished", message: "完成", ...result("sub", { name: "agent", stdout: "报告" }) }], 20);
    expect(done.entries.filter(e => e.kind === "tool")).toMatchObject([{ status: "done", result: { stdout: "报告" } }]);
    expect(done.running).toBe(false);
    expect(busyLabel(done, false)).toBe("");
  });

  it("取消：半截回答只补一行说明，不重复“已取消”；停在运行中的卡片标成已取消", () => {
    let t = replay([], [{ kind: "turn.started", prompt: "q", images: [] }], 0);
    t = applyEvents(
      t,
      [
        { kind: "tool.requested", id: "c1", name: "bash", arguments: "{}" },
        { kind: "message.delta", text: "说到一半" },
        { kind: "interrupted", reason: "cancelled", content: "说到一半\n\n[对话中断：用户取消]", reasoning: "", partial: true },
        { kind: "turn.finished", reason: "cancelled" },
      ],
      5,
    );
    const texts = t.entries.map((e) => ("text" in e ? e.text : ""));
    expect(texts).toContain("[对话中断：用户取消]");
    expect(texts).not.toContain("已取消本轮对话。");
    const card = t.entries.find((e) => e.kind === "tool") as Extract<Entry, { kind: "tool" }>;
    expect(card.status).toBe("done");
    expect(card.result?.cancelled).toBe(true);
  });

  it("排队输入接进来时算同一轮", () => {
    const t = replay([
      { kind: "turn.started", prompt: "一", images: [] },
      { kind: "user.queued", prompt: "补充", images: [] },
      { kind: "turn.finished", reason: "stop" },
    ]);
    const users = t.entries.filter((e) => e.kind === "user") as Extract<Entry, { kind: "user" }>[];
    expect(users.map((u) => [u.text, u.midTurn])).toEqual([
      ["一", false],
      ["补充", true],
    ]);
  });

  it("重试不进对话区，只在状态栏显示最新一次；有了输出就消失", () => {
    const retry = (attempt: number, reason: string): WireEvent => ({ kind: "retrying", attempt, max: 7, delayMs: attempt * 1000, reason });
    let t = applyEvents(emptyTranscript(), [{ kind: "turn.started", prompt: "q", images: [] }, retry(1, "超时"), retry(2, "TLS handshake timeout")], 0);
    expect(t.entries.map((e) => e.kind)).toEqual(["user"]);
    expect(busyLabel(t, false)).toBe("请求失败，重试中（2/7）：TLS handshake timeout");
    t = applyEvents(t, [{ kind: "message.delta", text: "好" }], 1);
    expect(t.retrying).toBeUndefined();
    expect(busyLabel(t, false)).toBe("生成中");
  });

  it("不改动传入的状态", () => {
    const a = replay([{ kind: "turn.started", prompt: "q", images: [] }]);
    const before = JSON.stringify(a);
    applyEvents(a, [{ kind: "message.delta", text: "x" }], 1);
    expect(JSON.stringify(a)).toBe(before);
  });
});
