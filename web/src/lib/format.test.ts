import { describe, expect, it } from "vitest";
import { outputLines, sanitize, toolStatus } from "./format";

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
