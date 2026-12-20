<script setup lang="ts">
import { onUnmounted, ref, watch } from "vue";
import { count, isRecord } from "./monitor";
import type { MonitorStatus } from "./types";

const props = defineProps<{ snapshot: MonitorStatus; queued: number; executing: number }>();
defineEmits<{ close: [] }>();

interface Held {
  id: string;
  model: string;
  wait_ms: number;
  remaining_ms: number;
  steps: { stage: string; elapsed_us: number }[];
}
interface View {
  enabled: boolean;
  session: string;
  revision: number;
  capacity: number;
  timeout_ms: number;
  rule: string;
  waiting: Held[];
}
const stages = ["received", "validation", "debug_hit"];
const titles = ["接收", "校验", "命中规则"];
function valid(v: unknown): v is View {
  return isRecord(v) && typeof v.session === "string" && v.session === props.snapshot.session &&
    typeof v.enabled === "boolean" && typeof v.rule === "string" && count(v.revision) && Number(v.revision) >= 1 &&
    count(v.timeout_ms) && Number(v.timeout_ms) >= 1 && Number(v.timeout_ms) <= 300000 &&
    count(v.capacity) && Number(v.capacity) >= 1 && Number(v.capacity) <= 64 &&
    Array.isArray(v.waiting) && v.waiting.length <= Number(v.capacity) && v.waiting.every(row =>
      isRecord(row) && typeof row.id === "string" && /^req-[0-9a-f]{16}$/.test(row.id) &&
      typeof row.model === "string" && count(row.wait_ms) && count(row.remaining_ms) &&
      Array.isArray(row.steps) && row.steps.length === 3 && row.steps.every((s, i) =>
        isRecord(s) && s.stage === stages[i] && count(s.elapsed_us)));
}

const token = ref("");
const view = ref<View>();
const model = ref("");
const message = ref("");
const error = ref("");
const busy = ref(false);
const age = ref(0);
let received = 0;
let active: AbortController | undefined;
watch(() => props.snapshot.configuration.model_ids, ids => {
  if (!ids.includes(model.value)) model.value = ids[0] ?? "";
}, { immediate: true });

const feedback = {
  enable: "调试已开启", disable: "调试已关闭，已取消等待", arm: "已设置一次性规则",
  disarm: "已撤销规则", release: "已放行，进入正常调度", cancel: "已取消，未派发",
};
async function request(action?: keyof typeof feedback, id?: string) {
  if (location.protocol !== "https:" && !["localhost", "127.0.0.1", "[::1]"].includes(location.hostname)) {
    error.value = "请从本机或 HTTPS 页面连接调试，未发送凭据";
    return;
  }
  if (busy.value || !token.value || (action && !view.value)) return;
  if (!action && active) return;
  active?.abort();
  const controller = new AbortController();
  active = controller;
  busy.value = !!action || !view.value;
  // A timed-out command may already have taken effect. Recover by polling,
  // never by replaying the mutation, even if the old promise settles late.
  const timer = setTimeout(() => {
    if (active !== controller) return;
    active = undefined;
    busy.value = false;
    controller.abort();
    message.value = "";
    error.value = "调试状态过期，请刷新核对。命令不会自动重试。";
  }, 5000);
  controller.signal.addEventListener("abort", () => clearTimeout(timer), { once: true });
  try {
    const response = await fetch("/api/v1/debug", {
      method: action ? "POST" : "GET", signal: controller.signal, cache: "no-store", redirect: "error",
      headers: { Authorization: "Bearer " + token.value, "Content-Type": "application/json" },
      body: action ? JSON.stringify({ session: view.value!.session, revision: view.value!.revision,
        action, id, model: action === "arm" ? model.value : undefined }) : undefined,
    });
    if (active !== controller) return;
    if (!response.ok) {
      if ([401,403,404].includes(response.status)) { view.value = undefined; token.value = ""; }
      message.value = "";
      error.value = response.status === 409 ? "状态已改变，命令未执行，请刷新后核对" :
        response.status === 401 ? "管理员令牌无效" : response.status === 403 ? "请使用本机或 HTTPS" :
        response.status === 404 ? "服务端未启用调试接口" : "操作失败，请刷新核对";
      return;
    }
    const value: unknown = await response.json();
    if (active !== controller) return;
    if (controller.signal.aborted || !valid(value)) throw new Error();
    view.value = value;
    received = performance.now();
    age.value = 0;
    error.value = "";
    if (action) message.value = feedback[action];
  } catch {
    if (active === controller) {
      message.value = "";
      error.value = "调试状态过期，请刷新核对。命令不会自动重试。";
    }
  } finally {
    clearTimeout(timer);
    if (active === controller) { active = undefined; busy.value = false; }
  }
}

