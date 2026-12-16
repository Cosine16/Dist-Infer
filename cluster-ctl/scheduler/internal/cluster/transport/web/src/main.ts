import { createApp } from "vue";

import App from "./App.vue";

const root = document.getElementById("app");
if (!root) throw new Error("monitor root element is missing");

const refreshIntervalMs = Number(root.dataset.refreshIntervalMs);
if (!Number.isSafeInteger(refreshIntervalMs) || refreshIntervalMs <= 0) {
  throw new Error("data-refresh-interval-ms must be a positive integer");
}

createApp(App, { refreshIntervalMs }).mount(root);
