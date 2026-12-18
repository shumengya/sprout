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
  create: () => Promise<boolean>;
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
      case "new": return actions.create();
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
      case "settings": actions.settings("appearance"); break;
      case "tree": case "sessions": actions.sidebar(name); break;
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
