<script setup lang="ts">
import type { InstanceMetrics } from "./types";

defineProps<{ metrics?: InstanceMetrics }>();

function duration(value: number | null | undefined) {
  return value == null ? "—" : `${value} µs`;
}
</script>

<template>
  <section class="service-metrics" aria-label="Scheduler 执行指标">
    <div class="row">
      <strong>Scheduler 执行指标</strong>
      <small>独立于节点心跳</small>
    </div>
    <small v-if="!metrics">旧版 Scheduler 快照未提供指标</small>
    <small v-else-if="metrics.updated_at == null">暂无已完成执行</small>
    <small v-else-if="metrics.stale">旧样本：至少 60 秒未完成执行，不代表健康状态</small>
    <small v-else>最近 60 秒内有执行完成，不代表健康状态</small>
    <dl>
      <div><dt>执行中</dt><dd>{{ metrics?.running ?? "—" }}</dd></div>
      <div><dt>成功</dt><dd>{{ metrics?.succeeded ?? "—" }}</dd></div>
      <div><dt>失败</dt><dd>{{ metrics?.failed ?? "—" }}</dd></div>
      <div><dt>已取消</dt><dd>{{ metrics?.canceled ?? "—" }}</dd></div>
      <div><dt>其中超时</dt><dd>{{ metrics?.timeouts ?? "—" }}</dd></div>
      <div><dt>其中不可用</dt><dd>{{ metrics?.unavailable ?? "—" }}</dd></div>
      <div><dt>平均耗时</dt><dd>{{ duration(metrics?.average_us) }}</dd></div>
      <div><dt>最近耗时</dt><dd>{{ duration(metrics?.last_us) }}</dd></div>
      <div>
        <dt>更新时间</dt>
        <dd>
          <time v-if="metrics?.updated_at" :datetime="metrics.updated_at">
            {{ new Date(metrics.updated_at).toLocaleString("zh-CN", {hour12: false}) }}
          </time>
          <template v-else>—</template>
        </dd>
      </div>
    </dl>
  </section>
</template>
