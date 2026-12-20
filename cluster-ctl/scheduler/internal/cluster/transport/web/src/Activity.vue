<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { Job, MonitorBackendInstance, MonitorStatus } from "./types";
import { clock, diagnosis, elapsed, events } from "./display";

import Requests from "./Requests.vue";

const props = defineProps<{
  stale: boolean;
  refreshIntervalMs: number;
  snapshot: MonitorStatus;
  jobs: (Job & { instance: string })[];
  failed: MonitorBackendInstance[];
}>();
const tabs = ["状态日志", "推理作业", "异常处理", "请求追踪"];
const tab = ref(tabs[0]);
const filter = ref("");
const selected = ref("");
function openTrace(id: string) {
  selected.value = id;
  tab.value = "请求追踪";
}
watch(() => props.snapshot, snapshot => {
  if (!snapshot.backend_instances.some(n => n.instance_id === filter.value)) filter.value = "";
});
const matches = (row: { instance: string }) => !filter.value || row.instance === filter.value;
const logs = computed(() => props.snapshot.events.filter(matches).reverse());
const jobs = computed(() => props.jobs.filter(matches));
const failed = computed(() => props.failed.filter(n => matches({ instance: n.instance_id })));
const errors = computed(() => logs.value.filter(e => !["completed", "available"].includes(e.kind)));
const rows = computed(() => tab.value === "异常处理" ? errors.value : logs.value);
</script>

<template>
  <section class="box activity">
    <div class="row tools">
      <nav aria-label="集群活动">
        <button v-for="t in tabs" :key="t" :aria-pressed="tab === t" @click="t === '请求追踪' ? openTrace('') : tab = t">{{ t }}</button>
      </nav>
      <select v-if="tab !== '请求追踪'" v-model="filter" aria-label="筛选节点">
        <option value="">全部节点</option>
        <option v-for="n in snapshot.backend_instances" :key="n.instance_id">{{ n.instance_id }}</option>
      </select>
    </div>
    <template v-if="tab === '异常处理'">
      <p v-for="n in failed" :key="n.instance_id" class="warning"><strong>{{ n.instance_id }} · </strong>{{ diagnosis(n) }}</p>
      <p v-if="!failed.length">所选范围内无不可用节点</p>
      <small>历史异常可能已恢复。排队失败请核对可用节点和并发占用，推理失败可按请求 ID 查找调度器日志。</small>
    </template>
    <Requests v-if="tab === '请求追踪'" :snapshot="snapshot" :stale="stale" :initial-id="selected" :refresh-interval-ms="refreshIntervalMs" />
    <div v-else class="table">
      <table v-if="tab === '推理作业'">
        <thead><tr><th>开始时间</th><th>节点</th><th>公开模型</th><th>请求 ID</th><th>执行时长</th></tr></thead>
        <tbody>
          <tr v-for="job in jobs" :key="job.id">
            <td>{{ clock(job.started) }}</td><td>{{ job.instance }}</td><td>{{ job.model }}</td>
            <td><button class="trace-link" @click="openTrace(job.id)">{{ job.id }}</button></td><td>{{ elapsed(job.started, snapshot.observed_at) }}</td>
          </tr>
          <tr v-if="!jobs.length"><td colspan="5" class="empty-state">暂无执行中作业</td></tr>
        </tbody>
      </table>
      <table v-else>
        <thead><tr><th>事件时间</th><th>节点</th><th>事件</th><th>公开模型</th><th>请求 ID</th></tr></thead>
        <tbody>
          <tr v-for="(e,i) in rows" :key="i">
            <td :title="e.at">{{ clock(e.at) }}</td><td>{{ e.instance || "未分配" }}</td>
            <td><span class="pill" :class="{ danger: errors.includes(e) }">{{ events.get(e.kind) ?? e.kind }}</span></td>
            <td>{{ e.model || "—" }}</td><td><button v-if="e.id" class="trace-link" @click="openTrace(e.id)">{{ e.id }}</button><span v-else>—</span></td>
          </tr>
          <tr v-if="!rows.length"><td colspan="5" class="empty-state">暂无相关事件</td></tr>
        </tbody>
      </table>
    </div>
  </section>
</template>
