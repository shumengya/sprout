import { respond } from "../../api/rpc";
import { button, el } from "../../lib/dom";
import type { ElicitField, ServerRequest } from "../../protocol/types";
import s from "./Dialog.module.css";

function field(f: ElicitField) {
  const label = el("span", s.label, f.title || f.name);
  if (f.required) label.append(el("span", s.required, " *"));
  const row = el("label", s.field, label);
  if (f.description) row.append(el("span", s.desc, f.description));
  const input = f.kind === "enum" ? el("select") : el("input");
  if (input instanceof HTMLSelectElement) {
    if (!f.required || f.default == null) input.add(new Option(f.required ? "请选择" : "（不填）", ""));
    f.choices?.forEach((choice, i) => input.add(new Option(f.labels?.[i] ?? choice, choice)));
    if (f.default != null) input.value = String(f.default);
  } else if (f.kind === "boolean") {
    input.type = "checkbox";
    input.checked = f.default === true;
  } else {
    input.type = f.kind === "string" ? "text" : "number";
    input.step = f.kind === "integer" ? "1" : "any";
    input.value = String(f.default ?? "");
  }
  row.append(input);
  return { row, input, f };
}

// MCP 的采样和外部网页都必须由用户明确同意，不能在渲染时执行。
export function requestDialog(req: ServerRequest, onError: (msg: string) => void) {
  const answer = (result: unknown) => respond(req.id, result).catch(e => onError(e.message));
  const decline = button("", () => answer({ action: "decline" }), "拒绝");
  const form = el("form", s.dialog);
  form.role = "dialog";
  form.ariaModal = "true";
  const root = el("div", s.backdrop, form);
  const server = `MCP 服务端 ${req.params.server} `;
  if (req.method !== "mcp/elicit") {
    const url = req.method === "mcp/elicitUrl" ? req.params.url : undefined;
    form.append(el("div", s.title, server + (url ? "请求打开外部网页" : "请求借用当前模型")), el("pre", s.message, req.params.message));
    if (url) {
      const address = el("pre", s.message, url);
      address.dir = "ltr";
      form.append(address);
    }
    form.append(el("div", s.buttons, decline, button(s.primary, () => {
      if (url) window.open(url, "_blank", "noopener,noreferrer");
      void answer({ action: "accept" });
    }, url ? "打开网页" : "允许")));
    return root;
  }
  const fields = (req.params.fields ?? []).map(field);
  const error = el("div", s.error);
  error.hidden = true;
  form.append(el("div", s.title, server + "需要你填写"), el("div", s.message, req.params.message),
    ...fields.map(item => item.row), error, el("div", s.buttons,
      button("", () => answer({ action: "cancel" }), "取消"), decline, el("button", s.primary, "提交")));
  form.onsubmit = e => {
    e.preventDefault();
    const values: Record<string, unknown> = Object.create(null);
    const fail = (msg: string) => { error.hidden = false; error.textContent = msg; };
    for (const { f, input } of fields) {
      const label = `「${f.title || f.name}」`;
      const value = input.value.trim();
      if (input instanceof HTMLInputElement && input.type === "checkbox") values[f.name] = input.checked;
      else if (!value) {
        if (f.required) return fail(label + "必须填写");
      } else if (f.kind === "number" || f.kind === "integer") {
        const n = Number(value);
        if (!Number.isFinite(n) || (f.kind === "integer" && !Number.isInteger(n))) return fail(label + (f.kind === "integer" ? "必须是整数" : "必须是数字"));
        values[f.name] = n;
      } else values[f.name] = value;
    }
    void answer({ action: "accept", values });
  };
  return root;
}
