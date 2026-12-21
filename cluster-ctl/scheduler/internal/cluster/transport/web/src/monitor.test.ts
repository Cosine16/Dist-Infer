import { describe, expect, it, vi } from "vitest";
import { startMonitor } from "./monitor";
import { jsonResponse, snapshot } from "../tests/fixtures";

describe("startMonitor", () => {
  it("exposes the first successful snapshot and refreshes immediately", async () => {
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse(snapshot()));
    const monitor = startMonitor({
      refreshIntervalMs: 5000,
      fetch: fetchMock,
      now: () => 1000,
      setInterval: vi.fn(() => 17),
      clearInterval: vi.fn(),
    });

    expect(monitor.state.phase).toBe("loading");
    await monitor.ready;

    expect(fetchMock).toHaveBeenCalledOnce();
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/monitor/status",
      expect.objectContaining({ cache: "no-store" }),
    );
    expect(monitor.state).toMatchObject({
      phase: "healthy",
      snapshot: snapshot(),
      lastSuccessAt: 1000,
      refreshing: false,
      error: null,
    });
    monitor.stop();
  });

  it("shares one in-flight attempt between immediate, manual, and periodic callers", async () => {
    let resolveResponse!: (response: Response) => void;
    const fetchMock = vi.fn().mockReturnValue(new Promise<Response>((resolve) => {
      resolveResponse = resolve;
    }));
    let tick: (() => void | Promise<void>) | undefined;
    const monitor = startMonitor({
      refreshIntervalMs: 5000,
      fetch: fetchMock,
      setInterval: (callback) => {
        tick = callback;
        return 17;
      },
      clearInterval: vi.fn(),
    });

    const firstManual = monitor.refresh();
    const secondManual = monitor.refresh();
    const periodic = tick?.();

    expect(firstManual).toBe(secondManual);
    expect(periodic).toBe(firstManual);
    expect(fetchMock).toHaveBeenCalledOnce();
    expect(monitor.state.refreshing).toBe(true);

    resolveResponse(jsonResponse(snapshot()));
    await Promise.all([monitor.ready, firstManual, periodic]);
    expect(monitor.state.refreshing).toBe(false);
    monitor.stop();
  });

  it("settles the first ready attempt as unknown when the initial request fails", async () => {
    const monitor = startMonitor({
      refreshIntervalMs: 5000,
      fetch: vi.fn().mockRejectedValue(new Error("connection refused")),
      setInterval: vi.fn(() => 17),
      clearInterval: vi.fn(),
    });

    await expect(monitor.ready).resolves.toBeUndefined();
    expect(monitor.state).toMatchObject({
      phase: "unknown",
      snapshot: null,
      lastSuccessAt: null,
      refreshing: false,
      error: "connection refused",
    });
    expect(monitor.checkFreshness()).toBe(false);
    monitor.stop();
  });

  it("marks a snapshot stale only after three intervals using browser receipt time", async () => {
    let clock = 1000;
    const monitor = startMonitor({
      refreshIntervalMs: 5000,
      fetch: vi.fn().mockResolvedValue(jsonResponse(snapshot({
        observed_at: "2020-01-01T00:00:00Z",
      }))),
      now: () => clock,
      setInterval: vi.fn(() => 17),
      clearInterval: vi.fn(),
    });
    await monitor.ready;

    clock += 15000;
    expect(monitor.checkFreshness()).toBe(false);
    expect(monitor.state.phase).toBe("healthy");

    clock += 1;
    expect(monitor.checkFreshness()).toBe(true);
    expect(monitor.state.phase).toBe("stale");
    expect(monitor.state.snapshot?.observed_at).toBe("2020-01-01T00:00:00Z");
    expect(monitor.state.lastSuccessAt).toBe(1000);
    monitor.stop();
  });

  it("times out and aborts a hung request, preserves history, and recovers on a later success", async () => {
    let clock = 1000;
    let mode = "initial";
    let hungSignal: AbortSignal | null | undefined;
    const timeoutCallbacks: Array<() => void> = [];
    const timeoutDelays: number[] = [];
    const fetchMock = vi.fn().mockImplementation((_input: RequestInfo | URL, init?: RequestInit) => {
      if (mode === "hung") {
        hungSignal = init?.signal;
        return new Promise<Response>(() => {});
      }
      return Promise.resolve(jsonResponse(snapshot({
        observed_at: mode === "recovered" ? "2026-12-10T00:00:20Z" : "2026-12-10T00:00:00Z",
      })));
    });
    const monitor = startMonitor({
      refreshIntervalMs: 5000,
      fetch: fetchMock,
      now: () => clock,
      setInterval: vi.fn(() => 17),
      clearInterval: vi.fn(),
      setTimeout: (callback, delay) => {
        timeoutCallbacks.push(callback);
        timeoutDelays.push(delay);
        return timeoutCallbacks.length;
      },
      clearTimeout: vi.fn(),
    });
    await monitor.ready;

    mode = "hung";
    const pending = monitor.refresh();
    const timeout = timeoutCallbacks.at(-1);
    expect(timeoutDelays.at(-1)).toBe(5000);
    expect(hungSignal?.aborted).toBe(false);

    timeout?.();
    await expect(pending).resolves.toBeUndefined();
    expect(hungSignal?.aborted).toBe(true);
    expect(monitor.state).toMatchObject({
      phase: "unknown",
      refreshing: false,
    });
    expect(monitor.state.snapshot?.observed_at).toBe("2026-12-10T00:00:00Z");

    clock += 20000;
    expect(monitor.checkFreshness()).toBe(false);
    expect(monitor.state.phase).toBe("unknown");

    mode = "recovered";
    await monitor.refresh();
    expect(monitor.state.phase).toBe("healthy");
    expect(monitor.state.error).toBeNull();
    expect(monitor.state.snapshot?.observed_at).toBe("2026-12-10T00:00:20Z");
    expect(monitor.state.lastSuccessAt).toBe(clock);
    monitor.stop();
  });

  it.each([
    {
      label: "non-2xx response",
      response: () => jsonResponse(snapshot(), 503),
    },
    {
      label: "invalid JSON",
      response: () => new Response("{not-json", { status: 200 }),
    },
    {
      label: "invalid nested field",
      response: () => jsonResponse({
        ...snapshot(),
        configuration: { model_count: 2, model_ids: ["chat", 42] },
      }),
    },
    {
      label: "missing backend instances",
      response: () => jsonResponse({
        ...snapshot(),
        backend_instances: undefined,
      }),
    },
  ])("reports $label as an unknown first attempt", async ({ response }) => {
    const monitor = startMonitor({
      refreshIntervalMs: 5000,
      fetch: vi.fn().mockResolvedValue(response()),
      setInterval: vi.fn(() => 17),
      clearInterval: vi.fn(),
    });

    await expect(monitor.ready).resolves.toBeUndefined();
    expect(monitor.state.phase).toBe("unknown");
    expect(monitor.state.snapshot).toBeNull();
    expect(monitor.state.error).not.toBeNull();
    expect(monitor.state.refreshing).toBe(false);
    monitor.stop();
  });

  it("times out while reading a response body and releases the refresh gate", async () => {
    const response = jsonResponse(snapshot());
    vi.spyOn(response, "json").mockReturnValue(new Promise(() => {}));
    let timeout: (() => void) | undefined;
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(response)
      .mockResolvedValueOnce(jsonResponse(snapshot({ observed_at: "2026-12-10T00:00:05Z" })));
    const monitor = startMonitor({
      refreshIntervalMs: 5000,
      fetch: fetchMock,
      setInterval: vi.fn(() => 17),
      clearInterval: vi.fn(),
      setTimeout: (callback) => {
        timeout = callback;
        return 23;
      },
      clearTimeout: vi.fn(),
    });
    let settled = false;
    void monitor.ready.finally(() => {
      settled = true;
    });

    timeout?.();
    await new Promise((resolve) => setTimeout(resolve, 0));

    expect(settled).toBe(true);
    expect(monitor.state.phase).toBe("unknown");
    expect(monitor.state.refreshing).toBe(false);

    await monitor.refresh();
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(monitor.state.phase).toBe("healthy");
    expect(monitor.state.snapshot?.observed_at).toBe("2026-12-10T00:00:05Z");
    monitor.stop();
  });

  it("runs a scheduled refresh after the immediate attempt", async () => {
    let tick: (() => void | Promise<void>) | undefined;
    let scheduledDelay = 0;
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(jsonResponse(snapshot()))
      .mockResolvedValueOnce(jsonResponse(snapshot({ observed_at: "2026-12-10T00:00:05Z" })));
    const monitor = startMonitor({
      refreshIntervalMs: 5000,
      fetch: fetchMock,
      setInterval: (callback, delay) => {
        tick = callback;
        scheduledDelay = delay;
        return 17;
      },
      clearInterval: vi.fn(),
    });
    await monitor.ready;

    await tick?.();
    expect(scheduledDelay).toBe(5000);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(monitor.state.snapshot?.observed_at).toBe("2026-12-10T00:00:05Z");
    monitor.stop();
  });

  it("stop clears only the interval and does not abort the active request", async () => {
    let resolveResponse!: (response: Response) => void;
    let signal: AbortSignal | null | undefined;
    const clearInterval = vi.fn();
    const monitor = startMonitor({
      refreshIntervalMs: 5000,
      fetch: vi.fn().mockImplementation((_input: RequestInfo | URL, init?: RequestInit) => {
        signal = init?.signal;
        return new Promise<Response>((resolve) => {
          resolveResponse = resolve;
        });
      }),
      setInterval: vi.fn(() => 17),
      clearInterval,
    });

    monitor.stop();
    monitor.stop();
    expect(clearInterval).toHaveBeenCalledWith(17);
    expect(signal?.aborted).toBe(false);

    resolveResponse(jsonResponse(snapshot()));
    await monitor.ready;
    expect(monitor.state.phase).toBe("healthy");
  });
});