const poll = setInterval(() => { if (view.value) void request(); }, 1000);
const clock = setInterval(() => { age.value = performance.now() - received; }, 250);
onUnmounted(() => {
  clearInterval(poll);
  clearInterval(clock);
  active?.abort();
  active = undefined;
  token.value = "";
});
const seconds = (ms: number) => (Math.max(0, ms) / 1000).toFixed(1) + " 秒";
</script>

<template>
  <section class="box debug" aria-label="调度调试">
    <div class="row">
      <h3>调度调试 · 派发前拦截</h3>
      <button @click="$emit('close')">关闭面板</button>
    </div>
    <form v-if="!view" class="row" @submit.prevent="request()">
      <input type="password" aria-label="管理员令牌" v-model="token" autocomplete="off" placeholder="管理员令牌" required />
      <button class="primary" :disabled="busy">连接调试</button>
    </form>
    <template v-else>
      <div class="row">
        <b>调试等待 {{ view.waiting.length }} / {{ view.capacity }}</b>
        <span>正常排队 {{ queued }}</span><span>执行中 {{ executing }}</span>
        <small>最长等待 {{ seconds(view.timeout_ms) }}</small>
        <button :disabled="busy" @click="request()">刷新调试</button>
        <button v-if="!view.enabled" class="primary" :disabled="busy || !!error" @click="request('enable')">开启调试</button>
        <button v-else :disabled="busy || !!error" @click="request('disable')">关闭调试并取消等待</button>
      </div>
      <div v-if="view.enabled" class="row">
        <template v-if="view.rule">
          <strong>等待下一条匹配请求 · {{ view.rule }}</strong>
          <button :disabled="busy || !!error" @click="request('disarm')">撤销规则</button>
        </template>
        <template v-else>
          <select aria-label="拦截公开模型" v-model="model">
            <option v-for="m in snapshot.configuration.model_ids" :key="m">{{ m }}</option>
          </select>
          <button class="primary" :disabled="busy || !!error || !model" @click="request('arm')">拦截下一条</button>
        </template>
      </div>
      <article v-for="row in view.waiting" :key="row.id">
        <div class="row">
          <strong>{{ row.id }} · {{ row.model }}</strong>
          <span>命中规则 · 该模型的下一条请求</span>
          <b>已等待 {{ seconds(row.wait_ms + Math.min(age, row.remaining_ms)) }} · 剩余 {{ seconds(row.remaining_ms - age) }}</b>
        </div>
        <div class="row">
          <small v-for="(step,i) in row.steps" :key="step.stage">{{ titles[i] }} +{{ step.elapsed_us / 1000 }} 毫秒</small>
          <button class="primary" :disabled="busy || !!error || age >= row.remaining_ms" @click="request('release', row.id)">放行</button>
          <button :disabled="busy || !!error || age >= row.remaining_ms" @click="request('cancel', row.id)">取消请求</button>
        </div>
      </article>
    </template>
    <p v-if="error" role="alert" class="warning">{{ error }}</p>
    <p v-else-if="message" role="status">{{ message }}</p>
    <small>关闭面板只断开查看，规则仍有效。已拦截请求超时后自动取消，不占用模型队列或执行槽位。</small>
  </section>
</template>

<style scoped>
.debug { border-top: 3px solid #2564cb; }
.row { margin-bottom: 12px; }
input { flex: 1; padding: 9px; border: 1px solid #ced9ea; border-radius: 6px; }
article { background: #f2f6fd; border-radius: 8px; padding: 12px 14px 1px; margin-bottom: 12px; }
article b { color: #895315; font-variant-numeric: tabular-nums; }
p { margin-bottom: 10px; color: #087256; }
</style>
