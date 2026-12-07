async function fetchStatus({ signal }) {
  const response = await fetch("/api/v1/monitor/status", {
    headers: { Accept: "application/json" },
    cache: "no-store",
    signal,
  });
  if (!response.ok) throw new Error(`HTTP ${response.status}`);
  return response.json();
}

/**
 * Starts the embedded single-instance monitor.
 *
 * The root supplies data-refresh-interval-ms and descendants with data-field values
 * state, instance, alive, ready, observed-at, models, notice, and last-success.
 * Options are deterministic test seams; production uses fetch, browser timers, and Date.now.
 *
 * @param {object} root Monitor root element.
 * @param {object} [options] Injected behavior boundaries.
 * @param {(args:{signal:AbortSignal})=>Promise<object>} [options.fetchSnapshot]
 * @param {()=>number} [options.now]
 * @param {Function} [options.schedule]
 * @param {Function} [options.unschedule]
 * @param {Function} [options.scheduleTimeout]
 * @param {Function} [options.unscheduleTimeout]
 * @returns {{ready:Promise<void>, refresh:()=>Promise<void>, checkFreshness:()=>boolean, stop:()=>void}}
 * The ready Promise settles after the first attempt, including failure; it is not the
 * snapshot's service-ready flag. stop cancels only the interval, not an active request.
 */
export function startMonitor(root, options = {}) {
  const fetchSnapshot = options.fetchSnapshot ?? fetchStatus;
  const schedule = options.schedule ?? globalThis.setInterval;
  const unschedule = options.unschedule ?? globalThis.clearInterval;
  const scheduleTimeout = options.scheduleTimeout ?? globalThis.setTimeout;
  const unscheduleTimeout = options.unscheduleTimeout ?? globalThis.clearTimeout;
  const now = options.now ?? Date.now;
  const refreshIntervalMs = Number(root.dataset.refreshIntervalMs);
  const staleAfterMs = refreshIntervalMs * 3;
  let lastSnapshot;
  let lastSuccessAt;
  let monitoringFailed = false;
  let inFlight;

  function field(name) {
    return root.querySelector(`[data-field="${name}"]`);
  }

  // Presentation states: healthy means the latest fetch succeeded with both
  // alive and ready; unhealthy means it succeeded with either one false. Stale
  // means the last success is over three intervals old and no later attempt has
  // failed. Unknown means the latest attempt failed or timed out; it outranks stale.
  function renderSnapshot(snapshot) {
    const healthy = snapshot.alive && snapshot.ready;
    root.dataset.state = healthy ? "healthy" : "unhealthy";
    field("state").textContent = healthy ? "正常" : "未就绪";
    field("instance").textContent = snapshot.instance_id;
    field("alive").textContent = snapshot.alive ? "存活" : "未存活";
    field("ready").textContent = snapshot.ready ? "就绪" : "未就绪";
    field("observed-at").textContent = snapshot.observed_at;
    field("models").textContent = `${snapshot.configuration.model_count} 个（${snapshot.configuration.model_ids.join("、")}）`;
  }

  function renderSuccess(snapshot) {
    monitoringFailed = false;
    lastSnapshot = snapshot;
    // Browser receipt time drives freshness. The server's observed_at remains
    // display data, so board and browser wall-clock offsets cannot trigger stale.
    lastSuccessAt = now();
    root.dataset.lastKnown = "false";
    field("notice").hidden = true;
    field("notice").textContent = "";
    renderSnapshot(snapshot);
    field("last-success").textContent = `最后一次成功：${snapshot.observed_at}`;
  }

  function renderFailure() {
    monitoringFailed = true;
    root.dataset.state = "unknown";
    root.dataset.lastKnown = String(Boolean(lastSnapshot));
    field("state").textContent = "监视中断 / 未知";
    field("notice").hidden = false;
    field("notice").textContent = lastSnapshot
      ? "监视中断，当前展示最后一次成功快照"
      : "监视中断，尚未获得状态快照";
  }

  function refresh() {
    // Concurrent callers share one attempt. The race bounds a hung attempt and
    // aborts fetch; finally releases the gate even if an injected fetch ignores abort.
    if (inFlight) return inFlight;
    const controller = new AbortController();
    let timeout;
    const timeoutFailure = new Promise((_, reject) => {
      timeout = scheduleTimeout(() => {
        controller.abort();
        reject(new Error("snapshot request timed out"));
      }, refreshIntervalMs);
    });
    inFlight = Promise.race([
      Promise.resolve().then(() => fetchSnapshot({ signal: controller.signal })),
      timeoutFailure,
    ])
      .then(renderSuccess)
      .catch(renderFailure)
      .finally(() => {
        unscheduleTimeout(timeout);
        inFlight = undefined;
      });
    return inFlight;
  }

  function checkFreshness() {
    // A failed or timed-out request remains unknown until recovery; its age must
    // not overwrite the more actionable monitoring-interruption state with stale.
    if (monitoringFailed || !lastSnapshot || now() - lastSuccessAt <= staleAfterMs) return false;
    root.dataset.state = "stale";
    field("state").textContent = "状态过期";
    return true;
  }

  async function tick() {
    checkFreshness();
    await refresh();
  }

  const ready = refresh();
  const timer = schedule(tick, refreshIntervalMs);
  return { ready, refresh, checkFreshness, stop() { unschedule(timer); } };
}

if (typeof document !== "undefined") {
  const root = document.querySelector("[data-monitor]");
  if (root) startMonitor(root);
}