describe("backend instance metrics validation", () => {
  it("accepts older snapshots without metrics and current empty samples", async () => {
    const old = snapshot().backend_instances[0];
    const current = {
      ...old,
      metrics: {
        running: 0,
        succeeded: 0,
        failed: 0,
        canceled: 0,
        timeouts: 0,
        unavailable: 0,
        average_us: null,
        last_us: null,
        updated_at: null,
        stale: false,
      },
    };
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(jsonResponse(snapshot({ backend_instances: [old] })))
      .mockResolvedValueOnce(jsonResponse(snapshot({ backend_instances: [current] })));
    const monitor = startMonitor({
      refreshIntervalMs: 5000,
      fetch: fetchMock,
      setInterval: vi.fn(() => 17),
      clearInterval: vi.fn(),
    });

    await monitor.ready;
    expect(monitor.state.snapshot?.backend_instances[0]?.metrics).toBeUndefined();
    await monitor.refresh();
    expect(monitor.state.phase).toBe("healthy");
    expect(monitor.state.snapshot?.backend_instances[0]?.metrics?.average_us).toBeNull();
    monitor.stop();
  });

  it.each([
    ["negative counter", { running: -1 }],
    ["non-boolean stale flag", { stale: "false" }],
    ["invalid update time", { updated_at: "yesterday" }],
    ["invalid nullable duration", { average_us: "0" }],
  ])("rejects %s", async (_label, override) => {
    const instance = snapshot().backend_instances[0];
    const metrics = {
      running: 0,
      succeeded: 0,
      failed: 0,
      canceled: 0,
      timeouts: 0,
      unavailable: 0,
      average_us: 0,
      last_us: 0,
      updated_at: "2026-12-21T04:00:00Z",
      stale: false,
      ...override,
    };
    const monitor = startMonitor({
      refreshIntervalMs: 5000,
      fetch: vi.fn().mockResolvedValue(jsonResponse({
        ...snapshot(),
        backend_instances: [{ ...instance, metrics }],
      })),
      setInterval: vi.fn(() => 17),
      clearInterval: vi.fn(),
    });

    await monitor.ready;
    expect(monitor.state.phase).toBe("unknown");
    expect(monitor.state.snapshot).toBeNull();
    monitor.stop();
  });
});
