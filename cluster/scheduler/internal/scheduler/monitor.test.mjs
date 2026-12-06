import test from "node:test";
import assert from "node:assert/strict";

import { startMonitor } from "./monitor.mjs";

function fakeRoot(refreshIntervalMs = 5000) {
  const fields = new Map();
  return {
    dataset: { refreshIntervalMs: String(refreshIntervalMs), state: "" },
    querySelector(selector) {
      const name = /^\[data-field="(.+)"\]$/.exec(selector)?.[1];
      if (!name) throw new Error(`unexpected selector: ${selector}`);
      if (!fields.has(name)) fields.set(name, { textContent: "", hidden: false });
      return fields.get(name);
    },
    field(name) {
      if (!fields.has(name)) throw new Error(`field was not rendered: ${name}`);
      return fields.get(name);
    },
  };
}

function snapshot(observedAt) {
  return {
    instance_id: "edge-scheduler-a",
    alive: true,
    ready: true,
    observed_at: observedAt,
    refresh_interval_ms: 5000,
    configuration: { model_count: 1, model_ids: ["cluster-alias"] },
  };
}

test("successful snapshots render and refresh automatically", async () => {
  const root = fakeRoot();
  const snapshots = [snapshot("2026-12-07T00:00:00Z"), snapshot("2026-12-07T00:00:05Z")];
  let clock = 1000;
  let timerCallback;
  let scheduledInterval;
  const monitor = startMonitor(root, {
    fetchSnapshot: async () => snapshots.shift(),
    now: () => clock,
    schedule(callback, interval) {
      timerCallback = callback;
      scheduledInterval = interval;
      return 17;
    },
    unschedule: () => {},
  });
  await monitor.ready;

  assert.equal(root.field("state").textContent, "正常");
  assert.equal(root.field("instance").textContent, "edge-scheduler-a");
  assert.equal(root.field("alive").textContent, "存活");
  assert.equal(root.field("ready").textContent, "就绪");
  assert.equal(root.field("observed-at").textContent, "2026-12-07T00:00:00Z");
  assert.equal(root.field("models").textContent, "1 个（cluster-alias）");
  assert.equal(scheduledInterval, 5000);

  clock += 5000;
  await timerCallback();
  assert.equal(root.field("observed-at").textContent, "2026-12-07T00:00:05Z");
  assert.equal(root.dataset.state, "healthy");
});

test("an old last-successful snapshot becomes stale without losing its values", async () => {
  const root = fakeRoot();
  let clock = 1000;
  const monitor = startMonitor(root, {
    fetchSnapshot: async () => snapshot("2026-12-07T00:00:00Z"),
    now: () => clock,
    schedule: () => 17,
    unschedule: () => {},
  });
  await monitor.ready;

  clock += 15001;
  monitor.checkFreshness();

  assert.equal(root.dataset.state, "stale");
  assert.equal(root.field("state").textContent, "状态过期");
  assert.equal(root.field("instance").textContent, "edge-scheduler-a");
  assert.equal(root.field("observed-at").textContent, "2026-12-07T00:00:00Z");
  assert.equal(root.field("last-success").textContent, "最后一次成功：2026-12-07T00:00:00Z");
});

test("a failed refresh reports unknown monitoring state and preserves the last successful snapshot", async () => {
  const root = fakeRoot();
  let available = true;
  const monitor = startMonitor(root, {
    fetchSnapshot: async () => {
      if (!available) throw new Error("connection refused");
      return snapshot("2026-12-07T00:00:00Z");
    },
    schedule: () => 17,
    unschedule: () => {},
  });
  await monitor.ready;

  available = false;
  await monitor.refresh();

  assert.equal(root.dataset.state, "unknown");
  assert.equal(root.dataset.lastKnown, "true");
  assert.equal(root.field("state").textContent, "监视中断 / 未知");
  assert.equal(root.field("notice").textContent, "监视中断，当前展示最后一次成功快照");
  assert.equal(root.field("instance").textContent, "edge-scheduler-a");
  assert.equal(root.field("observed-at").textContent, "2026-12-07T00:00:00Z");
  assert.equal(root.field("last-success").textContent, "最后一次成功：2026-12-07T00:00:00Z");
});

test("a failed automatic refresh keeps the monitoring interruption visible after the stale deadline", async () => {
  const root = fakeRoot();
  let clock = 1000;
  let available = true;
  let timerCallback;
  const monitor = startMonitor(root, {
    fetchSnapshot: async () => {
      if (!available) throw new Error("network unavailable");
      return snapshot("2026-12-07T00:00:00Z");
    },
    now: () => clock,
    schedule(callback) {
      timerCallback = callback;
      return 17;
    },
    unschedule: () => {},
  });
  await monitor.ready;

  available = false;
  clock += 15001;
  await timerCallback();

  assert.equal(root.dataset.state, "unknown");
  assert.equal(root.field("state").textContent, "监视中断 / 未知");
  assert.equal(root.field("notice").textContent, "监视中断，当前展示最后一次成功快照");
  assert.equal(root.field("observed-at").textContent, "2026-12-07T00:00:00Z");
});

test("a hung request times out, aborts, and remains an interruption instead of becoming stale", async () => {
  const root = fakeRoot();
  let clock = 1000;
  let first = true;
  let recovered = false;
  let requestSignal;
  let timeoutCallback;
  let timeoutDelay;
  const monitor = startMonitor(root, {
    fetchSnapshot: async ({ signal } = {}) => {
      if (first) {
        first = false;
        return snapshot("2026-12-07T00:00:00Z");
      }
      if (recovered) return snapshot("2026-12-07T00:00:25Z");
      requestSignal = signal;
      return new Promise(() => {});
    },
    now: () => clock,
    schedule: () => 17,
    unschedule: () => {},
    scheduleTimeout(callback, delay) {
      timeoutCallback = callback;
      timeoutDelay = delay;
      return 23;
    },
    unscheduleTimeout: () => {},
  });
  await monitor.ready;

  const pending = monitor.refresh();
  await Promise.resolve();
  assert.equal(timeoutDelay, 5000);
  assert.equal(requestSignal.aborted, false);
  timeoutCallback();
  await pending;

  assert.equal(requestSignal.aborted, true);
  assert.equal(root.dataset.state, "unknown");
  assert.equal(root.field("state").textContent, "监视中断 / 未知");
  assert.equal(root.field("observed-at").textContent, "2026-12-07T00:00:00Z");

  clock += 20000;
  monitor.checkFreshness();
  assert.equal(root.dataset.state, "unknown");
  assert.equal(root.field("state").textContent, "监视中断 / 未知");

  recovered = true;
  await monitor.refresh();
  assert.equal(root.dataset.state, "healthy");
  assert.equal(root.field("observed-at").textContent, "2026-12-07T00:00:25Z");
});
