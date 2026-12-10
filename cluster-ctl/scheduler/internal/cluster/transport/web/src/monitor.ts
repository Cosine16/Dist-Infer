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

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isStringArray(value: unknown): value is string[] {
  return Array.isArray(value) && value.every((item) => typeof item === "string");
}

function parseMonitorStatus(value: unknown): MonitorStatus {
  if (!isRecord(value) ||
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
      !value.backend_instances.every((backend) =>
        isRecord(backend) &&
        typeof backend.instance_id === "string" &&
        typeof backend.available === "boolean"
      )) {
    throw new Error("invalid monitor status snapshot");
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
