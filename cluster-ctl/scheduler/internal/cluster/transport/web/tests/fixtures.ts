import type { MonitorStatus } from "../src/types";

export function node(instance_id: string, available: boolean) {
  return { instance_id, available, probing: false, capacity: 2, jobs: [], probes: [] };
}

export function snapshot(overrides: Partial<MonitorStatus> = {}): MonitorStatus {
  return {
    instance_id: "edge-scheduler-a",
    alive: true,
    ready: true,
    observed_at: "2026-12-10T00:00:00Z",
    refresh_interval_ms: 5000,
    configuration: { model_count: 2, model_ids: ["chat", "vision"] },
    probe_interval_ms: 1000,
    waiting: { chat: 0, vision: 0 },
    events: [],
    backend_instances: [
      node("gpu-a", true),
      node("gpu-b", false),
    ],
    ...overrides,
  };
}

export function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}
