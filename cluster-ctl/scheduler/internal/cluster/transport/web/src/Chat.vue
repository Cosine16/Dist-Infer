<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref } from "vue";
import type { Service } from "./types";
import Icon from "./Icon.vue";

const props = defineProps<{ service: Service; enabled: boolean }>();
defineEmits<{ close: [] }>();
const model = ref(props.service.models[0]);
const dialog = ref<HTMLDialogElement>();
const log = ref<HTMLElement>();
const input = ref<HTMLTextAreaElement>();
const history = ref<{ role: "user" | "assistant"; content: string }[]>([]);
const draft = ref("");
const pending = ref("");
const error = ref("");
let controller: AbortController | undefined;
onMounted(() => { dialog.value?.showModal(); input.value?.focus(); });
onUnmounted(() => controller?.abort());

function reset() {
  history.value = [];
  error.value = draft.value = "";
  input.value?.focus();
}
async function scroll() {
  await nextTick();
  if (log.value) log.value.scrollTop = log.value.scrollHeight;
}
async function send() {
  if (!props.enabled || pending.value || !draft.value.trim()) return;
  const message = { role: "user" as const, content: draft.value.trim() };
  pending.value = message.content;
  draft.value = error.value = "";
  void scroll();
  controller = new AbortController();
  try {
    const response = await fetch("/v1/chat/completions", {
      method: "POST", signal: controller.signal,
      headers: { "Content-Type": "application/json", "X-Backend-Instance": props.service.instance },
      body: JSON.stringify({ model: model.value, messages: [...history.value, message] }),
    });
    if (!response.ok) throw new Error(String(response.status));
    const content = (await response.json())?.choices?.[0]?.message?.content;
    if (typeof content !== "string" || !content.trim()) throw new Error();
    history.value.push(message, { role: "assistant", content });
  } catch (e) {
    draft.value = message.content;
    if (!controller.signal.aborted) {
      error.value = e instanceof Error && e.message === "503" ? "实例繁忙或不可用，请稍后重试。" :
        "未收到有效回复，请重试或清空上下文后再试。";
    }
  } finally {
    pending.value = "";
    await scroll();
    input.value?.focus();
  }
}
function keydown(event: KeyboardEvent) {
  if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
    event.preventDefault();
    void send();
  }
}
</script>

<template>
  <dialog ref="dialog" aria-label="AI 对话" @close="$emit('close')">
    <div class="conversation">
      <div class="row">
        <h3><Icon name="chat"/> {{ service.instance }}</h3>
        <button @click="dialog?.close()">返回拓扑</button>
      </div>
      <div class="row">
        <select v-model="model" aria-label="对话模型" :disabled="!!pending" @change="reset">
          <option v-for="id in service.models" :key="id">{{ id }}</option>
        </select>
        <small>上下文 · {{ history.length / 2 }} 轮</small>
        <button :disabled="!!pending" @click="reset">新对话</button>
      </div>
      <div ref="log" role="log" class="messages">
        <div v-if="!history.length && !pending" class="welcome">
          <Icon name="chat"/><h2>和 {{ model }} 对话</h2>
          <small>本次对话会携带上下文。切换模型或退出后清空。</small>
        </div>
        <p v-for="(m,i) in history" :key="i" :class="m.role">{{ m.content }}</p>
        <template v-if="pending"><p class="user">{{ pending }}</p><small>正在生成回复…</small></template>
      </div>
      <div v-if="error || !enabled" role="alert">{{ error || "当前实例暂不可用" }}</div>
      <form @submit.prevent="send">
        <textarea v-model="draft" ref="input" aria-label="输入消息" placeholder="输入消息，Shift + Enter 换行"
          rows="3" :disabled="!!pending" @keydown="keydown"></textarea>
        <button type="button" v-if="pending" @click="controller?.abort()">停止</button>
        <button v-else class="primary" :disabled="!enabled || !draft.trim()">发送</button>
      </form>
    </div>
  </dialog>
</template>
