import { rpc } from "../../api/rpc";
import { button, el, iconButton } from "../../lib/dom";
import type { ReloadKind, RuntimeSettings, SettingChange } from "../../protocol/types";
import { icon } from "../icons";
import base from "./Settings.module.css";
import s from "./Runtime.module.css";

const hints = {
  tools: "工具开关写回 tools.jsonc，MCP 工具在 MCP 页面管理。",
  plugins: "管理全局和项目插件，重载后同步更新技能、提示词、钩子和工具。",
  mcp: "管理 MCP 服务和工具，开关写回对应的 mcp.jsonc。",
  skills: "控制模型可用的技能，开关写回对应的 skills.jsonc。",
  hooks: "当前生效的命令钩子。修改 hooks.jsonc 后重启服务生效。",
  instructions: "按加载顺序显示本次启动读入的说明。修改原文件后重启服务生效。",
};
const empty = {
  tools: "没有可用工具", plugins: "没有已注册的插件",
  mcp: "尚未配置 MCP 服务", skills: "没有已注册的技能", hooks: "没有启用的钩子", instructions: "没有加载 AGENTS.md",
};
const states = { connected: "已连接", connecting: "连接中", disconnected: "未连接", disabled: "已停用", failed: "连接失败", unsupported: "当前模型不支持工具" };
type Page = keyof RuntimeSettings;

export function runtimeSettings() {
  const hint = el("span"), status = el("div", base.note), list = el("div");
  status.role = "status";
  const refresh = iconButton("刷新设置", icon("Refresh", 17), () => load(), s.refresh);
  const reload = button("", () => load(page as ReloadKind));
  const root = el("div", "", el("div", s.intro, hint, el("div", base.levels, reload, refresh)), status, list);
  const expanded = new Set<string>();
  let page: Page, data: RuntimeSettings | undefined, busy = false, pending = false;

  function sync(running: boolean) {
    busy = running;
    refresh.disabled = pending;
    reload.disabled = busy || pending;
    list.querySelectorAll("input").forEach(input => { input.disabled = busy || pending; });
  }
  async function load(change?: SettingChange | ReloadKind) {
    pending = true;
    sync(busy);
    status.className = base.note;
    status.textContent = typeof change === "string" ? "正在重载…" : change ? `正在更新 ${change.name}…` : "读取中…";
    let message = "";
    if (change) {
      try { message = (await (typeof change === "string" ? rpc.reloadSettings(change) : rpc.setEnabled(change))).notice; }
      catch (e) { message = (e as Error).message; status.className = base.error; }
    }
    // 连接失败时启用开关可能已经写入，以服务端实际状态为准。
    try {
      data = await rpc.settings();
      status.textContent = message;
      render();
    } catch (e) {
      status.className = base.error;
      status.textContent = (e as Error).message;
      render();
    } finally {
      pending = false;
      sync(busy);
    }
  }
  function toggle(label: string, item: SettingChange) {
    const input = el("input");
    input.type = "checkbox";
    input.role = "switch";
    input.ariaLabel = label;
    input.checked = item.enabled;
    input.onchange = () => load({ ...item, enabled: input.checked });
    return input;
  }
  function summary(name: string, scope: string, detail: string) {
    return el("div", s.meta, el("div", s.name, name, el("span", s.scope, scope)), el("small", "", detail));
  }
  function render() {
    list.replaceChildren();
    if (!data) return;
    if (!data[page].length) list.append(el("p", s.empty, empty[page]));
    if (page === "tools") for (const tool of data.tools) {
      const { name, builtin, enabled, active } = tool;
      const meta = summary(name, builtin ? "内置" : "外部", active ? "已接入" : enabled ? "当前不可用" : "已停用");
      list.append(el("label", base.row, meta, toggle(name, { kind: "tool", name, enabled })));
    }
    if (page === "plugins") for (const plugin of data.plugins) {
      const { name, id, version, scope, enabled, description, error, hooks, skills, servers, prompts, agents } = plugin;
      const meta = summary([name, version].filter(Boolean).join(" · "), scope, description);
      meta.append(el("code", s.path, id));
      if (error) meta.append(el("small", base.error, error));
      if (hooks) meta.append(el("small", "", `Hooks · ${hooks}`));
      for (const [label, items] of [["技能", skills], ["MCP", servers], ["提示词", prompts], ["子代理", agents]] as const) {
        if (items?.length) meta.append(el("small", "", `${label} · ${items.join("、")}`));
      }
      list.append(el("label", base.row, meta, toggle(id, { kind: "plugin", name: id, enabled })));
    }
    if (page === "mcp") for (const server of data.mcp) {
      const { name, scope, transport, version, tools, enabled } = server;
      const meta = summary(name, scope, [states[server.status], transport, version].filter(Boolean).join(" · "));
      const row = el("div", `${base.row} ${s.line}`, meta);
      const editable = scope !== "插件" && server.status !== "unsupported" && server.status !== "connecting";
      if (editable) row.append(toggle(name, { kind: "mcp", name, enabled }));
      const block = el("div", s.block, row);
      if (tools.length) {
        const details = el("details", s.details, el("summary", "", icon("Chevron", 14), `工具 · ${tools.filter(t => t.enabled).length} / ${tools.length} 已启用`));
        details.open = expanded.has(name);
        details.ontoggle = () => {
          if (details.open) expanded.add(name); else expanded.delete(name);
        };
        for (const tool of tools) {
          const line = el("label", `${base.row} ${s.tool}`, el("code", "", tool.name));
          if (editable) line.append(toggle(`${name} / ${tool.name}`, { kind: "mcp", name, tool: tool.name, enabled: tool.enabled }));
          else line.append(el("small", "", tool.enabled ? "已启用" : "已停用"));
          details.append(line);
        }
        block.append(details);
      }
      list.append(block);
    }
    if (page === "skills") for (const skill of data.skills) {
      const meta = summary(skill.name, skill.scope, skill.description);
      if (skill.broken) meta.append(el("small", base.error, skill.broken));
      if (skill.path) meta.append(el("code", s.path, skill.path));
      const row = el("label", base.row, meta);
      if (skill.scope !== "插件") row.append(toggle(skill.name, { kind: "skill", name: skill.name, enabled: skill.enabled }));
      list.append(row);
    }
    if (page === "hooks") for (const h of data.hooks) {
      const timeout = h.timeoutMs < 1000 ? `${h.timeoutMs} ms` : `${h.timeoutMs / 1000} s`;
      const meta = summary(h.event, h.scope, [h.name, h.async ? "异步" : "同步", h.sequential ? "顺序执行" : "", `超时 ${timeout}`].filter(Boolean).join(" · "));
      meta.append(el("code", s.matcher, `匹配：${h.matcher}`), el("code", s.path, h.dir));
      list.append(el("div", base.row, meta));
    }
    if (page === "instructions") for (const doc of data.instructions) {
      const details = el("details", `${s.details} ${s.document}`,
        el("summary", "", icon("Chevron", 15), el("span", s.scope, doc.scope), el("code", "", doc.path)), el("pre", "", doc.text));
      details.open = true;
      list.append(details);
    }
    sync(busy);
  }
  function open(next: Page, running: boolean) {
    page = next;
    busy = running;
    hint.textContent = hints[page];
    reload.textContent = page === "mcp" ? "重新连接" : page === "plugins" ? "重载插件" : page === "skills" ? "重新扫描" : "";
    reload.hidden = !reload.textContent;
    sync(running);
    if (!pending) status.textContent = "";
    render();
    if (!data && !pending) void load();
    return root;
  }
  return { open, sync };
}
