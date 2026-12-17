import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import Manager from "./Manager.vue";

it("selects a variant and downloads through the selected node, not the local machine", async () => {
  const requests: string[] = [];
  const fetcher = vi.fn(async (path: string, init: RequestInit) => {
    expect(new Headers(init.headers).get("Authorization")).toBe("Bearer admin");
    expect(path.startsWith("/api/v1/nodes/alpha/")).toBe(true);
    const route = path.slice("/api/v1/nodes/alpha/".length).split("?")[0];
    if (route === "tasks/events") return new Response(null, { status: 503 });
    if (route === "catalog/recommendations")
      return Response.json({
        models: [{ id: "test", name: "org/test", best_quant: "Q4_K_M" }],
      });
    if (route === "catalog/test/variants")
      return Response.json({
        repo: "org/gguf",
        files: ["test-Q8_0.gguf", "test-Q4_K_M.gguf"],
      });
    if (route === "downloads") {
      requests.push(String(init.body));
      return Response.json({ id: "one", status: "running" }, { status: 202 });
    }
    return Response.json([]);
  });
  vi.stubGlobal("fetch", fetcher);
  const view = mount(Manager, { props: { node: "alpha" } });
  await view.get("input").setValue("admin");
  await view.get("form").trigger("submit");
  await flushPromises();
  for (const text of ["模型市场", "选择版本", "只下载"]) {
    const button = view.findAll("button").find((b) => b.text() === text);
    if (!button) throw Error("missing action " + text);
    await button.trigger("click");
    await flushPromises();
  }
  expect(requests).toHaveLength(1);
  expect(JSON.parse(requests[0])).toMatchObject({
    source: "hf",
    repo: "org/gguf",
    file: "test-Q4_K_M.gguf",
  });
  view.unmount();
});
