import { describe, expect, it } from "vitest";
import type { SessionInfo } from "../../protocol/types";
import { baseName, groupSessions, pathKey, shortAge } from "./groups";

const s = (id: string, cwd: string, updated: string): SessionInfo => ({
  id,
  path: `/s/${id}.jsonl`,
  prompt: id,
  name: "",
  cwd,
  provider: "p",
  model: "m",
  updated,
  turns: 1,
  current: false,
});

describe("groupSessions", () => {
  it("按工作目录分组，组内与组之间都按最近使用排序", () => {
    const groups = groupSessions(
      [
        s("a1", "D:\\work\\a", "2026-11-20T10:00:00Z"),
        s("b1", "D:\\work\\b", "2026-11-22T10:00:00Z"),
        s("a2", "d:\\Work\\A\\", "2026-11-21T10:00:00Z"), // 同一个目录的另一种写法
      ],
      "D:\\work\\a",
    );
    expect(groups.map((g) => g.name)).toEqual(["b", "a"]);
    expect(groups[1].sessions.map((x) => x.id)).toEqual(["a2", "a1"]);
    expect(groups[1].current).toBe(true);
    expect(groups[0].current).toBe(false);
  });

  it("当前工作目录还没有会话时也列出一组，排在最前", () => {
    const groups = groupSessions([s("x", "/home/u/x", "2026-11-22T10:00:00Z")], "/home/u/new");
    expect(groups.map((g) => [g.name, g.sessions.length, g.current])).toEqual([
      ["new", 0, true],
      ["x", 1, false],
    ]);
  });

  it("Unix 路径区分大小写", () => {
    expect(pathKey("/home/U")).not.toBe(pathKey("/home/u"));
    expect(pathKey("C:\\Users\\X\\")).toBe(pathKey("c:/users/x"));
  });

  it("目录名与根目录", () => {
    expect(baseName("D:\\shumengya\\Desktop\\树萌芽的工作区")).toBe("树萌芽的工作区");
    expect(baseName("/home/u/proj/")).toBe("proj");
    expect(baseName("D:\\")).toBe("D:\\");
    expect(baseName("/")).toBe("/");
  });
});

describe("shortAge", () => {
  const now = new Date("2026-11-23T12:00:00Z").getTime();
  it.each([
    ["2026-11-23T11:59:30Z", "刚刚"],
    ["2026-11-23T11:55:00Z", "5分钟"],
    ["2026-11-23T10:00:00Z", "2小时"],
    ["2026-11-20T12:00:00Z", "3天"],
    ["2026-11-14T12:00:00Z", "1周"],
    ["2026-09-20T12:00:00Z", "2个月"],
    ["2025-10-20T12:00:00Z", "1年"],
  ])("%s → %s", (iso, want) => {
    expect(shortAge(iso, now)).toBe(want);
  });
});

describe("同名的组", () => {
  it("补上父目录名，不同名的组不加", () => {
    const groups = groupSessions(
      [
        s("a", "D:\\SmyProjects\\agent-source\\sprout", "2026-11-22T10:00:00Z"),
        s("b", "D:\\old\\sprout", "2026-11-21T10:00:00Z"),
        s("c", "D:\\work\\other", "2026-11-20T10:00:00Z"),
      ],
      "",
    );
    expect(groups.map((g) => [g.name, g.hint])).toEqual([
      ["sprout", "agent-source"],
      ["sprout", "old"],
      ["other", ""],
    ]);
  });

  it("父目录名也一样时退回完整路径", () => {
    const groups = groupSessions(
      [s("a", "C:\\work\\sprout", "2026-11-22T10:00:00Z"), s("b", "D:\\work\\sprout", "2026-11-21T10:00:00Z")],
      "",
    );
    expect(groups.map((g) => g.hint)).toEqual(["C:\\work\\sprout", "D:\\work\\sprout"]);
  });
});
