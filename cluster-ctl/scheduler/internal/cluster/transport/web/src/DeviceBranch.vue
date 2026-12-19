<script setup lang="ts">
import { computed } from "vue";
import Icon from "./Icon.vue";
import type { Device, Service, MonitorStatus } from "./types";

const props = defineProps<{
  device: Device;
  devices: Device[];
  snapshot: MonitorStatus;
  selected?: string;
  ready: boolean;
}>();
defineEmits<{ select: [id: string]; chat: [service: Service]; manage: [id:string] }>();
const children = computed(() => props.devices.filter(d => d.parent === props.device.id));
const stream = computed(() => props.snapshot.streams?.[props.device.id]);
const services = computed(() => props.device.services.map(service => ({
  service, node: props.snapshot.backend_instances.find(n => n.instance_id === service.instance),
})));
</script>

<template>
  <li class="branch">
    <div v-if="device.parent" class="wire"><span>{{ device.link || "网络连接" }}</span></div>
    <article class="device" tabindex="0" :aria-label="device.label"
      :class="{ chosen: services.some(s => s.service.instance === selected) }">
      <div class="identity">
        <Icon :name="device.kind"/>
        <div><h3>{{ device.label }}</h3><small>{{ device.id }} · {{ services.length }} 个推理服务</small></div>
      </div>
      <button v-if="device.id.startsWith('manager-') && device.tags.includes('manager')" @click="$emit('manage', device.id.slice(8))">节点管理</button>
      <div class="metadata">
        <span v-for="tag in device.tags" :key="tag">{{ tag }}</span>
        <span>{{ !device.stream_configured ? "推流状态未接入" : stream == null ? "推流状态未知" : stream ? "正在推流" : "未推流" }}</span>
      </div>
      <div v-for="{ service, node } in services" :key="service.instance" class="endpoint">
        <button class="pick" :aria-pressed="service.instance === selected" @click="$emit('select', service.instance)">
          <b>{{ service.instance }}</b>
          <span class="pill" :class="{danger: !node?.available}">{{ node?.available ? "可用" : "不可用" }}</span>
        </button>
        <small>{{ service.auto ? (node?.available ? "llama.cpp" : "等待 llama.cpp 识别") : "手动映射" }}
          · 并发 {{ node?.jobs.length ?? 0 }}/{{ node?.capacity ?? "—" }}</small>
        <div v-if="service.models.length" class="row">
          <code>{{ service.models.join(" · ") }}</code>
          <button class="talk" :disabled="!ready || !node?.available" @click="$emit('chat', service)">
            <Icon name="chat"/>对话
          </button>
        </div>
      </div>
    </article>
    <ul v-if="children.length" class="children">
      <DeviceBranch v-for="child in children" :key="child.id" :device="child" :devices="devices"
        :snapshot="snapshot" :ready="ready" :selected="selected"
        @select="$emit('select', $event)" @chat="$emit('chat', $event)"/>
    </ul>
  </li>
</template>
