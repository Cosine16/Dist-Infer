<script setup lang="ts">
import { ref, watch } from "vue";
import type { MonitorStatus } from "./types";
import { clock, events } from "./display";
import { parseDetail, parseRecent, type Detail, type Summary } from "./traces";

const props = defineProps<{ snapshot: MonitorStatus; initialId: string; stale: boolean; refreshIntervalMs: number }>();
const selected = ref(props.initialId);
const query = ref(props.initialId);
const session = ref(props.snapshot.session);
const recent = ref<Summary[]>();
const detail = ref<Detail>();
const warning = ref("");
const refresh = ref(0);
const labels = new Map([
  ["debug_hit", "命中调试规则"], ["debug_released", "人工放行"], ["debug_timeout", "人工等待超时"],
  ["debug_canceled", "调试取消"], ["debug_disconnected", "客户端断开"], ["debug_shutdown", "调度器排空"],
  ["debug_queue_full", "调试等待队列已满"],
  ...events, ["received", "接收"], ["validation", "校验"], ["decision", "选择实例"],
  ["queued", "排队"], ["dispatched", "派发执行"], ["executed", "执行结束"], ["finished", "已结束"],
  ["processing", "处理中"], ["validation_rejected", "校验拒绝"], ["backend_unavailable", "后端连接失败"],
  ["automatic", "自动轮询"], ["pinned", "指定实例"], ["capacity_available", "队首获得可用容量"],
  ["no_capacity", "无可用容量"], ["fifo", "等待前序请求"], ["unchecked", "未检查"],
  ["not_target", "非指定实例"], ["unavailable", "不可用"], ["full", "已满"], ["selected", "选中"],
]);
const ms = (us: number) => us / 1000 + " 毫秒";

function open(id: string) {
  selected.value = query.value = id;
  session.value = props.snapshot.session;
  detail.value = recent.value = undefined;
  warning.value = "";
  refresh.value++;
}
watch(() => props.initialId, open);
watch([() => props.snapshot, refresh], async (_, __, cleanup) => {
  const id = selected.value;
  const current = props.snapshot.session;
  // History may follow a restart. An open detail remains bound to its original session.
  if (!id && current !== session.value) {
    recent.value = undefined;
    session.value = current;
  }
  if (!current || (id && current !== session.value)) {
    detail.value = recent.value = undefined;
    warning.value = "快照过期，请从当前调度器的近期记录重新打开";
    return;
  }
  const controller = new AbortController();
  const generation = refresh.value;
  let pending = true;
  // A new status snapshot can supersede a hung read before its timeout fires.
  // Retain the warning until a validated response arrives for this selection.
  function abort() {
    if (pending && generation === refresh.value) warning.value = "快照过期，请求记录刷新超时";
    controller.abort();
  }
  const timeout = setTimeout(abort, props.refreshIntervalMs);
  cleanup(() => { abort(); clearTimeout(timeout); });
  try {
    const response = await fetch("/api/v1/monitor/requests" + (id ? "/" + encodeURIComponent(id) : ""), {
      headers: { "X-Monitor-Session": current }, cache: "no-store", signal: controller.signal,
    });
    if (controller.signal.aborted) return;
    if ([409, 410, 404].includes(response.status)) {
      detail.value = recent.value = undefined;
      warning.value = response.status === 409 ? "快照过期，调度器已重启" :
        response.status === 410 ? "记录已淘汰" : "未找到请求，可能已超出保留范围";
      return;
    }
    if (!response.ok) throw new Error();
    const value = await response.json();
    if (controller.signal.aborted) return;
    if (id) detail.value = parseDetail(value, current, id);
    else recent.value = parseRecent(value, current);
    warning.value = "";
  } catch {
    if (!controller.signal.aborted) warning.value = "快照过期，无法验证最新请求记录";
  } finally {
    pending = false;
    clearTimeout(timeout);
  }
}, { immediate: true });
</script>

