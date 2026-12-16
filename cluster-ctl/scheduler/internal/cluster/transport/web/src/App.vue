<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import { startMonitor } from "./monitor";
import NodePanel from "./NodePanel.vue";
import Activity from "./Activity.vue";
import Icon from "./Icon.vue";
import "./style.css";

const props = withDefaults(defineProps<{ refreshIntervalMs?: number }>(), { refreshIntervalMs: 5000 });
const monitor = startMonitor({ refreshIntervalMs: props.refreshIntervalMs });
const state = monitor.state;
const snapshot = computed(() => state.snapshot);
const phases = {
  healthy: "正常", unhealthy: "未就绪", stale: "状态过期",
  unknown: "监视中断 / 未知", loading: "正在加载",
};
const nodes = computed(() => snapshot.value?.backend_instances ?? []);
const failed = computed(() => nodes.value.filter(n => !n.available));
const jobs = computed(() => nodes.value.flatMap(n =>
  n.jobs.map(job => ({ ...job, instance: n.instance_id }))));
const waiting = computed(() => Object.values(snapshot.value?.waiting ?? {}).reduce((a, b) => a + b, 0));
const selected = ref("");
const active = computed(() => nodes.value.find(n => n.instance_id === selected.value) ?? nodes.value[0]);
const lastSuccess = computed(() => state.lastSuccessAt === null ? "尚无成功快照"
  : new Date(state.lastSuccessAt).toLocaleString("zh-CN", { hour12: false }));
onUnmounted(monitor.stop);
</script>

<template>
  <main :data-phase="state.phase">
    <header>
      <div class="wrap bar">
        <Icon name="logo" />
        <b>Dist Infer</b>
        <h1>服务调度监视器</h1>
        <span class="badge" role="status">{{ phases[state.phase] }}</span>
      </div>
    </header>
    <div class="wrap">
      <div class="row heading">
        <h2>集群概览</h2>
        <small class="auto">每 {{ refreshIntervalMs }} 毫秒自动刷新</small>
        <button class="primary" :disabled="state.refreshing" :aria-busy="state.refreshing" @click="monitor.refresh">
          <Icon name="refresh" />立即刷新
        </button>
      </div>
      <div v-if="state.phase === 'unknown' || state.phase === 'stale'" class="warning" role="alert">
        {{ state.phase === "unknown" ? "监视中断" : "状态过期" }}，{{ snapshot ? "当前展示最后一次成功快照" : "尚未获得状态快照" }}
        <strong v-if="snapshot"> · 以下内容为最后一次成功快照，并非当前实时状态</strong>
      </div>
      <template v-if="snapshot">
        <section class="metrics box" aria-label="调度器摘要">
          <div><Icon name="server"/><span>可用后端</span><b>{{ nodes.length - failed.length }} / {{ nodes.length }}</b></div>
          <div><Icon name="play"/><span>执行中作业</span><b>{{ jobs.length }}</b></div>
          <div><Icon name="queue"/><span>排队请求</span><b>{{ waiting }}</b></div>
          <div :class="{ danger: failed.length }"><Icon name="alert"/><span>不可用节点</span><b>{{ failed.length }}</b></div>
        </section>
        <div class="grid">
          <section class="box tree">
            <div class="row title"><h3>集群节点</h3><small>执行中 / 并发上限</small></div>
            <div class="root row">
              <Icon name="logo"/>
              <div><strong>{{ snapshot.instance_id }}</strong>
                <small>调度器 · {{ snapshot.alive ? "存活" : "未存活" }} · {{ snapshot.ready ? "接受请求" : "暂停接入" }}</small>
              </div>
            </div>
            <ul v-if="nodes.length" aria-label="后端实例列表">
              <li v-for="n in nodes" :key="n.instance_id">
                <button :aria-pressed="n === active" @click="selected = n.instance_id">
                  <Icon name="server"/>
                  <strong>{{ n.instance_id }}</strong>
                  <span class="pill" :class="{ danger: !n.available }">{{ n.available ? "可用" : "不可用" }}</span>
                  <code>{{ n.jobs.length }} / {{ n.capacity }}</code>
                </button>
              </li>
            </ul>
            <p v-else class="empty-state">暂无后端实例</p>
          </section>
          <NodePanel v-if="active" :node="active" :snapshot="snapshot"/>
        </div>
        <Activity :snapshot="snapshot" :jobs="jobs" :failed="failed"/>
        <section class="box models">
          <strong>公开模型数 · {{ snapshot.configuration.model_count }} 个</strong>
          <ul aria-label="公开模型列表">
            <li v-for="id in snapshot.configuration.model_ids" :key="id">
              <span>{{ id }}</span><small>排队 {{ snapshot.waiting[id] ?? 0 }}</small>
            </li>
          </ul>
        </section>
      </template>
      <div v-else class="grid">
        <section v-for="title in ['集群节点', '推理作业']" :key="title" class="box">
          <h3>{{ title }}</h3><p class="empty-state">{{ state.refreshing ? '正在加载' : '尚无状态快照' }}</p>
        </section>
      </div>
      <footer class="row">
        <span>服务端观测时间：{{ snapshot?.observed_at ?? "未知" }}</span>
        <span>浏览器最后成功接收：{{ lastSuccess }}</span>
      </footer>
    </div>
  </main>
</template>
