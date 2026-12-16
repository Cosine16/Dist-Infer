<script setup lang="ts">
import { computed } from "vue";
import type { MonitorBackendInstance, MonitorStatus } from "./types";
import Icon from "./Icon.vue";
import { clock, diagnosis, elapsed } from "./display";

const props = defineProps<{ node: MonitorBackendInstance; snapshot: MonitorStatus }>();
const last = computed(() => props.node.probes.at(-1));
</script>

<template>
  <section class="box detail">
    <div class="row title">
      <h3>{{ node.instance_id }}</h3>
      <span class="pill" :class="{ danger: !node.available }">{{ node.available ? "可用" : "不可用" }}</span>
    </div>
    <div class="row">
      <strong><Icon name="pulse"/> 心跳检查</strong>
      <small>探测周期 {{ snapshot.probe_interval_ms / 1000 }} 秒</small>
    </div>
    <div class="beats" aria-label="最近 24 次心跳，从左到右由旧到新">
      <i v-for="i in 24 - node.probes.length" :key="'blank'+i"></i>
      <i v-for="(p,i) in node.probes" :key="i" :class="p.ok ? 'pass' : 'fail'"
        :title="clock(p.at) + (p.ok ? ' 成功' : ' 失败')"></i>
    </div>
    <div class="row">
      <small>{{ last ? '最近 ' + clock(last.at) + (last.ok ? ' 成功' : ' 失败') : '等待首次心跳' }}
        {{ node.probing ? ' · 检查中' : '' }}</small>
      <small>{{ node.probes.filter(p => p.ok).length }} / {{ node.probes.length }} 成功</small>
    </div>
    <p v-if="!node.available" class="warning">{{ diagnosis(node) }}</p>
    <div class="row load">
      <strong>推理作业</strong><small>并发占用 {{ node.jobs.length }} / {{ node.capacity }}</small>
    </div>
    <progress :max="node.capacity" :value="node.jobs.length" aria-label="并发占用"></progress>
    <div class="running">
      <div class="row" v-for="job in node.jobs" :key="job.id">
        <strong>{{ job.model }}</strong><code>{{ job.id }}</code>
        <small>{{ elapsed(job.started, snapshot.observed_at) }}</small>
      </div>
      <p v-if="!node.jobs.length" class="empty-state">当前节点无执行中作业</p>
    </div>
  </section>
</template>
