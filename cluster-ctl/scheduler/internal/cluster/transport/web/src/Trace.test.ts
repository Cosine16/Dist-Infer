import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, expect, it, vi } from "vitest";
import App from "./App.vue";
import { jsonResponse, node, snapshot } from "../tests/fixtures";

const session = "a".repeat(32);
const id = "req-0000000000000001";
const job = { id, model: "chat", started: "2026-12-10T00:00:00Z" };
const status = { ...snapshot(), session, backend_instances: [{ ...node("a", true), jobs: [job] }] };
const recent = { ...job, outcome: "completed", elapsed_us: 7200 };
const steps = [
  { stage: "received", elapsed_us: 0 },
  { stage: "validation", elapsed_us: 10 },
  { stage: "decision", elapsed_us: 30, cursor: "a", reason: "automatic", candidates: [
    { instance: "a", available: true, in_flight: 1, capacity: 1, reason: "full" },
    { instance: "b", available: true, in_flight: 0, capacity: 1, reason: "selected" },
  ] },
  { stage: "dispatched", elapsed_us: 100 },
  { stage: "executed", elapsed_us: 7100 },
  { stage: "finished", elapsed_us: 7200 },
];
const detail = { session, ...recent, steps, truncated: false, unsuccessful_rechecks: 0 };
afterEach(() => vi.unstubAllGlobals());

it("opens a running job and finds the completed decision in recent requests", async () => {
  const fetch = vi.fn()
    .mockResolvedValueOnce(jsonResponse(status))
    .mockResolvedValueOnce(jsonResponse({ ...detail, outcome: "processing", steps: steps.slice(0,4) }))
    .mockResolvedValueOnce(jsonResponse({ session, requests: [recent] }))
    .mockResolvedValueOnce(jsonResponse(detail));
  vi.stubGlobal("fetch", fetch);
  const page = mount(App);
  await flushPromises();
  async function click(label: string) {
    const button = page.findAll("button").find(b => b.text() === label);
    expect(button, label).toBeDefined();
    await button!.trigger("click");
    await flushPromises();
  }
  await click("推理作业");
  await click(id);
  expect(page.text()).toContain("处理中");
  expect(page.text()).toContain("已满");
  expect(page.text()).toContain("选中");
  await click("近期记录");
  await click(id);
  expect(page.text()).toContain("已结束");
  expect(page.text()).toContain("7 毫秒");
  expect(fetch.mock.calls[3][0]).toBe("/api/v1/monitor/requests/" + id);
  expect(fetch.mock.calls[3][1].headers["X-Monitor-Session"]).toBe(session);
  page.unmount();
});

it("clears old history immediately when a new scheduler reuses IDs", async () => {
  const fetch = vi.fn()
    .mockResolvedValueOnce(jsonResponse(status))
    .mockResolvedValueOnce(jsonResponse({ session, requests: [recent] }))
    .mockResolvedValueOnce(jsonResponse({ ...status, session: "b".repeat(32) }))
    .mockRejectedValueOnce(new Error("offline"));
  vi.stubGlobal("fetch", fetch);
  const page = mount(App);
  await flushPromises();
  await page.findAll("button").find(b => b.text() === "请求追踪")!.trigger("click");
  await flushPromises();
  expect(page.get(".activity").text()).toContain(id);
  await page.get("button").trigger("click");
  await flushPromises();
  expect(page.get(".activity").text()).not.toContain(id);
  expect(page.get(".activity").text()).toContain("快照过期");
  page.unmount();
});

it("rejects malformed candidate data and distinguishes an evicted ID on lookup", async () => {
  const bad = { ...detail, steps: steps.map(s => s.candidates ?
    { ...s, candidates: [{ ...s.candidates[0], capacity: "secret" }] } : s) };
  vi.stubGlobal("fetch", vi.fn()
    .mockResolvedValueOnce(jsonResponse(status))
    .mockResolvedValueOnce(jsonResponse({ session, requests: [] }))
    .mockResolvedValueOnce(jsonResponse(bad))
    .mockResolvedValueOnce(jsonResponse({ error: { type: "evicted" } }, 410)));
  const page = mount(App);
  await flushPromises();
  await page.findAll("button").find(b => b.text() === "请求追踪")!.trigger("click");
  await flushPromises();
  await page.get('input[aria-label="请求 ID"]').setValue(id);
  await page.get(".activity form").trigger("submit");
  await flushPromises();
  expect(page.text()).toContain("快照过期");
  expect(page.text()).not.toContain("secret");
  await page.get(".activity form").trigger("submit");
  await flushPromises();
  expect(page.text()).toContain("记录已淘汰");
  page.unmount();
});

it("marks hung detail reads stale on the page interval, recovers and aborts on unmount", async () => {
  vi.useFakeTimers();
  try {
    const signals: AbortSignal[] = [];
    let recovered = false;
    vi.stubGlobal("fetch", vi.fn((url: string, init: RequestInit) => {
      if (url.endsWith("/status")) return Promise.resolve(jsonResponse(status));
      signals.push(init.signal!);
      if (recovered) return Promise.resolve(jsonResponse(detail));
      return new Promise(() => {});
    }));
    const page = mount(App, { props: { refreshIntervalMs: 1000 } });
    await flushPromises();
    await page.findAll("button").find(b => b.text() === "推理作业")!.trigger("click");
    await page.findAll("button").find(b => b.text() === id)!.trigger("click");
    await vi.advanceTimersByTimeAsync(1001);
    expect(signals[0].aborted).toBe(true);
    expect(page.get(".activity").text()).toContain("快照过期");
    recovered = true;
    await vi.advanceTimersByTimeAsync(1000);
    expect(page.get(".activity").text()).toContain("已结束");
    expect(page.get(".activity").text()).not.toContain("快照过期");
    recovered = false;
    await vi.advanceTimersByTimeAsync(1000);
    page.unmount();
    expect(signals.at(-1)?.aborted).toBe(true);
  } finally {
    vi.useRealTimers();
  }
});

it("separates debug wait from queue and execution in a ten-step trace", async () => {
  const timeline = [
    ...steps.slice(0, 2),
    { stage: "debug_hit", elapsed_us: 20 },
    { stage: "debug_released", elapsed_us: 5020 },
    { ...steps[2], elapsed_us: 5030, candidates: steps[2].candidates?.slice(0, 1) },
    { stage: "queued", reason: "no_capacity", elapsed_us: 5040 },
    { ...steps[2], reason: "capacity_available", elapsed_us: 8040 },
    { stage: "dispatched", elapsed_us: 8100 },
    { stage: "executed", elapsed_us: 15100 },
    { stage: "finished", elapsed_us: 15200 },
  ];
  vi.stubGlobal("fetch", vi.fn()
    .mockResolvedValueOnce(jsonResponse(status))
    .mockResolvedValueOnce(jsonResponse({ ...detail, steps: timeline, elapsed_us: 15200, debug_wait_us: 5000 })));
  const page = mount(App);
  await flushPromises();
  await page.findAll("button").find(b => b.text() === "推理作业")!.trigger("click");
  await page.findAll("button").find(b => b.text() === id)!.trigger("click");
  await flushPromises();
  for (const label of ["人工等待 5 毫秒", "排队耗时 3 毫秒", "执行耗时 7 毫秒", "人工放行"]) {
    expect(page.text()).toContain(label);
  }
  page.unmount();
});
