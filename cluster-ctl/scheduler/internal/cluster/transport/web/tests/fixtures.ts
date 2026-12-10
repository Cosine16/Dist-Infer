import type { MonitorStatus } from "../src/types";

export function snapshot(overrides: Partial<MonitorStatus> = {}): MonitorStatus {
  return {
    instance_id: "edge-scheduler-a",
    alive: true,
    ready: true,
    observed_at: "2026-12-10T00:00:00Z",
    refresh_interval_ms: 5000,
    configuration: { model_count: 2, model_ids: ["chat", "vision"] },
    backend_instances: [
      { instance_id: "gpu-a", available: true },
      { instance_id: "gpu-b", available: false },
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
