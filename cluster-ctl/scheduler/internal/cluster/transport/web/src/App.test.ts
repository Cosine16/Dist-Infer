import { flushPromises, mount } from "@vue/test-utils";
import { nextTick } from "vue";
import { afterEach, describe, expect, it, vi } from "vitest";

import App from "./App.vue";
import { node, jsonResponse, snapshot } from "../tests/fixtures";

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("App", () => {
  it("renders the scheduler summary, models, and every backend availability", async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse(snapshot()));
    vi.stubGlobal("fetch", fetchMock);
    const wrapper = mount(App, { props: { refreshIntervalMs: 5000 } });
    await flushPromises();

    expect(wrapper.get("h1").text()).toBe("服务调度监视器");
    expect(wrapper.get('[role="status"]').text()).toBe("正常");
    expect(wrapper.text()).toContain("edge-scheduler-a");
    expect(wrapper.text()).toContain("存活");
    expect(wrapper.text()).toContain("接受请求");
    expect(wrapper.text()).toContain("公开模型数");
    expect(wrapper.text()).toContain("2 个");
    expect(wrapper.text()).toContain("可用后端");
    expect(wrapper.text()).toContain("1 / 2");

    const models = wrapper.findAll('[aria-label="公开模型列表"] li');
    expect(models.map((item) => item.get("span").text())).toEqual(["chat", "vision"]);
    expect(models[0].text()).toContain("排队 0");
    const backends = wrapper.findAll('[aria-label="后端实例列表"] li');
    expect(backends).toHaveLength(2);
    expect(backends[0]?.text()).toContain("gpu-a");
    expect(backends[0]?.text()).toContain("可用");
    expect(backends[1]?.text()).toContain("gpu-b");
    expect(backends[1]?.text()).toContain("不可用");
    expect(wrapper.text()).toContain("服务端观测时间：2026-12-10T00:00:00Z");
    expect(wrapper.text()).toContain("浏览器最后成功接收");
    expect(wrapper.text()).toContain("每 5000 毫秒自动刷新");
    wrapper.unmount();
  });

  it("bases overall readiness only on alive and ready, not backend availability", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(jsonResponse(snapshot({
      alive: true,
      ready: false,
      backend_instances: [node("gpu-a", true)],
    }))));
    const wrapper = mount(App, { props: { refreshIntervalMs: 5000 } });
    await flushPromises();

    expect(wrapper.get('[role="status"]').text()).toBe("未就绪");
    expect(wrapper.text()).toContain("存活");
    expect(wrapper.text()).toContain("暂停接入");
    expect(wrapper.text()).toContain("1 / 1");
    expect(wrapper.get('[aria-label="后端实例列表"]').text()).toContain("可用");
    wrapper.unmount();
  });

  it("explains an initial failure when there is no successful history", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new Error("network offline")));
    const wrapper = mount(App, { props: { refreshIntervalMs: 5000 } });
    await flushPromises();

    expect(wrapper.get('[role="status"]').text()).toBe("监视中断 / 未知");
    expect(wrapper.get('[role="alert"]').text()).toContain("监视中断，尚未获得状态快照");
    expect(wrapper.find('[aria-label="公开模型列表"]').exists()).toBe(false);
    expect(wrapper.find('[aria-label="后端实例列表"]').exists()).toBe(false);
    expect(wrapper.text()).toContain("尚无成功快照");
    expect(wrapper.findAll(".empty-state").map((item) => item.text())).toEqual([
      "尚无状态快照",
      "尚无状态快照",
    ]);
    wrapper.unmount();
  });

  it("keeps the last snapshot after a failed manual refresh and recovers on the next refresh", async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(jsonResponse(snapshot()))
      .mockRejectedValueOnce(new Error("HTTP 503"))
      .mockResolvedValueOnce(jsonResponse(snapshot({
        observed_at: "2026-12-10T00:00:10Z",
        configuration: { model_count: 1, model_ids: ["chat-v2"] },
        backend_instances: [node("gpu-c", true)],
      })));
    vi.stubGlobal("fetch", fetchMock);
    const wrapper = mount(App, { props: { refreshIntervalMs: 5000 } });
    await flushPromises();

    await wrapper.get("button").trigger("click");
    await flushPromises();
    expect(wrapper.get('[role="status"]').text()).toBe("监视中断 / 未知");
    expect(wrapper.get('[role="alert"]').text()).toContain("监视中断，当前展示最后一次成功快照");
    expect(wrapper.text()).toContain("以下内容为最后一次成功快照");
    expect(wrapper.text()).toContain("服务端观测时间：2026-12-10T00:00:00Z");
    expect(wrapper.get('[aria-label="后端实例列表"]').text()).toContain("gpu-a");

    await wrapper.get("button").trigger("click");
    await flushPromises();
    expect(wrapper.get('[role="status"]').text()).toBe("正常");
    expect(wrapper.find('[role="alert"]').exists()).toBe(false);
    expect(wrapper.text()).toContain("服务端观测时间：2026-12-10T00:00:10Z");
    expect(wrapper.get('[aria-label="公开模型列表"]').text()).toContain("chat-v2");
    expect(wrapper.get('[aria-label="后端实例列表"]').text()).toContain("gpu-c");
    expect(fetchMock).toHaveBeenCalledTimes(3);
    wrapper.unmount();
  });

  it("announces an expired snapshot without discarding it before recovery", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-12-10T00:00:00Z"));
    let tick: (() => void | Promise<void>) | undefined;
    let resolveResponse!: (response: Response) => void;
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(jsonResponse(snapshot()))
      .mockReturnValueOnce(new Promise<Response>((resolve) => {
        resolveResponse = resolve;
      }));
    vi.stubGlobal("fetch", fetchMock);
    vi.stubGlobal("setInterval", vi.fn((callback: () => void | Promise<void>) => {
      tick = callback;
      return 17;
    }));
    const wrapper = mount(App, { props: { refreshIntervalMs: 5000 } });
    await flushPromises();

    vi.setSystemTime(new Date("2026-12-10T00:00:15.001Z"));
    const pending = tick?.();
    await nextTick();
    expect(wrapper.get('[role="status"]').text()).toBe("状态过期");
    expect(wrapper.get('[role="alert"]').text()).toContain("状态过期，当前展示最后一次成功快照");
    expect(wrapper.text()).toContain("服务端观测时间：2026-12-10T00:00:00Z");
    expect(wrapper.get('[aria-label="后端实例列表"]').text()).toContain("gpu-b");

    resolveResponse(jsonResponse(snapshot({ observed_at: "2026-12-10T00:00:15Z" })));
    await pending;
    await flushPromises();
    expect(wrapper.get('[role="status"]').text()).toBe("正常");
    expect(wrapper.find('[role="alert"]').exists()).toBe(false);
    wrapper.unmount();
  });

  it("stops periodic requests when unmounted", async () => {
    vi.useFakeTimers();
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse(snapshot()));
    vi.stubGlobal("fetch", fetchMock);
    const wrapper = mount(App, { props: { refreshIntervalMs: 5000 } });
    await flushPromises();
    expect(fetchMock).toHaveBeenCalledOnce();

    wrapper.unmount();
    await vi.advanceTimersByTimeAsync(20000);
    expect(fetchMock).toHaveBeenCalledOnce();
  });
});

