import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, expect, it, vi } from "vitest";
import App from "./App.vue";
import { jsonResponse, snapshot } from "../tests/fixtures";

const session = "d".repeat(32);
const id = "req-0000000000000001";
const view = { session, revision: 1, enabled: false, rule: "", waiting: [], capacity: 2, timeout_ms: 30000 };
const hit = { ...view, enabled: true, revision: 4, waiting: [{
  id, model: "chat", wait_ms: 2000, remaining_ms: 28000,
  steps: ["received", "validation", "debug_hit"].map((stage, i) => ({ stage, elapsed_us: i * 10 })),
}] };

afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers(); });

it("authenticates, arms the next match and releases only that waiting request", async () => {
  vi.useFakeTimers();
  const fetch = vi.fn()
    .mockResolvedValueOnce(jsonResponse({ ...snapshot(), session }))
    .mockResolvedValueOnce(jsonResponse(view))
    .mockResolvedValueOnce(jsonResponse({ ...view, enabled: true, revision: 2 }))
    .mockResolvedValueOnce(jsonResponse({ ...view, enabled: true, rule: "chat", revision: 3 }))
    .mockResolvedValueOnce(jsonResponse(hit))
    .mockResolvedValueOnce(jsonResponse({ ...view, enabled: true, revision: 5 }));
  vi.stubGlobal("fetch", fetch);
  const page = mount(App, { attachTo: document.body });
  await flushPromises();
  async function click(text: string) {
    const b = page.findAll("button").find(b => b.text() === text);
    expect(b, text).toBeDefined();
    await b!.trigger("click");
    await flushPromises();
  }
  await click("调度调试");
  await page.get('input[type="password"]').setValue("test-secret");
  await click("连接调试");
  await click("开启调试");
  await click("拦截下一条");
  expect(JSON.parse(fetch.mock.calls[3][1].body)).toMatchObject({ action: "arm", model: "chat", revision: 2 });
  await vi.advanceTimersByTimeAsync(1100);
  expect(page.text()).toContain(id);
  expect(page.text()).toContain("命中规则");
  expect(page.text()).toContain("剩余");
  await click("放行");
  expect(fetch.mock.calls[5][0]).toBe("/api/v1/debug");
  expect(fetch.mock.calls[5][1].headers.Authorization).toBe("Bearer test-secret");
  expect(JSON.parse(fetch.mock.calls[5][1].body)).toMatchObject({ action: "release", id, revision: 4, session });
  expect(page.text()).toContain("已放行");
  expect(page.html()).not.toContain("test-secret");
  await click("关闭面板");
  await vi.advanceTimersByTimeAsync(1200);
  expect(fetch).toHaveBeenCalledTimes(6);
  page.unmount();
});

it("reports a competing cancel, refreshes without replay and confirms cancellation", async () => {
  const fetch = vi.fn()
    .mockResolvedValueOnce(jsonResponse({ ...snapshot(), session }))
    .mockResolvedValueOnce(jsonResponse(hit))
    .mockResolvedValueOnce(jsonResponse({}, 409))
    .mockResolvedValueOnce(jsonResponse({ ...hit, revision: 5 }))
    .mockResolvedValueOnce(jsonResponse({ ...view, enabled: true, revision: 6 }));
  vi.stubGlobal("fetch", fetch);
  const page = mount(App);
  await flushPromises();
  await page.findAll("button").find(b => b.text() === "调度调试")!.trigger("click");
  await page.get('input[type="password"]').setValue("test-secret");
  await page.get(".debug form").trigger("submit");
  await flushPromises();
  const cancel = () => page.findAll("button").find(b => b.text() === "取消请求")!;
  await cancel().trigger("click");
  await flushPromises();
  expect(page.text()).toContain("命令未执行");
  expect(cancel().attributes("disabled")).toBeDefined();
  await page.findAll("button").find(b => b.text() === "刷新调试")!.trigger("click");
  await flushPromises();
  expect(fetch.mock.calls[3][1].method).toBe("GET");
  await cancel().trigger("click");
  await flushPromises();
  expect(JSON.parse(fetch.mock.calls[4][1].body)).toMatchObject({ action: "cancel", id, revision: 5 });
  expect(page.text()).toContain("已取消，未派发");
  page.unmount();
});

it("rejects invalid limits, recovers from hung polls and aborts when closed", async () => {
  vi.useFakeTimers();
  const signals: AbortSignal[] = [];
  const hang = (_: string, init: RequestInit) => {
    signals.push(init.signal!);
    return new Promise(() => {});
  };
  const fetch = vi.fn()
    .mockResolvedValueOnce(jsonResponse({ ...snapshot(), session }))
    .mockResolvedValueOnce(jsonResponse({ ...view, capacity: 0 }))
    .mockResolvedValueOnce(jsonResponse(view))
    .mockImplementationOnce(hang)
    .mockResolvedValueOnce(jsonResponse(hit))
    .mockImplementation(hang);
  vi.stubGlobal("fetch", fetch);
  const page = mount(App, { props: { refreshIntervalMs: 60000 } });
  await flushPromises();
  await page.findAll("button").find(b => b.text() === "调度调试")!.trigger("click");
  await page.get('input[type="password"]').setValue("test-secret");
  await page.get(".debug form").trigger("submit");
  await flushPromises();
  expect(page.text()).toContain("调试状态过期");
  await page.get(".debug form").trigger("submit");
  await flushPromises();
  await vi.advanceTimersByTimeAsync(6100);
  expect(signals[0].aborted).toBe(true);
  await vi.advanceTimersByTimeAsync(1000);
  expect(page.text()).toContain(id);
  expect(page.text()).not.toContain("调试状态过期");
  await vi.advanceTimersByTimeAsync(1000);
  page.unmount();
  expect(signals).toHaveLength(2);
  expect(signals[1].aborted).toBe(true);
});
