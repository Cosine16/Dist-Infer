import { flushPromises, mount } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import App from "./App.vue";
import { jsonResponse, snapshot } from "../tests/fixtures";

it("shows the configured link and sends only this conversation to the selected instance", async () => {
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  const data = snapshot({
    devices: [
      { id: "pc", label: "电脑", kind: "pc", tags: [], parent: "", link: "", stream_configured: false,
        services: [{instance: "gpu-b", models: ["chat"], auto: false}] },
      { id: "board", label: "开发板", kind: "board", tags: ["ARM64"], parent: "pc", link: "SSH",
        stream_configured: true, services: [{instance: "gpu-a", models: ["chat"], auto: true}] },
    ],
    streams: {board: true},
  });
  const fetch = vi.fn().mockResolvedValueOnce(jsonResponse(data)).mockImplementation(async () =>
    jsonResponse({choices: [{message: {content: "你好"}}]}));
  vi.stubGlobal("fetch", fetch);
  const wrapper = mount(App);
  await flushPromises();
  expect(wrapper.get(".wire").text()).toBe("SSH");
  expect(wrapper.text()).toContain("正在推流");
  expect(wrapper.text()).toContain("ARM64");
  expect(wrapper.get(".talk").attributes("disabled")).toBeDefined();
  await wrapper.get(".children .talk").trigger("click");
  for (const text of ["一", "二"]) {
    await wrapper.get("textarea").setValue(text);
    await wrapper.get("form").trigger("submit");
    await flushPromises();
  }
  const [path, request] = fetch.mock.calls[2];
  expect(path).toBe("/v1/chat/completions");
  expect(request.headers["X-Backend-Instance"]).toBe("gpu-a");
  expect(JSON.parse(request.body).messages).toEqual([
    {role: "user", content: "一"}, {role: "assistant", content: "你好"}, {role: "user", content: "二"},
  ]);
  expect(wrapper.text()).toContain("上下文 · 2 轮");
  wrapper.unmount();
});

it.each([["online", "在线"], ["expired", "心跳过期"], ["offline", "离线"]] as const)(
  "renders %s independently of service readiness", async (status, label) => {
    const seen = "2026-12-21T05:00:00Z";
    const data = snapshot({ devices: [{
      id: "manager-alpha", label: "alpha", kind: "board", tags: ["manager"],
      parent: "", link: "", stream_configured: false,
      heartbeat: {status, seen, arch: "arm64", cpus: 4},
      services: [{instance: "manager:alpha:one", models: ["qwen"], auto: false}],
    }] });
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(jsonResponse(data)));
    const wrapper = mount(App);
    await flushPromises();
    expect(wrapper.get(".heartbeat").text()).toContain(label);
    expect(wrapper.get(".heartbeat").text()).toContain("arm64 · 4 个逻辑处理器");
    expect(wrapper.get("time").attributes("datetime")).toBe(seen);
    expect(wrapper.text()).toContain("qwen");
    expect(wrapper.get(".talk").attributes("disabled")).toBeDefined();
    wrapper.unmount();
  },
);
