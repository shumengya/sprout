import { expect, it, vi } from "vitest";
import { respond } from "../../api/rpc";
import { requestDialog } from "./RequestDialog";

vi.mock("../../api/rpc", () => ({ respond: vi.fn(async () => {}) }));

it("仅明确同意后在客户端打开外部网页，回答不含地址和表单内容", () => {
  const open = vi.spyOn(window, "open").mockReturnValue(null);
  const host = document.createElement("div");
  const url = "https://example.org/login?code=test";
  try {
    host.append(requestDialog({ jsonrpc: "2.0", id: "q", method: "mcp/elicitUrl", params: { server: "fs", message: "授权", url } }, vi.fn()));
    expect(host.textContent).toContain(url);
    expect(open).not.toHaveBeenCalled();
    const buttons = host.querySelectorAll("button");
    buttons[0].click();
    expect(respond).toHaveBeenCalledWith("q", { action: "decline" });
    expect(open).not.toHaveBeenCalled();
    buttons[1].click();
    expect(open).toHaveBeenCalledWith(url, "_blank", "noopener,noreferrer");
    expect(respond).toHaveBeenLastCalledWith("q", { action: "accept" });
  } finally {
    open.mockRestore();
  }
});

it("表单不会默认接受必填选项，提交时保留数字和布尔类型", () => {
  vi.mocked(respond).mockClear();
  const root = requestDialog({ jsonrpc: "2.0", id: "form", method: "mcp/elicit", params: {
    server: "fs", message: "输入选项", fields: [
      { name: "mode", kind: "enum", choices: ["read", "write"], required: true },
      { name: "count", kind: "integer", default: 2, required: true },
      { name: "overwrite", kind: "boolean", required: false },
    ],
  } }, vi.fn());
  const submit = () => root.querySelector("form")!.dispatchEvent(new Event("submit", { cancelable: true }));
  submit();
  expect(respond).not.toHaveBeenCalled();
  expect(root.textContent).toContain("必须填写");
  root.querySelector("select")!.value = "read";
  submit();
  expect(respond).toHaveBeenCalledWith("form", { action: "accept", values: { mode: "read", count: 2, overwrite: false } });
});
