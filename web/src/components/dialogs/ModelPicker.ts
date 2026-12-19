import { rpc } from "../../api/rpc";
import { button, el, iconButton } from "../../lib/dom";
import { fmtTokens } from "../../lib/format";
import type { ModelParams } from "../../protocol/types";
import { icon } from "../icons";
import s from "./ModelPicker.module.css";

const protocols = [
  ["openai-chat", "OpenAI Chat"], ["openai-responses", "OpenAI Responses"],
  ["anthropic-messages", "Anthropic Messages"], ["google-generate", "Google Gemini"],
];

function parameters(model: ModelParams, chat: boolean, update: () => void) {
  const grid = el("div", s.parameters);
  for (const key of ["contextWindow", "maxOutput"] as const) {
    const input = el("input");
    input.type = "number";
    input.min = "1";
    input.placeholder = "自动";
    if (model[key]) input.value = String(model[key]);
    input.oninput = () => { model[key] = input.value ? input.valueAsNumber : undefined; update(); };
    grid.append(el("label", "", key === "contextWindow" ? "上下文窗口" : "最大输出", input));
  }
  for (const key of ["vision", "tools"] as const) {
    const select = el("select", "", new Option("默认", ""), new Option("支持", "true"), new Option("不支持", "false"));
    select.value = String(model[key] ?? "");
    select.onchange = () => { model[key] = select.value ? select.value === "true" : undefined; update(); };
    grid.append(el("label", "", key === "vision" ? "识图" : "工具调用", select));
  }
  if (chat) {
    const select = el("select", "", new Option("max_tokens", "max_tokens"), new Option("max_completion_tokens", "max_completion_tokens"));
    select.value = model.maxTokensParam || "max_tokens";
    select.onchange = () => { model.maxTokensParam = select.value; };
    grid.append(el("label", s.wide, "输出参数名", select));
  }
  return grid;
}

