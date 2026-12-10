<script setup lang="ts">
import { computed, onUnmounted } from "vue";

import { startMonitor } from "./monitor";
import "./style.css";

const props = withDefaults(defineProps<{
  refreshIntervalMs?: number;
}>(), {
  refreshIntervalMs: 5000,
});

const monitor = startMonitor({ refreshIntervalMs: props.refreshIntervalMs });
const state = monitor.state;
const snapshot = computed(() => state.snapshot);

const badgeText = computed(() => {
  switch (state.phase) {
    case "healthy": return "正常";
    case "unhealthy": return "未就绪";
    case "stale": return "状态过期";
    case "unknown": return "监视中断 / 未知";
    default: return "正在加载";
  }
});

const notice = computed(() => {
  if (state.phase === "unknown") {
    return snapshot.value
      ? "监视中断，当前展示最后一次成功快照"
      : "监视中断，尚未获得状态快照";
  }
  if (state.phase === "stale") return "状态过期，当前展示最后一次成功快照";
  return "";
});

const availableBackends = computed(() =>
  snapshot.value?.backend_instances.filter((backend) => backend.available).length ?? 0
);
const lastSuccessText = computed(() => {
  if (state.lastSuccessAt === null) return "尚无成功快照";
  return new Date(state.lastSuccessAt).toLocaleString("zh-CN", { hour12: false });
});

onUnmounted(monitor.stop);
</script>

<template>
  <main class="monitor-shell" :data-phase="state.phase">
    <header class="hero">
      <div>
        <p class="eyebrow">调度运行状态</p>
        <h1>服务调度监视器</h1>
        <p class="instance">调度器实例：{{ snapshot?.instance_id ?? "未知" }}</p>
      </div>
      <div class="hero-actions">
        <span class="status-badge" :class="`is-${state.phase}`" role="status" aria-live="polite">
          {{ badgeText }}
        </span>
        <button
          class="refresh-button"
          type="button"
          :disabled="state.refreshing"
          :aria-busy="state.refreshing"
          @click="monitor.refresh"
        >
          立即刷新
        </button>
      </div>
    </header>

    <section v-if="notice" class="notice" role="alert">
      <strong>{{ state.phase === "stale" ? "状态过期" : "监视中断" }}</strong>
      <span>{{ notice }}</span>
    </section>

    <section class="summary-grid" aria-label="调度器摘要">
      <article class="summary-card">
        <h2>进程存活</h2>
        <p>{{ snapshot ? (snapshot.alive ? "存活" : "未存活") : "未知" }}</p>
      </article>
      <article class="summary-card">
        <h2>请求接入</h2>
        <p>{{ snapshot ? (snapshot.ready ? "接受请求" : "暂停接入") : "未知" }}</p>
      </article>
      <article class="summary-card">
        <h2>公开模型数</h2>
        <p>{{ snapshot ? `${snapshot.configuration.model_count} 个` : "未知" }}</p>
      </article>
      <article class="summary-card">
        <h2>可用后端</h2>
        <p>{{ snapshot ? `${availableBackends} / ${snapshot.backend_instances.length}` : "未知" }}</p>
      </article>
    </section>

    <p v-if="snapshot && (state.phase === 'stale' || state.phase === 'unknown')" class="history-label">
      以下内容为最后一次成功快照，并非当前实时状态
    </p>

    <div class="detail-grid">
      <section class="panel" aria-labelledby="models-heading">
        <div class="panel-heading">
          <h2 id="models-heading">公开模型</h2>
          <span>{{ snapshot?.configuration.model_count ?? 0 }} 个</span>
        </div>
        <ul v-if="snapshot && snapshot.configuration.model_ids.length" class="item-list" aria-label="公开模型列表">
          <li v-for="model in snapshot.configuration.model_ids" :key="model">
            <span class="model-icon" aria-hidden="true">模</span>
            <span>{{ model }}</span>
          </li>
        </ul>
        <p v-else class="empty-state">{{ snapshot ? "暂无公开模型" : "尚无状态快照" }}</p>
      </section>

      <section class="panel" aria-labelledby="backends-heading">
        <div class="panel-heading">
          <h2 id="backends-heading">后端实例</h2>
          <span>后端可用性不影响调度器整体状态</span>
        </div>
        <ul v-if="snapshot && snapshot.backend_instances.length" class="item-list" aria-label="后端实例列表">
          <li v-for="(backend, index) in snapshot.backend_instances" :key="`${backend.instance_id}-${index}`">
            <span class="backend-id">{{ backend.instance_id }}</span>
            <span class="availability" :class="backend.available ? 'is-available' : 'is-unavailable'">
              {{ backend.available ? "可用" : "不可用" }}
            </span>
          </li>
        </ul>
        <p v-else class="empty-state">{{ snapshot ? "暂无后端实例" : "尚无状态快照" }}</p>
      </section>
    </div>

    <footer class="footer">
      <p>服务端观测时间：{{ snapshot?.observed_at ?? "未知" }}</p>
      <p>浏览器最后成功接收：{{ lastSuccessText }}</p>
      <p>每 {{ props.refreshIntervalMs }} 毫秒自动刷新；过期判断使用浏览器本地接收时间。</p>
    </footer>
  </main>
</template>
