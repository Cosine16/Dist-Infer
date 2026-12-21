import { mount, type VueWrapper } from "@vue/test-utils";
import { describe, expect, it } from "vitest";
import DeviceBranch from "./DeviceBranch.vue";
import ServiceMetrics from "./ServiceMetrics.vue";
import { node, snapshot } from "../tests/fixtures";
import type { Device, InstanceMetrics, MonitorBackendInstance } from "./types";

function emptyMetrics(): InstanceMetrics {
  return {
    running: 0,
    succeeded: 0,
    failed: 0,
    canceled: 0,
    timeouts: 0,
    unavailable: 0,
    stale: false,
  };
}

function managedDevice(status: "online" | "offline"): Device {
  return {
    id: "manager-alpha",
    label: "alpha",
    kind: "board",
    tags: ["manager"],
    parent: "",
    link: "",
    stream_configured: false,
    heartbeat: { status, seen: "2026-12-21T03:00:00Z" },
    services: [{ instance: "manager:alpha:one", models: ["chat"], auto: false }],
  };
}

function mountDevice(device: Device, backendInstances: MonitorBackendInstance[] = []) {
  return mount(DeviceBranch, {
    props: {
      device,
      devices: [device],
      snapshot: snapshot({ devices: [device], backend_instances: backendInstances }),
      ready: true,
    },
  });
}

function field(wrapper: VueWrapper, label: string) {
  const term = wrapper.findAll("dt").find(item => item.text() === label);
  expect(term, label).toBeDefined();
  return term?.element.parentElement?.querySelector("dd")?.textContent;
}

describe("ServiceMetrics", () => {
  it("distinguishes an empty sample from measured zero and unavailable history", () => {
    const empty = mount(ServiceMetrics, { props: { metrics: emptyMetrics() } });
    expect(empty.text()).toContain("Scheduler 执行指标");
    expect(empty.text()).toContain("独立于节点心跳");
    expect(empty.text()).toContain("暂无已完成执行");
    for (const label of ["执行中", "成功", "失败", "已取消", "其中超时", "其中不可用"]) {
      expect(field(empty, label)).toBe("0");
    }
    for (const label of ["平均耗时", "最近耗时", "更新时间"]) {
      expect(field(empty, label)).toBe("—");
    }

    const legacy = mount(ServiceMetrics);
    expect(legacy.text()).toContain("旧版 Scheduler 快照未提供指标");
    expect(field(legacy, "执行中")).toBe("—");
    expect(field(legacy, "成功")).toBe("—");
  });

  it("shows every outcome, measured zero durations, update time, and old-sample meaning", () => {
    const updated = "2026-12-21T04:00:00Z";
    const wrapper = mount(ServiceMetrics, {
      props: {
        metrics: {
          running: 2,
          succeeded: 3,
          failed: 2,
          canceled: 1,
          timeouts: 1,
          unavailable: 1,
          average_us: 0,
          last_us: 0,
          updated_at: updated,
          stale: true,
        },
      },
    });
    for (const [label, value] of Object.entries({
      "执行中": "2", "成功": "3", "失败": "2", "已取消": "1", "其中超时": "1", "其中不可用": "1",
      "平均耗时": "0 µs", "最近耗时": "0 µs",
    })) {
      expect(field(wrapper, label)).toBe(value);
    }
    expect(wrapper.get("time").attributes("datetime")).toBe(updated);
    expect(wrapper.text()).toContain("旧样本");
    expect(wrapper.text()).toContain("不代表健康状态");
  });

  it("renders Scheduler metrics per service independently of heartbeat", () => {
    const device = managedDevice("offline");
    const wrapper = mountDevice(device, [{
      ...node("manager:alpha:one", true),
      metrics: { ...emptyMetrics(), running: 1, last_us: 25, average_us: 25, updated_at: "2026-12-21T04:00:00Z" },
    }]);
    expect(wrapper.get(".heartbeat").text()).toContain("离线");
    expect(wrapper.get(".service-metrics").text()).toContain("Scheduler 执行指标");
    expect(field(wrapper, "执行中")).toBe("1");
    expect(field(wrapper, "最近耗时")).toBe("25 µs");
  });
});

describe("DeviceBranch", () => {
  it("shows no active instance for a retained service without a backend entry", () => {
    const device = managedDevice("offline");
    const wrapper = mountDevice(device);

    expect(wrapper.get(".heartbeat").text()).toContain("离线");
    expect(wrapper.get(".pick").text()).toContain("manager:alpha:one");
    expect(wrapper.text()).toContain("当前无活跃实例");
    expect(wrapper.find(".service-metrics").exists()).toBe(false);
    expect(wrapper.text()).not.toContain("旧版 Scheduler 快照未提供指标");
  });

  it("keeps failed Scheduler metrics visible while the heartbeat is online", () => {
    const device = managedDevice("online");
    const wrapper = mountDevice(device, [{
      ...node("manager:alpha:one", true),
      metrics: { ...emptyMetrics(), failed: 2, updated_at: "2026-12-21T04:00:00Z" },
    }]);

    expect(wrapper.get(".heartbeat").text()).toContain("在线");
    expect(wrapper.get(".service-metrics").text()).toContain("Scheduler 执行指标");
    expect(field(wrapper, "失败")).toBe("2");
    expect(wrapper.text()).not.toContain("当前无活跃实例");
    expect(wrapper.text()).not.toContain("旧版 Scheduler 快照未提供指标");
  });
});