it("selects a node and filters live jobs, incidents and their recovery", async () => {
  const at = "2026-12-09T23:59:55Z";
  const job = { id: "req-42", model: "chat", started: at };
  const broken = { ...node("gpu-b", false), probes: [{ at, ok: false }] };
  const fetchMock = vi.fn().mockResolvedValueOnce(jsonResponse(snapshot({
    backend_instances: [{ ...node("gpu-a", true), jobs: [job] }, broken],
    events: [{ at, instance: "gpu-b", kind: "probe_failed", model: "", id: "" }],
  }))).mockResolvedValueOnce(jsonResponse(snapshot({
    backend_instances: [node("gpu-a", true), node("gpu-b", true)],
  })));
  vi.stubGlobal("fetch", fetchMock);
  const wrapper = mount(App);
  await flushPromises();
  expect(wrapper.get(".detail").text()).toContain("5.0 秒");
  await wrapper.findAll('[aria-label="后端实例列表"] button')[1].trigger("click");
  expect(wrapper.get(".detail").text()).toContain("心跳失败");
  const tabs = wrapper.findAll("nav button");
  await tabs[1].trigger("click");
  expect(wrapper.get("table").text()).toContain("req-42");
  await wrapper.get("select").setValue("gpu-b");
  expect(wrapper.get("table").text()).toContain("暂无执行中作业");
  await tabs[2].trigger("click");
  expect(wrapper.get(".activity").text()).toContain("自动恢复");
  await wrapper.get(".primary").trigger("click");
  await flushPromises();
  expect(wrapper.get(".activity").text()).toContain("无不可用节点");
  expect(wrapper.get(".detail").text()).toContain("gpu-b");
  wrapper.unmount();
});
