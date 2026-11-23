// 会话列表按工作目录分组：每个工作目录一组，组内按最近使用排序，组之间按组里最近一次使用排序。

import type { SessionInfo } from "../../protocol/types";

export interface SessionGroup {
  key: string; // 归一化后的工作目录，用于比较与记住展开状态
  cwd: string; // 原样的工作目录，悬停时显示
  name: string; // 目录名
  hint: string; // 和别的组同名时用来区分的父目录名，不同名时为空
  sessions: SessionInfo[];
  current: boolean; // 是 sprout web 当前的工作目录
}

// pathKey 归一化路径用于比较：统一分隔符、去掉末尾分隔符；Windows 路径（带盘符或反斜杠）不区分大小写。
export function pathKey(p: string): string {
  let k = p.replace(/\\/g, "/");
  if (k.length > 1 && !/^[A-Za-z]:\/$/.test(k)) k = k.replace(/\/+$/, "");
  return /^[A-Za-z]:/.test(p) || p.includes("\\") ? k.toLowerCase() : k;
}

// baseName 是路径的最后一段；盘符根、/ 这类没有目录名的原样返回。
export function baseName(p: string): string {
  const parts = p.split(/[\\/]+/).filter(Boolean);
  const last = parts[parts.length - 1] ?? "";
  return last === "" || /^[A-Za-z]:$/.test(last) ? p : last;
}

const time = (s: SessionInfo) => new Date(s.updated).getTime() || 0;

// groupSessions 分组。当前工作目录即使还没有会话也列出一组，方便在里面开新会话。
export function groupSessions(list: SessionInfo[], currentCwd: string): SessionGroup[] {
  const cur = currentCwd ? pathKey(currentCwd) : "";
  const byKey = new Map<string, SessionGroup>();
  for (const s of list) {
    const cwd = s.cwd || "（未知目录）";
    const key = pathKey(cwd);
    let g = byKey.get(key);
    if (!g) {
      g = { key, cwd, name: baseName(cwd), hint: "", sessions: [], current: key === cur };
      byKey.set(key, g);
    }
    g.sessions.push(s);
  }
  if (cur && !byKey.has(cur)) {
    byKey.set(cur, { key: cur, cwd: currentCwd, name: baseName(currentCwd), hint: "", sessions: [], current: true });
  }
  const groups = [...byKey.values()];
  for (const g of groups) g.sessions.sort((a, b) => time(b) - time(a));
  disambiguate(groups);
  const latest = (g: SessionGroup) => (g.sessions[0] ? time(g.sessions[0]) : Number.MAX_SAFE_INTEGER);
  return groups.sort((a, b) => latest(b) - latest(a));
}

// parentName 是路径上一级目录的名字；没有上一级时为空。
function parentName(p: string): string {
  const parts = p.split(/[\\/]+/).filter(Boolean);
  return parts.length >= 2 ? parts[parts.length - 2] : "";
}

// disambiguate 给同名的组补上父目录名；父目录名也一样（比如不同盘符下的同名路径）时退回完整路径。
function disambiguate(groups: SessionGroup[]) {
  const byName = new Map<string, SessionGroup[]>();
  for (const g of groups) byName.set(g.name, [...(byName.get(g.name) ?? []), g]);
  for (const same of byName.values()) {
    if (same.length < 2) continue;
    const parents = same.map((g) => parentName(g.cwd));
    const unique = new Set(parents).size === parents.length && parents.every((p) => p !== "");
    same.forEach((g, i) => (g.hint = unique ? parents[i] : g.cwd));
  }
}

// shortAge 是会话右侧的时间：刚刚、5分钟、2小时、3天、1周、2个月、1年。
export function shortAge(iso: string, now = Date.now()): string {
  const t = new Date(iso).getTime();
  if (!t) return "";
  const s = Math.max((now - t) / 1000, 0);
  if (s < 60) return "刚刚";
  if (s < 3600) return `${Math.floor(s / 60)}分钟`;
  if (s < 86400) return `${Math.floor(s / 3600)}小时`;
  if (s < 86400 * 7) return `${Math.floor(s / 86400)}天`;
  if (s < 86400 * 30) return `${Math.floor(s / (86400 * 7))}周`;
  if (s < 86400 * 365) return `${Math.floor(s / (86400 * 30))}个月`;
  return `${Math.floor(s / (86400 * 365))}年`;
}