export function modelPicker(parent: HTMLElement, existing: string | undefined, autoPull: boolean, saved: (name: string, notice: string) => void) {
  const name = el("input"), base = el("input"), key = el("input");
  name.value = existing ?? "";
  name.readOnly = !!existing;
  name.placeholder = "例如 my-api";
  base.placeholder = "https://api.example.com/v1";
  base.type = "url";
  key.type = "password";
  key.autocomplete = "new-password";
  key.placeholder = "填写 API Key";
  const protocol = el("select", "", ...protocols.map(([id, label]) => new Option(label, id)));
  const fields = el("div", s.fields, el("label", "", "渠道商名称", name), el("label", "", "接口协议", protocol),
    el("label", "", "API 地址", base), el("label", "", "API Key", key));
  const search = el("input"), only = el("input"), manual = el("input");
  search.type = "search";
  search.placeholder = "搜索模型";
  only.type = "checkbox";
  manual.placeholder = "输入模型 ID";
  const count = el("span"), list = el("div", s.list), status = el("div", s.status);
  status.role = "status";
  const models = new Map<string, ModelParams>(), selected = new Set<string>(), locked = new Map<string, string>();
  let revision = "", saving = false, hadModels = false;
  let fetched = new Map<string, ModelParams>();
  const pull = button(s.action, discover, icon("Refresh", 15), "拉取模型");
  const add = button(s.action, () => { entry.hidden = false; manual.focus(); }, icon("Plus", 15), "手动添加");
  const entry = el("div", s.row, manual, button(s.action, insert, "添加"));
  entry.hidden = true;
  const controls = el("div", s.controls, fields,
    el("div", s.row, el("strong", "", "选择模型"), add, pull), entry,
    el("div", s.row, el("label", s.search, icon("Search"), search), button(s.action, () => bulk(true), "全选"), button(s.action, () => bulk(false), "全不选")),
    el("div", s.summary, count, el("label", "", only, "只看已选")), list);
  const apply = button(s.primary, save, "应用");
  const close = () => { if (!saving) dialog.close(); };
  const heading = el("h2", "", existing ? "管理渠道商" : "添加渠道商");
  heading.id = "model-picker-title";
  const dialog = el("dialog", s.picker, el("div", s.row, heading, iconButton("关闭模型管理", icon("Close", 18), close)),
    el("p", "", "勾选添加，取消勾选移除。也可以先保存渠道商，稍后再添加模型。"), controls, status,
    el("div", s.footer, button(s.cancel, close, "取消"), apply));
  dialog.setAttribute("aria-labelledby", heading.id);
  dialog.onclose = () => dialog.remove();
  dialog.oncancel = e => { if (saving) e.preventDefault(); };
  dialog.onclick = e => {
    if (e.target !== dialog) return;
    const rect = dialog.getBoundingClientRect();
    if (e.clientX < rect.left || e.clientX > rect.right || e.clientY < rect.top || e.clientY > rect.bottom) close();
  };
  function message(text: string, error = false) {
    status.textContent = text;
    status.classList.toggle(s.error, error);
  }
  function connection() {
    return { name: name.value.trim(), protocol: protocol.value, baseUrl: base.value.trim(), revision,
      ...(key.value.trim() ? { apiKey: key.value.trim() } : {}) };
  }
  function matches() {
    const q = search.value.trim().toLowerCase();
    return [...models.keys()].filter(id => (!only.checked || selected.has(id)) && id.toLowerCase().includes(q));
  }
  function updateCount() {
    count.textContent = `已选 ${selected.size} / 共 ${models.size}`;
    apply.disabled = controls.inert || (!!existing && !revision);
    apply.textContent = selected.size ? "应用" : "保存渠道商";
  }
  function bulk(on: boolean) {
    for (const id of matches()) {
      if (on) selected.add(id);
      else if (!locked.has(id)) selected.delete(id);
    }
    render();
  }
  function insert() {
    const id = manual.value.trim();
    if (!id) return manual.focus();
    if (!models.has(id)) models.set(id, {});
    selected.add(id);
    manual.value = search.value = "";
    entry.hidden = true;
    render();
    list.scrollTop = list.scrollHeight;
  }
  function render() {
    updateCount();
    const rows = matches();
    list.replaceChildren();
    if (!rows.length) list.append(el("div", s.empty, models.size ? "没有匹配的模型" : "填写连接信息后拉取模型，或手动添加模型 ID"));
    for (const id of rows) {
      const model = models.get(id)!;
      const check = el("input");
      check.type = "checkbox";
      check.checked = selected.has(id);
      check.disabled = locked.has(id);
      check.ariaLabel = id;
      check.onchange = () => {
        if (check.checked) selected.add(id); else selected.delete(id);
        if (only.checked) render(); else updateCount();
      };
      const hint = el("small");
      const update = () => {
        const parts = [locked.get(id), model.contextWindow && `${fmtTokens(model.contextWindow)} 上下文`,
          model.maxOutput && `${fmtTokens(model.maxOutput)} 输出`, model.vision && "识图", model.tools === false && "无工具"];
        hint.textContent = parts.filter(Boolean).join(" · ") || "默认参数";
      };
      update();
      const params = button(s.action, () => {
        if (row.children.length > 1) row.lastElementChild!.remove();
        else {
          const grid = parameters(model, protocol.value === "openai-chat", update);
          const remote = fetched.get(id);
          if (remote && Object.keys(remote).some(k => remote[k as keyof ModelParams] !== model[k as keyof ModelParams])) {
            grid.append(button(s.action, () => {
              Object.assign(model, remote);
              update();
              grid.replaceWith(parameters(model, protocol.value === "openai-chat", update));
            }, "采用拉取值"));
          }
          row.append(grid);
        }
        params.ariaExpanded = String(row.children.length > 1);
      }, "参数", icon("Chevron", 13));
      params.ariaLabel = `${id} 参数`;
      params.ariaExpanded = "false";
      const row = el("div", s.item, el("div", s.row, el("label", "", check, el("span", "", id)), hint, params));
      list.append(row);
    }
  }
  async function run(task: () => Promise<void>) {
    controls.inert = true;
    apply.disabled = true;
    try { await task(); }
    catch (err) { message((err as Error).message, true); }
    finally { controls.inert = false; updateCount(); }
  }
  async function discover() {
    message("正在拉取模型和参数…");
    await run(async () => {
      const result = await rpc.discoverModels(connection());
      if (!dialog.isConnected) return;
      fetched = new Map(Object.entries(result.models));
      for (const id of models.keys()) {
        if (!selected.has(id) && !fetched.has(id)) models.delete(id);
      }
      for (const [id, params] of fetched) {
        models.set(id, selected.has(id) ? { ...params, ...models.get(id) } : { ...params });
      }
      search.value = "";
      only.checked = false;
      render();
      const known = [...fetched.values()].filter(m => Object.keys(m).length).length;
      message(`拉取到 ${fetched.size} 个模型，${known} 个有参数。已配置的值优先。`);
    });
  }
  async function save() {
    if (!name.value.trim() || !base.value.trim()) return message("请填写渠道商名称和 API 地址", true);
    if (!base.reportValidity()) return;
    for (const id of selected) {
      const m = models.get(id)!;
      if ([m.contextWindow, m.maxOutput].some(n => n !== undefined && (!Number.isSafeInteger(n) || n < 1))) {
        return message(`${id} 的上下文和输出上限请填正整数或留空`, true);
      }
    }
    if (hadModels && !selected.size && !window.confirm(`移除「${existing}」下的全部模型？渠道配置和密钥将保留。`)) return;
    saving = true;
    message("正在保存…");
    await run(async () => {
      const res = await rpc.saveModels({ ...connection(), models: Object.fromEntries([...selected].map(id => [id, models.get(id)!])) });
      dialog.close();
      saved(name.value.trim(), res.notice);
    });
    saving = false;
  }
  manual.onkeydown = e => { if (e.key === "Enter" && !e.isComposing) insert(); };
  search.oninput = only.onchange = protocol.onchange = render;
  parent.append(dialog);
  dialog.showModal();
  render();
  if (existing) void run(async () => {
    message("正在读取渠道商…");
    const provider = await rpc.modelProvider(existing);
    if (!dialog.isConnected) return;
    revision = provider.revision;
    hadModels = Object.keys(provider.models).length > 0;
    protocol.value = provider.protocol;
    base.value = provider.baseUrl;
    key.disabled = provider.usesEnv;
    key.placeholder = provider.usesEnv ? "使用环境变量中的密钥" : provider.hasKey ? "已配置，留空不修改" : "填写 API Key";
    for (const [id, params] of Object.entries(provider.models)) { models.set(id, params); selected.add(id); }
    for (const [id, reason] of Object.entries(provider.locked)) locked.set(id, reason);
    render();
    message(provider.hasKey ? "" : "请先填写 API Key，再拉取模型。");
    if (autoPull && provider.hasKey) await discover();
  });
}
