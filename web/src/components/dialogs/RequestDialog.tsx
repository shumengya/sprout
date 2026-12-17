import { useState } from "react";
import { respond } from "../../api/rpc";
import type { ElicitField, ServerRequest } from "../../protocol/types";
import styles from "./Dialog.module.css";

// RequestDialog 回答 MCP 服务端经 sprout 发来的请求：elicitation 是填表，sampling 是确认是否借用当前模型。
// 不自动同意：sampling 要花用户的钱，表单可能是在要敏感信息。
export function RequestDialog({ req, onError }: { req: ServerRequest; onError: (msg: string) => void }) {
  const answer = (result: unknown) => respond(req.id, result).catch((e) => onError(e.message));

  if (req.method === "mcp/sample" || req.method === "mcp/elicitUrl") {
    const url = req.method === "mcp/elicitUrl" ? req.params.url : undefined;
    const accept = () => {
      if (url) window.open(url, "_blank", "noopener,noreferrer");
      void answer({ action: "accept" });
    };
    return (
      <div className={styles.backdrop}>
        <div className={styles.dialog} role="dialog" aria-modal="true">
          <div className={styles.title}>MCP 服务端 {req.params.server} {url ? "请求打开外部网页" : "请求借用当前模型"}</div>
          <pre className={styles.message}>{req.params.message}</pre>
          {url && <pre dir="ltr" className={styles.message}>{url}</pre>}
          <div className={styles.buttons}>
            <button type="button" onClick={() => answer({ action: "decline" })}>
              拒绝
            </button>
            <button type="button" className={styles.primary} onClick={accept}>
              {url ? "打开网页" : "允许"}
            </button>
          </div>
        </div>
      </div>
    );
  }
  return <ElicitForm req={req} answer={answer} />;
}

function initial(f: ElicitField): string | boolean {
  if (f.kind === "boolean") return f.default === true;
  return f.default === undefined || f.default === null ? "" : String(f.default);
}

function ElicitForm({ req, answer }: { req: Extract<ServerRequest, { method: "mcp/elicit" }>; answer: (r: unknown) => void }) {
  const fields = req.params.fields ?? [];
  const [values, setValues] = useState<Record<string, string | boolean>>(() => Object.fromEntries(fields.map((f) => [f.name, initial(f)])));
  const [err, setErr] = useState("");

  const submit = () => {
    const out: Record<string, unknown> = {};
    for (const f of fields) {
      const v = values[f.name];
      if (f.kind === "boolean") {
        out[f.name] = v === true;
        continue;
      }
      const s = String(v ?? "").trim();
      if (s === "") {
        if (f.required) return setErr(`「${f.title || f.name}」必须填写`);
        continue;
      }
      if (f.kind === "number" || f.kind === "integer") {
        const n = Number(s);
        if (!Number.isFinite(n) || (f.kind === "integer" && !Number.isInteger(n))) return setErr(`「${f.title || f.name}」必须是${f.kind === "integer" ? "整数" : "数字"}`);
        out[f.name] = n;
      } else {
        out[f.name] = s;
      }
    }
    answer({ action: "accept", values: out });
  };

  return (
    <div className={styles.backdrop}>
      <form
        className={styles.dialog}
        role="dialog"
        aria-modal="true"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <div className={styles.title}>MCP 服务端 {req.params.server} 需要你填写</div>
        <div className={styles.message}>{req.params.message}</div>
        {fields.map((f) => (
          <label key={f.name} className={styles.field}>
            <span className={styles.label}>
              {f.title || f.name}
              {f.required && <span className={styles.required}> *</span>}
            </span>
            {f.description && <span className={styles.desc}>{f.description}</span>}
            {f.kind === "boolean" ? (
              <input type="checkbox" checked={values[f.name] === true} onChange={(e) => setValues({ ...values, [f.name]: e.target.checked })} />
            ) : f.kind === "enum" ? (
              <select value={String(values[f.name])} onChange={(e) => setValues({ ...values, [f.name]: e.target.value })}>
                {!f.required && <option value="">（不填）</option>}
                {(f.choices ?? []).map((c, i) => (
                  <option key={c} value={c}>
                    {f.labels?.[i] ?? c}
                  </option>
                ))}
              </select>
            ) : (
              <input
                type={f.kind === "string" ? "text" : "number"}
                step={f.kind === "integer" ? 1 : "any"}
                value={String(values[f.name])}
                onChange={(e) => setValues({ ...values, [f.name]: e.target.value })}
              />
            )}
          </label>
        ))}
        {err && <div className={styles.error}>{err}</div>}
        <div className={styles.buttons}>
          <button type="button" onClick={() => answer({ action: "cancel" })}>
            取消
          </button>
          <button type="button" onClick={() => answer({ action: "decline" })}>
            拒绝
          </button>
          <button type="submit" className={styles.primary}>
            提交
          </button>
        </div>
      </form>
    </div>
  );
}
