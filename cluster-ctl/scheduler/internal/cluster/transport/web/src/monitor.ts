import { reactive } from "vue";

import type { MonitorState, MonitorStatus } from "./types";

export type MonitorFetch = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>;
export type TimerCallback = () => void | Promise<void>;

export interface MonitorOptions {
  refreshIntervalMs: number;
  fetch?: MonitorFetch;
  now?: () => number;
  setInterval?: (callback: TimerCallback, delay: number) => unknown;
  clearInterval?: (handle: unknown) => void;
  setTimeout?: (callback: () => void, delay: number) => unknown;
  clearTimeout?: (handle: unknown) => void;
}

export interface MonitorController {
  state: MonitorState;
  ready: Promise<void>;
  refresh: () => Promise<void>;
  checkFreshness: () => boolean;
  stop: () => void;
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isStringArray(value: unknown): value is string[] {
  return Array.isArray(value) && value.every((item) => typeof item === "string");
}

export function timestamp(value: unknown) {
  return typeof value === "string" && Number.isFinite(Date.parse(value));
}

export function count(value: unknown) {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function validMetrics(metrics: unknown) {
  if (!isRecord(metrics)) return false;
  const durations = [metrics.average_us, metrics.last_us];
  return count(metrics.running) && count(metrics.succeeded) && count(metrics.failed) &&
    count(metrics.canceled) && count(metrics.timeouts) && count(metrics.unavailable) &&
    durations.every(value => value === undefined || value === null || count(value)) &&
    (metrics.updated_at === undefined || metrics.updated_at === null || timestamp(metrics.updated_at)) &&
    typeof metrics.stale === "boolean";
}

function validBackend(node: unknown) {
  return isRecord(node) && typeof node.instance_id === "string" &&
    typeof node.available === "boolean" && typeof node.probing === "boolean" &&
    count(node.capacity) && Number(node.capacity) > 0 &&
    (node.metrics === undefined || validMetrics(node.metrics)) &&
    Array.isArray(node.probes) && node.probes.length <= 24 && node.probes.every(p =>
      isRecord(p) && timestamp(p.at) && typeof p.ok === "boolean") &&
    Array.isArray(node.jobs) && node.jobs.every(j =>
      isRecord(j) && timestamp(j.started) && typeof j.id === "string" && typeof j.model === "string");
}

function validHeartbeat(h: unknown) {
  return isRecord(h) && timestamp(h.seen) &&
    (h.status === "online" || h.status === "expired" || h.status === "offline") &&
    (h.arch === undefined || typeof h.arch === "string") &&
    (h.cpus === undefined || count(h.cpus));
}

function validDevice(d: unknown) {
  return isRecord(d) && (d.heartbeat === undefined || validHeartbeat(d.heartbeat)) && typeof d.id === "string" && typeof d.label === "string" &&
    (d.kind === "pc" || d.kind === "board" || d.kind === "server") &&
    typeof d.parent === "string" && typeof d.link === "string" &&
    typeof d.stream_configured === "boolean" && isStringArray(d.tags) &&
    Array.isArray(d.services) && d.services.every(s => isRecord(s) &&
      typeof s.instance === "string" && typeof s.auto === "boolean" && isStringArray(s.models));
}

function parseMonitorStatus(value: unknown): MonitorStatus {
  if (!isRecord(value) ||
      (value.session !== undefined && (typeof value.session !== "string" || !/^[a-f0-9]{32}$/.test(value.session))) ||
      typeof value.instance_id !== "string" ||
      typeof value.alive !== "boolean" ||
      typeof value.ready !== "boolean" ||
      typeof value.observed_at !== "string" ||
      !Number.isFinite(Date.parse(value.observed_at)) ||
      !Number.isSafeInteger(value.refresh_interval_ms) ||
      (value.refresh_interval_ms as number) <= 0 ||
      !isRecord(value.configuration) ||
      !Number.isSafeInteger(value.configuration.model_count) ||
      (value.configuration.model_count as number) < 0 ||
      !isStringArray(value.configuration.model_ids) ||
      value.configuration.model_count !== value.configuration.model_ids.length ||
      !Array.isArray(value.backend_instances) ||
      !value.backend_instances.every(validBackend) ||
      (value.devices !== undefined && (!Array.isArray(value.devices) || !value.devices.every(validDevice))) ||
      (value.streams !== undefined && (!isRecord(value.streams) ||
        !Object.values(value.streams).every(v => v === null || typeof v === "boolean"))) ||
      !count(value.probe_interval_ms) ||
      !isRecord(value.waiting) || !Object.values(value.waiting).every(count) ||
      !Array.isArray(value.events) || !value.events.every(e =>
        isRecord(e) && timestamp(e.at) && typeof e.kind === "string" &&
        typeof e.instance === "string" && typeof e.model === "string" && typeof e.id === "string")) {
    throw new Error("invalid monitor status snapshot");
  }
  const seen = new Set<string>();
  for (const d of value.devices ?? []) {
    if (!d.id || seen.has(d.id) || (d.parent && !seen.has(d.parent))) throw new Error("invalid topology");
    seen.add(d.id);
  }
  return value as unknown as MonitorStatus;
}

/**
 * Starts an immediate status attempt and schedules one attempt per configured interval.
 * refreshIntervalMs comes from the Go-rendered HTML root, not from dynamically changing
 * snapshot data. Fetch, clock, and timer options are deterministic test seams; browser
 * defaults provide the same behavior.
 *
 * Concurrent callers share the in-flight attempt, which is aborted after one interval.
 * refresh resolves after that shared attempt, including failure. checkFreshness performs
 * no request; it returns whether browser receipt time has aged the last success beyond
 * three intervals without a later failure. The ready promise settles after the first
 * attempt, including failure, and does not represent the snapshot's service-ready flag.
 *
 * stop clears only the periodic interval. It does not abort an active request, which
 * may still finish and update state.
 */
export function startMonitor(options: MonitorOptions): MonitorController {
  const state = reactive<MonitorState>({
    phase: "loading",
    snapshot: null,
    lastSuccessAt: null,
    refreshing: false,
    error: null,
  });
  const fetchImpl = options.fetch ?? ((input: RequestInfo | URL, init?: RequestInit) => fetch(input, init));
  const now = options.now ?? Date.now;
  const schedule = options.setInterval ?? ((callback: TimerCallback, delay: number) => setInterval(callback, delay));
  const unschedule = options.clearInterval ?? ((handle: unknown) => clearInterval(handle as ReturnType<typeof setInterval>));
  const scheduleTimeout = options.setTimeout ?? ((callback: () => void, delay: number) => setTimeout(callback, delay));
  const unscheduleTimeout = options.clearTimeout ?? ((handle: unknown) => clearTimeout(handle as ReturnType<typeof setTimeout>));

  let inFlight: Promise<void> | undefined;

  function refresh(): Promise<void> {
    if (inFlight) return inFlight;
    state.refreshing = true;
    const controller = new AbortController();
    let timeoutHandle: unknown;
    const request = (async () => {
      const response = await fetchImpl("/api/v1/monitor/status", {
        headers: { Accept: "application/json" },
        cache: "no-store",
        signal: controller.signal,
      });
      if (!response.ok) throw new Error(`HTTP ${response.status}`);
      return parseMonitorStatus(await response.json());
    })();
    const timeout = new Promise<never>((_, reject) => {
      timeoutHandle = scheduleTimeout(() => {
        controller.abort();
        reject(new Error("snapshot request timed out"));
      }, options.refreshIntervalMs);
    });
    inFlight = Promise.race([request, timeout]).then((status) => {
      state.snapshot = status;
      state.lastSuccessAt = now();
      state.phase = status.alive && status.ready ? "healthy" : "unhealthy";
      state.error = null;
    }).catch((error: unknown) => {
      state.phase = "unknown";
      state.error = error instanceof Error ? error.message : String(error);
    }).finally(() => {
      unscheduleTimeout(timeoutHandle);
      state.refreshing = false;
      inFlight = undefined;
    });
    return inFlight;
  }

  // Browser receipt time drives freshness. A failure remains unknown until recovery
  // and outranks stale; server observed_at is display data, not a freshness clock.
  function checkFreshness(): boolean {
    if (state.error !== null || state.lastSuccessAt === null) return false;
    if (now() - state.lastSuccessAt <= options.refreshIntervalMs * 3) return false;
    state.phase = "stale";
    return true;
  }

  function tick(): Promise<void> {
    checkFreshness();
    return refresh();
  }

  const ready = refresh();
  const timer = schedule(tick, options.refreshIntervalMs);

  return {
    state,
    ready,
    refresh,
    checkFreshness,
    stop: () => unschedule(timer),
  };
}
