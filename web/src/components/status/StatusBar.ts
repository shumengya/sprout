import { el } from "../../lib/dom";
import { fmtTokens } from "../../lib/format";
import type { Conn } from "../../state/app";
import type { Usage } from "../../state/transcript";
import s from "./StatusBar.module.css";

const connText: Record<Conn, string> = {
  connecting: "连接中…", open: "", reconnecting: "连接断开，正在重连…", unauthorized: "未登录",
};

export function statusBar() {
  const state = el("span", s.state);
  const metrics = el("span", s.metrics);
  const root = el("div", s.bar, state, metrics);
  let lastLabel: string | undefined;
  let lastValues = "";
  function update(conn: Conn, label: string, show: boolean, usage: Usage, tokens: number, limit: number, speed: number, cost?: string) {
    const text = connText[conn] || label;
    root.hidden = !text && !show;
    if (text !== lastLabel) {
      lastLabel = text;
      if (connText[conn]) state.replaceChildren(el("span", s.warn, text));
      else if (label) state.replaceChildren(el("span", s.spinner), label);
      else state.replaceChildren(el("span", s.idle, "空闲"));
    }
    metrics.hidden = !show;
    if (!show) return;
    const { input, output, cacheRead, cacheWrite } = usage;
    const values = [input, output, cacheRead, cacheWrite, tokens, limit, speed, cost].join(":");
    if (values === lastValues) return;
    lastValues = values;
    metrics.replaceChildren();
    const metric = (title: string, value: string) => {
      const item = el("span", "", value);
      item.title = title;
      metrics.append(item);
    };
    metric("输入（未命中缓存）", `输入 ${fmtTokens(input)}`);
    metric("输出", `输出 ${fmtTokens(output)}`);
    if (cacheRead + cacheWrite) metric("缓存读 / 写", `缓存 ${fmtTokens(cacheRead)}/${fmtTokens(cacheWrite)}`);
    if (cost) metric("会话估算费用，含子代理；≥ 表示有部分用量缺少价格", `费用 ${cost}`);
    if (tokens > 0) metric("上下文占用（最近一次请求的输入）", `上下文 ${fmtTokens(tokens)}` + (limit ? ` (${Math.round(tokens * 100 / limit)}%)` : ""));
    if (speed > 0) metric("最近一次调用的输出速度", `${speed.toFixed(1)} token/s`);
  }
  return { root, update };
}
