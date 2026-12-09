import { describe, expect, it } from "vitest";
import { changeCounts, diffRows, outputLines, sanitize, toolStatus } from "./format";

describe("sanitize", () => {
  it("去掉 ANSI 颜色与反显，保留正文", () => {
    // PowerShell 的 Select-String 会用反显标出匹配
    expect(sanitize("> \x1b[7m[features]\x1b[0m\n\x1b[1;31m错\x1b[m")).toBe("> [features]\n错");
  });

  it("去掉 OSC 序列与其他控制字符，制表符换成空格", () => {
    expect(sanitize("\x1b]0;标题\x07a\tb\r\x00c")).toBe("a    bc");
  });

  it("工具输出的行按清理后的内容切分", () => {
    const r = {
      id: "1", name: "bash", command: "", stdout: "\x1b[32mok\x1b[0m\n", stderr: "\x1b[33mwarn\x1b[0m",
      exitCode: 0, truncated: false, timedOut: false, cancelled: false, durationMs: 0, content: "", error: "", images: [], tokensEst: 0,
    };
    expect(outputLines(r)).toEqual(["ok", "warn"]);
  });
});

describe("toolStatus", () => {
  const base = {
    id: "1", name: "bash", command: "", stdout: "a\nb", stderr: "", exitCode: 0, truncated: false, timedOut: false,
    cancelled: false, durationMs: 3000, content: "", error: "", images: [], tokensEst: 1200,
  };
  it("成功：先写成功，再写行数、耗时、结果占的上下文", () => {
    expect(toolStatus(base)).toMatchObject({ label: "成功", tone: "ok", text: "成功 · 2 行 · 3.0s · 约 1.2k token" });
  });
  it("失败才写退出码", () => {
    expect(toolStatus({ ...base, exitCode: 2 })).toMatchObject({ label: "失败（退出码 2）", tone: "error" });
  });
  it("没有输出、没有估算", () => {
    expect(toolStatus({ ...base, stdout: "", tokensEst: 0, durationMs: 80 }).text).toBe("成功 · 无输出 · 80ms");
  });
});

describe("文件改动", () => {
  const change = {
    path: "/p/a.go", created: false, added: 2, removed: 1, truncated: false,
    hunks: [
      { oldStart: 9, newStart: 9, lines: [" keep", "-old", "+new1", "+new2"] },
      { oldStart: 40, newStart: 41, lines: [" ctx"] },
    ],
  };

  it("diffRows 给出行号：删除行用原文行号，片段之间插 gap", () => {
    expect(diffRows(change)).toEqual([
      { no: 9, op: " ", text: "keep" },
      { no: 10, op: "-", text: "old" },
      { no: 10, op: "+", text: "new1" },
      { no: 11, op: "+", text: "new2" },
      { no: 0, op: "gap", text: "" },
      { no: 41, op: " ", text: "ctx" },
    ]);
  });

  it("toolStatus 与 changeCounts 写增删行数，新建文件只写 +N", () => {
    const r = {
      id: "1", name: "edit", command: "", stdout: "已修改", stderr: "", exitCode: 0, truncated: false, timedOut: false,
      cancelled: false, durationMs: 3, content: "", error: "", images: [], tokensEst: 0, change,
    };
    expect(toolStatus(r)).toMatchObject({ label: "已修改", detail: "3ms", tone: "ok", text: "已修改 +2 -1 · 3ms" });
    expect(toolStatus({ ...r, name: "write" }).label).toBe("已覆盖");
    const created = { ...change, created: true, removed: 0 };
    expect(toolStatus({ ...r, name: "write", change: created }).label).toBe("已新建");
    expect(changeCounts(created)).toBe("+2");
  });
});
