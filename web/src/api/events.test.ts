import { afterEach, expect, it, vi } from "vitest";
import { connectEvents } from "./events";

afterEach(() => vi.unstubAllGlobals());

it("按连接复用快照历史，独立应用新状态，槽位覆盖后使用新内容", () => {
  class Stream extends EventTarget {
    onopen?: () => void;
    close() {}
  }
  const stream = new Stream();
  vi.stubGlobal("EventSource", class { constructor() { return stream; } });
  const dispatch = vi.fn();
  const close = connectEvents(dispatch);
  stream.onopen!();
  function snapshot(seq: number, history?: string[]) {
    const data = JSON.stringify({ historySlot: 0, history, seq });
    stream.dispatchEvent(new MessageEvent("snapshot", { data }));
    return dispatch.mock.lastCall![0].snap;
  }
  const a = snapshot(1, ["A"]);
  const cached = snapshot(2);
  expect(cached.history).toBe(a.history);
  expect(cached.seq).toBe(2);
  snapshot(3, ["B"]);
  expect(snapshot(4).history).toEqual(["B"]);
  close();
});