<template>
  <form class="row" @submit.prevent="open(query.trim())">
    <button v-if="selected" type="button" @click="open('')">近期记录</button>
    <input v-model="query" aria-label="请求 ID" placeholder="输入请求 ID" required pattern="req-[a-f0-9]{16}" />
    <button class="primary">查询</button>
  </form>
  <p v-if="warning || stale" class="warning" role="alert">{{ warning || "快照过期，等待监视器恢复" }}</p>
  <template v-if="detail">
    <div class="row summary">
      <strong>{{ detail.id }} · {{ detail.model || "未确认模型" }}</strong>
      <span class="pill" :class="{ danger: !['completed','processing'].includes(detail.outcome) }">
        {{ detail.outcome === "processing" ? "处理中" : "已结束 · " + labels.get(detail.outcome) }}
      </span>
    </div>
    <small>{{ clock(detail.started) }} 接收 · 总计 {{ ms(detail.elapsed_us) }}</small>
    <p v-if="detail.truncated" class="warning">快照已截断，部分候选或名称未完整显示</p>
    <ol>
      <li v-for="(s,i) in detail.steps" :key="i">
        <div class="row">
          <strong>{{ labels.get(s.stage) }} <span v-if="s.reason">· {{ s.stage === "finished" && s.reason === "fifo" ? "已有前序请求，不可插队" : labels.get(s.reason) }}</span></strong>
          <small>+{{ ms(s.elapsed_us) }}</small>
        </div>
        <small v-if="s.stage === 'debug_hit' && detail.outcome !== 'debug_queue_full'">人工等待 {{ ms(detail.debug_wait_us ?? 0) }}</small>
        <small v-if="s.stage === 'queued' || s.stage === 'dispatched'">
          {{ s.stage === 'queued' ? '排队' : '执行' }}耗时 {{ ms((detail.steps[i+1]?.elapsed_us ?? detail.elapsed_us) - s.elapsed_us) }}
        </small>
        <small v-if="s.stage === 'queued' && detail.unsuccessful_rechecks"> · {{ detail.unsuccessful_rechecks }} 次复查无容量</small>
        <template v-if="s.candidates">
          <small>轮询起点 {{ s.cursor }} · 分配前占用 / 容量</small>
          <div v-for="(c,j) in s.candidates" :key="j" class="candidate" :class="{ chosen: c.reason === 'selected' }">
            <b>{{ c.instance }}</b><span>{{ c.available ? "可用" : "不可用" }}</span>
            <span>{{ c.in_flight }} / {{ c.capacity }}</span><strong>{{ labels.get(c.reason) }}</strong>
          </div>
        </template>
      </li>
    </ol>
  </template>
  <div v-else-if="recent" class="table">
    <table>
      <thead><tr><th>接收时间</th><th>请求 ID</th><th>模型</th><th>结果</th><th>总耗时</th></tr></thead>
      <tbody><tr v-for="r in recent" :key="r.id">
        <td>{{ clock(r.started) }}</td><td><button class="trace-link" @click="open(r.id)">{{ r.id }}</button></td>
        <td>{{ r.model || "—" }}</td><td>{{ labels.get(r.outcome) }}</td><td>{{ ms(r.elapsed_us) }}</td>
      </tr></tbody>
    </table>
    <p v-if="!recent.length" class="empty-state">暂无已结束的请求</p>
  </div>
  <p v-else-if="!warning">正在加载请求记录…</p>
  <small>按完成顺序保留最近 128 条。重启后清空，ID 仅在当前进程内有效。</small>
</template>

<style scoped>
form, .summary, .table { margin: 14px 0; }
input { min-width: 130px; flex: 1; padding: 9px; border: 1px solid #ced9ea; border-radius: 6px; }
ol { list-style: none; padding-left: 10px; }
li { position: relative; border-left: 2px solid #dce6f6; padding: 0 0 12px 16px; }
li::before { content: ""; position: absolute; left: -5px; top: 7px; background: #2265d6; width: 8px; height: 8px; border-radius: 50%; }
.candidate { display: grid; gap: 5px; grid-template-columns: 2fr 1fr 1fr 1fr; padding: 7px; background: #f4f7fc; font-size: 13px; margin-top: 4px; }
.chosen { background: #e6f8f2; color: #067356; }
table { min-width: 510px; }
</style>
