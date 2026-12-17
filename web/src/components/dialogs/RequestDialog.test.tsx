import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { respond } from "../../api/rpc";
import { RequestDialog } from "./RequestDialog";

vi.mock("../../api/rpc", () => ({ respond: vi.fn(async () => {}) }));

it("仅明确同意后在客户端打开外部网页，回答不含地址和表单内容", () => {
  const open = vi.spyOn(window, "open").mockReturnValue(null);
  const host = document.createElement("div");
  const root = createRoot(host);
  const url = "https://example.org/login?code=test";
  try {
    flushSync(() => root.render(<RequestDialog req={{ jsonrpc: "2.0", id: "q", method: "mcp/elicitUrl", params: { server: "fs", message: "授权", url } }} onError={vi.fn()} />));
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
    root.unmount();
    open.mockRestore();
  }
});
