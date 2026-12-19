import { rpc, RpcError } from "../../api/rpc";
import { fmtTokens } from "../../lib/format";
import { rememberPreviews } from "../../lib/previews";
import { CodeBusy, type WorkflowKind } from "../../protocol/types";
import type { SettingsPage } from "../dialogs/Settings";
import type { SideView } from "../sidebar/Sidebar";
import type { Attachment } from "./attachments";
import { parseSlash } from "./commands";

interface Actions {
  workflow: (kind: WorkflowKind, args: string) => Promise<void>;
  cron: (args: string) => Promise<void>;
  busy: () => boolean;
  create: (cwd?: string) => Promise<boolean>;
  compacting: (on: boolean) => void;
  settings: (page: SettingsPage) => void;
  sidebar: (view: SideView) => void;
  theme: () => void;
  notify: (message: string, error?: boolean) => void;
}

export function submitter(actions: Actions) {
  async function runSlash(name: string, args: string) {
    switch (name) {
      case "goal": case "plan": case "loop": await actions.workflow(name, args); break;
      case "cron": await actions.cron(args); break;
      case "new": return actions.create(args || undefined);
      case "compact": {
        const words = args.split(/\s+/).filter(Boolean);
        const keepLast = words[0] === "-k" || words[0] === "--keep-last";
        const focus = (keepLast ? words.slice(1) : words).join(" ");
        actions.compacting(true);
        try {
          const r = await rpc.compact(focus, keepLast);
          actions.notify(`已压缩：约 ${fmtTokens(r.tokensBefore)} → ${fmtTokens(r.tokensAfter)} token`);
        } finally { actions.compacting(false); }
        break;
      }
      case "model": case "effort": actions.settings("model"); break;
      case "memory": case "tools": case "plugins": case "skills": case "mcp": actions.settings(name); break;
      case "context":
        if (args) actions.notify((await rpc.setContext(args)).notice);
        else actions.settings("context");
        break;
      case "agents": {
        const send = /^send\s+(\S+)\s+([\s\S]+)$/.exec(args);
        const cancel = /^cancel\s+(\S+)$/.exec(args);
        if (send) { await rpc.sendSubagent(send[1], send[2]); actions.notify("补充消息已排队"); }
        else if (cancel) { await rpc.cancelSubagent(cancel[1]); actions.notify("已请求取消后台子代理"); }
        else if (!args || args === "list") actions.settings("agents");
        else throw new Error("用法：/agents、/agents send 编号 消息、/agents cancel 编号");
        break;
      }
      case "settings": actions.settings("appearance"); break;
      case "resume": actions.sidebar("sessions"); break;
      case "tree": case "sessions": case "archive": actions.sidebar(name); break;
      case "title": case "tidy": {
        if (args && (name !== "title" || args !== "all")) throw new Error("用法：/title、/title all 或 /tidy");
        if (name === "tidy" && !window.confirm("让模型判断并归档当前目录未命名的短会话？可从归档区移回。")) return false;
        const result = name === "title" ? await rpc.title(args === "all") : await rpc.tidy();
        const failures = result.failed ?? [];
        actions.notify(result.notice + (failures.length ? `，${failures.length} 项失败：${failures[0]}` : ""), !!failures.length);
        break;
      }
      case "theme": actions.theme(); break;
    }
    return true;
  }
  return async (text: string, images: Attachment[]) => {
    try {
      const slash = parseSlash(text);
      if (slash && images.length && ["plan", "goal", "loop", "cron"].includes(slash.name)) {
        throw new Error("任务命令不接收附件。请先进入计划模式，再发送图片。");
      }
      if (slash && !images.length) return await runSlash(slash.name, slash.args);
      // turn.started 可能比 HTTP 响应先到。
      rememberPreviews(text, images.map(a => a.url));
      const params = { text, ...(text.startsWith("/") ? { invokeSkill: true } : {}), images: images.map(({ data, name }) => ({ data, name })) };
      if (actions.busy()) await rpc.queueTurn(params);
      else {
        try { await rpc.startTurn(params); }
        catch (err) {
          // 别的标签页刚好开始了一轮，改成排队而非让用户重发。
          if (err instanceof RpcError && err.code === CodeBusy) await rpc.queueTurn(params);
          else throw err;
        }
      }
      return true;
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), true);
      return false;
    }
  };
}
