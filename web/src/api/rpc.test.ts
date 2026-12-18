import { afterEach, expect, it, vi } from "vitest";
import { AuthError, call, respond, rpc } from "./rpc";

afterEach(() => vi.unstubAllGlobals());

it("恢复会话和切换分支只通过 SSE 读取历史", async () => {
  const fetch = vi.fn(async (_url: string, _init: RequestInit) => Response.json({ result: { notice: "切换提示" } }));
  vi.stubGlobal("fetch", fetch);
  await expect(rpc.resume("A")).resolves.toEqual({ notice: "切换提示" });
  await rpc.navigate(1);
  for (const [, init] of fetch.mock.calls) expect(init.headers).toMatchObject({ Prefer: "return=minimal" });
});

it("原生 fetch 带同源校验头，区分 RPC 返回值和无正文的表单响应", async () => {
  const fetch = vi.fn().mockResolvedValueOnce(Response.json({ result: { turn: 2 } }))
    .mockResolvedValueOnce(new Response(null, { status: 202 }));
  vi.stubGlobal("fetch", fetch);
  await expect(rpc.startTurn({ text: "测试" })).resolves.toEqual({ turn: 2 });
  const [url, init] = fetch.mock.calls[0];
  expect(url).toBe("/api/rpc");
  expect(init.method).toBe("POST");
  expect(init.headers).toMatchObject({ "X-Sprout": "1", "Content-Type": "application/json" });
  expect(JSON.parse(init.body)).toMatchObject({ jsonrpc: "2.0", method: "turn/start", params: { text: "测试" } });
  await expect(respond("q", { action: "decline" })).resolves.toBeUndefined();
  expect(JSON.parse(fetch.mock.calls[1][1].body)).toEqual({ id: "q", jsonrpc: "2.0", result: { action: "decline" } });
});

it("区分未登录、HTTP 错误与可供排队逻辑识别的 RPC 忙碌错误", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(new Response(null, { status: 401 }))
    .mockResolvedValueOnce(Response.json({ error: "请求过大" }, { status: 413 }))
    .mockResolvedValueOnce(Response.json({ error: { code: -32001, message: "忙碌" } })));
  await expect(call("initialize")).rejects.toBeInstanceOf(AuthError);
  await expect(call("turn/start")).rejects.toThrow("请求过大");
  await expect(call("turn/start")).rejects.toMatchObject({ name: "RpcError", code: -32001, message: "忙碌" });
});
