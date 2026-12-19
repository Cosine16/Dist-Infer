<script setup lang="ts">
import { ref, computed, onUnmounted, onMounted } from "vue";
const props = defineProps<{ node: string }>();
const emit = defineEmits<{ close: [] }>();
type Row = Record<string, unknown>;
function object(value: unknown): value is Row {
  return !!value && typeof value === "object" && !Array.isArray(value);
}
function rows(value: unknown): Row[] {
  return Array.isArray(value) ? value.filter(object) : [];
}
function str(value: unknown) {
  return typeof value === "string" ? value : "";
}
const hardwareFields = {
  cpu_name: "处理器",
  cpu_cores: "CPU 核心数",
  gpu_name: "显卡",
  backend: "计算后端",
  available_ram_gb: "可用内存 (GB)",
  gpu_available_gb: "可用显存 (GB)",
};
const hardware = computed(() =>
  object(info.value) && object(info.value.system) ? info.value.system : {},
);
const tabs = [
  "硬件概览",
  "模型市场",
  "已安装模型",
  "参数方案",
  "推理实例",
  "下载任务",
  "环境设置",
];
const tab = ref(0),
  token = ref(""),
  connected = ref(false),
  notice = ref(""),
  busy = ref(false);
const models = ref<Row[]>([]),
  profiles = ref<Row[]>([]),
  instances = ref<Row[]>([]),
  tasks = ref<Row[]>([]),
  catalog = ref<Row[]>([]);
const info = ref<unknown>(),
  detail = ref<unknown>(),
  query = ref(""),
  recommended = ref(true);
const source = ref("hf"),
  sources = ref(["hf", "modelscope"]),
  repo = ref(""),
  file = ref(""),
  files = ref<string[]>([]),
  selected = ref<Row>({});
const label = ref(""),
  profileId = ref(""),
  modelId = ref(""),
  alias = ref(""),
  port = ref(0),
  auto = ref(false),
  schedule = ref(true),
  instanceId = ref("");
const startup = ref({
  contextSize: 4096,
  gpuLayers: 0,
  threads: 4,
  parallel: 1,
  batchSize: 512,
  flashAttention: false,
  cacheTypeK: "f16",
  cacheTypeV: "f16",
});
const sampling = ref({
  temperature: 0.7,
  topK: 40,
  topP: 0.9,
  minP: 0.05,
  repeatPenalty: 1.1,
  maxTokens: 1024,
  seed: -1,
});
const active = ref(""),
  plan = ref(false),
  stage = ref(""),
  backend = ref("auto"),
  fitPort = ref(8787),
  bind = ref("127.0.0.1");
const quant = computed(
  () =>
    file.value
      .match(/(?:^|[-.])((?:I?Q[0-9]|BF16|F16|F32)[A-Z0-9_]*)(?=\.|-)/i)?.[1]
      ?.toUpperCase() || str(selected.value.best_quant),
);
const downloads = computed(() =>
  tasks.value.filter((t) => t.type === "model.download"),
);
const controller = new AbortController();
const base = "/api/v1/nodes/" + encodeURIComponent(props.node) + "/";
let timer: number | undefined;
onUnmounted(() => {
  controller.abort();
  window.clearInterval(timer);
});
onMounted(() =>
  document.querySelector(".manager")?.scrollIntoView?.({ block: "start" }),
);
async function api(
  path: string,
  method = "GET",
  body?: unknown,
): Promise<unknown> {
  const response = await fetch(base + path, {
    method,
    headers: {
      Authorization: "Bearer " + token.value,
      "Content-Type": "application/json",
    },
    body: JSON.stringify(body),
    signal: controller.signal,
  });
  const data: unknown = await response.json().catch(() => null);
  if (!response.ok) {
    if (
      response.status === 409 &&
      object(data) &&
      str(data.error).includes("capacity") &&
      confirm("资源余量不确定，仍要启动吗？")
    )
      return api(path + "?force=true", method, body);
    throw Error(
      response.status === 401
        ? "管理令牌无效"
        : (object(data) && str(data.error)) || "请求失败 " + response.status,
    );
  }
  return data;
}
async function refresh() {
  const result = await Promise.all(
    ["models", "profiles", "instances", "tasks"].map((path) => api(path)),
  );
  [models.value, profiles.value, instances.value, tasks.value] =
    result.map(rows);
}
async function run(fn: () => Promise<unknown>) {
  if (busy.value) return;
  busy.value = true;
  notice.value = "";
  try {
    await fn();
  } catch (e) {
    notice.value = e instanceof Error ? e.message : "操作失败";
  } finally {
    busy.value = false;
  }
}
async function connect() {
  await refresh();
  connected.value = true;
  const config = await api("config");
  if (object(config)) {
    if (object(config.sources)) sources.value = Object.keys(config.sources);
    fitPort.value = Number(config.fitPort);
    bind.value = str(config.bind);
  }
  timer = window.setInterval(() => {
    if (!busy.value)
      refresh().catch(() => (notice.value = "连接中断，请检查节点"));
  }, 4000);
  stream().catch(() => {});
  await show(0);
}
async function stream() {
  const response = await fetch(base + "tasks/events", {
    headers: { Authorization: "Bearer " + token.value },
    signal: controller.signal,
  });
  if (!response.ok || !response.body) return;
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
  let buffer = "";
  for (;;) {
    const chunk = await reader.read();
    if (chunk.done) return;
    buffer += chunk.value;
    const events = buffer.split("\n\n");
    buffer = events.pop() ?? "";
    for (const event of events)
      if (event.startsWith("data: "))
        tasks.value = rows(JSON.parse(event.slice(6)));
  }
}
async function show(n: number) {
  tab.value = n;
  detail.value = undefined;
  info.value = undefined;
  if (n === 0) info.value = await api("system");
  if (n === 1) await search();
  if (n === 6) info.value = await api("dependencies");
}
async function search() {
  const result = await api(
    "catalog" +
      (recommended.value ? "/recommendations" : "") +
      "?limit=40&search=" +
      encodeURIComponent(query.value),
  );
  catalog.value = object(result) ? rows(result.models) : [];
}
async function choose(row: Row) {
  selected.value = row;
  startup.value.gpuLayers = row.run_mode === "gpu" ? 999 : 0;
  if (
    typeof row.effective_context_length === "number" &&
    row.effective_context_length >= 128
  )
    startup.value.contextSize = Math.min(8192, row.effective_context_length);
  port.value = 0;
  file.value = "";
  files.value = [];
  repo.value = str(rows(row.gguf_sources)[0]?.repo) || str(row.name);
  alias.value = str(row.name).split("/").pop() || "model";
  label.value = alias.value;
  active.value = "";
  modelId.value = "";
  profileId.value = "";
  instanceId.value = "";
  plan.value = false;
  const result = await api("catalog/" + row.id + "/variants");
  if (object(result) && Array.isArray(result.files)) {
    repo.value = str(result.repo);
    files.value = result.files.filter(
      (v): v is string => typeof v === "string",
    );
    if (!files.value.length)
      notice.value = "此仓库没有单文件 GGUF，请指定 GGUF 仓库和文件名";
    file.value =
      files.value.find((f) =>
        f.toLowerCase().includes(str(row.best_quant).toLowerCase()),
      ) ||
      files.value[0] ||
      "";
  }
}
async function change(path: string, method = "POST", body?: unknown) {
  if (method === "DELETE" && !confirm("确认删除或取消？")) return;
  const result = await api(path, method, body);
  await refresh();
  notice.value = "操作已提交";
  return result;
}
function editProfile(p: Row) {
  active.value = str(p.id);
  modelId.value = str(p.modelId);
  label.value = str(p.name);
  if (object(p.startup)) Object.assign(startup.value, p.startup);
  if (object(p.sampling)) Object.assign(sampling.value, p.sampling);
  plan.value = false;
  tab.value = 3;
}
function editInstance(i: Row) {
  instanceId.value = str(i.id);
  profileId.value = str(i.profileId);
  alias.value = str(i.publicModel);
  port.value = Number(i.port);
  auto.value = !!i.autoStart;
  schedule.value = !!i.schedulable;
}
async function saveProfile() {
  const result = await change(
    "profiles" + (active.value ? "/" + active.value : ""),
    active.value ? "PATCH" : "POST",
    {
      name: label.value,
      modelId: modelId.value,
      runtime: "llamacpp",
      startup: startup.value,
      sampling: sampling.value,
    },
  );
  if (object(result)) {
    profileId.value = active.value = str(result.id);
  }
}
async function saveInstance() {
  const result = await change(
    "instances" + (instanceId.value ? "/" + instanceId.value : ""),
    instanceId.value ? "PATCH" : "POST",
    {
      publicModel: alias.value,
      profileId: profileId.value,
      port: port.value,
      autoStart: auto.value,
      schedulable: schedule.value,
    },
  );
  if (object(result)) instanceId.value = str(result.id);
}
async function download() {
  const result = await change("downloads", "POST", {
    source: source.value,
    repo: repo.value,
    file: file.value,
    catalog: str(selected.value.name),
    quant: quant.value,
  });
  if (!plan.value) {
    tab.value = 5;
    return;
  }
  if (!object(result)) throw Error("无法创建下载");
  for (;;) {
    const t = await api("tasks/" + result.id);
    if (!object(t)) throw Error("任务不存在");
    if (t.status === "completed") {
      modelId.value = str(t.modelId);
      break;
    }
    if (t.status !== "running") throw Error("下载中断，可在下载任务中重试");
    stage.value = "正在下载 " + t.progress + "%";
    await new Promise((resolve) => setTimeout(resolve, 1000));
  }
}
async function deploy() {
  if (selected.value.name && !modelId.value) {
    try {
      await estimate();
    } catch {
      detail.value = "无法获取预估，请检查资源余量";
    }
  }
  if (
    !confirm(
      "确认部署到 " +
        props.node +
        "？\n" +
        file.value +
        " · " +
        quant.value +
        "\n" +
        JSON.stringify(detail.value ?? "暂无估算").slice(0, 400),
    )
  )
    return;
  const prior = downloads.value.find(
    (t) =>
      t.source === source.value &&
      t.repo === repo.value &&
      t.file === file.value &&
      t.status === "completed" &&
      models.value.some((v) => v.id === t.modelId),
  );
  if (prior) modelId.value = str(prior.modelId);
  if (!modelId.value) await download();
  if (!profileId.value) {
    stage.value = "保存参数";
    await saveProfile();
  }
  if (!instanceId.value) {
    stage.value = "创建实例";
    await saveInstance();
  }
  stage.value = "启动服务";
  await change("instances/" + instanceId.value + "/start");
  plan.value = false;
  stage.value = "";
  tab.value = 4;
}
async function estimate() {
  detail.value = await api("catalog/estimate", "POST", {
    model: selected.value.name,
    context: startup.value.contextSize,
    quant: quant.value,
  });
}
</script>
<template>
  <section class="manager box">
    <div class="row">
      <h3>节点管理 · {{ node }}</h3>
      <button class="auto" @click="emit('close')">返回拓扑</button>
    </div>
    <form v-if="!connected" @submit.prevent="run(connect)" class="controls">
      <input
        v-model="token"
        type="password"
        autocomplete="off"
        placeholder="集群管理员令牌"
        required
      /><button class="primary">连接节点</button>
    </form>
    <template v-else>
      <nav>
        <button
          v-for="(name, n) in tabs"
          :key="name"
          :disabled="busy"
          :class="{ primary: n === tab }"
          @click="run(() => show(n))"
        >
          {{ name }}
        </button>
      </nav>
      <fieldset :disabled="busy">
        <template v-if="tab === 0"
          ><h3>节点硬件 · llmfit</h3>
          <div class="grid specs" v-if="info">
            <div v-for="(title, key) in hardwareFields" :key="key">
              <small>{{ title }}</small
              ><br /><b>{{ hardware[key] ?? "—" }}</b>
            </div>
          </div>
          <p v-else>
            如果尚未安装 llmfit，请打开「环境设置」安装，稍后再刷新硬件概览。
          </p>
          <details v-if="info">
            <summary>完整硬件信息</summary>
            <pre>{{ info }}</pre>
          </details>
        </template>
        <template v-if="tab === 1">
          <form class="controls" @submit.prevent="run(search)">
            <select v-model="recommended">
              <option :value="true">推荐模型</option>
              <option :value="false">全部模型</option>
            </select>
            <input v-model="query" placeholder="模型名 / 组织" /><button>
              搜索
            </button>
            <button
              type="button"
              @click="
                selected = {};
                files = [];
                file = '';
                repo = '';
                modelId = '';
                profileId = '';
                instanceId = '';
                active = '';
                plan = false;
              "
            >
              自定义来源
            </button>
          </form>
          <div class="market">
            <div v-for="row in catalog" :key="str(row.id)" class="line">
              <div>
                <b>{{ row.name }}</b
                ><br /><small
                  >{{ row.best_quant }} · {{ row.fit_level }} · 预计
                  {{ row.estimated_tps }} tok/s</small
                >
              </div>
              <button @click="detail = row">详情</button
              ><button @click="run(() => choose(row))">选择版本</button>
            </div>
          </div>
          <h3>{{ selected.name || "自定义来源" }}</h3>
          <div class="controls">
            <select v-model="source">
              <option v-for="s in sources" :key="s">{{ s }}</option>
            </select>
            <input v-model="repo" placeholder="组织/仓库" /><select
              v-if="files.length"
              v-model="file"
              aria-label="量化版本"
            >
              <option v-for="f in files" :key="f">{{ f }}</option></select
            ><input
              v-else
              v-model="file"
              list="variants"
              placeholder="文件名.gguf"
            /><datalist id="variants">
              <option v-for="f in files" :key="f">{{ f }}</option>
            </datalist>
            <button
              :disabled="!file || !repo"
              @click="
                plan = false;
                run(download);
              "
            >
              只下载
            </button>
            <button
              class="primary"
              :disabled="!file || !repo"
              @click="
                plan = true;
                tab = 3;
                detail = undefined;
                stage = '';
              "
            >
              部署向导 →
            </button>
          </div>
        </template>
        <template v-if="tab === 2">
          <div class="controls">
            <input
              v-model="file"
              placeholder="模型目录内的 GGUF 文件名"
            /><button
              @click="run(() => change('models/import', 'POST', { file }))"
            >
              导入</button
            ><button @click="run(() => change('models/scan'))">扫描目录</button>
          </div>
          <div class="line" v-for="v in models" :key="str(v.id)">
            <b>{{ v.file }}</b
            ><small>{{ (Number(v.size) / 1e9).toFixed(2) }} GB</small
            ><button @click="editProfile({ modelId: v.id, name: v.file })">
              创建方案</button
            ><button @click="run(() => change('models/' + v.id, 'DELETE'))">
              删除
            </button>
          </div>
        </template>
        <template v-if="tab === 3">
          <template v-if="!plan"
            ><div class="line" v-for="p in profiles" :key="str(p.id)">
              <b>{{ p.name }}</b> <button @click="editProfile(p)">编辑</button
              ><button
                @click="
                  run(
                    async () =>
                      (detail = await api(
                        'profiles/' + p.id + '/validate',
                        'POST',
                      )),
                  )
                "
              >
                校验
              </button>
              <button
                @click="
                  profileId = str(p.id);
                  instanceId = '';
                  tab = 4;
                "
              >
                创建实例</button
              ><button @click="run(() => change('profiles/' + p.id, 'DELETE'))">
                删除
              </button>
            </div></template
          >
          <h3>
            {{ plan ? "部署 · " + file : active ? "编辑方案" : "新建方案" }}
          </h3>
          <div class="controls">
            <select v-if="!plan" v-model="modelId" :disabled="!!active">
              <option value="">选择本地模型</option>
              <option v-for="v in models" :key="str(v.id)" :value="v.id">
                {{ v.file }}
              </option></select
            ><input placeholder="方案名称" v-model="label" />
          </div>
          <h4>启动参数 · 重启生效</h4>
          <div class="grid">
            <label
              >contextSize<input
                type="number"
                v-model.number="startup.contextSize"
            /></label>
            <label
              >threads<input type="number" v-model.number="startup.threads"
            /></label>
            <label
              >gpuLayers<input type="number" v-model.number="startup.gpuLayers"
            /></label>
            <label
              >parallel<input type="number" v-model.number="startup.parallel"
            /></label>
            <label
              >batchSize<input type="number" v-model.number="startup.batchSize"
            /></label>
            <label v-for="k in ['cacheTypeK', 'cacheTypeV'] as const" :key="k"
              >{{ k
              }}<select v-model="startup[k]">
                <option v-for="v in ['f16', 'bf16', 'q8_0', 'q4_0']" :key="v">
                  {{ v }}
                </option>
              </select></label
            >
            <label
              >Flash Attention<input
                type="checkbox"
                v-model="startup.flashAttention"
            /></label>
          </div>
          <h4>采样默认值</h4>
          <div class="grid">
            <label v-for="(_, k) in sampling" :key="k"
              >{{ k
              }}<input type="number" step="any" v-model.number="sampling[k]"
            /></label>
          </div>
          <div class="controls" v-if="!plan">
            <button class="primary" @click="run(saveProfile)">保存方案</button
            ><button
              @click="
                active = '';
                label = '';
              "
            >
              新建副本
            </button>
          </div>
        </template>
        <template v-if="tab === 4 || (tab === 3 && plan)">
          <template v-if="tab === 4"
            ><div class="line" v-for="i in instances" :key="str(i.id)">
              <b>{{ i.publicModel }} :{{ i.port }} · {{ i.status }}</b>
              <button @click="editInstance(i)">编辑</button>
              <button
                v-for="a in ['start', 'stop', 'restart']"
                :key="a"
                @click="run(() => change('instances/' + i.id + '/' + a))"
              >
                {{ a }}
              </button>
              <button
                v-for="a in ['metrics', 'logs']"
                :key="a"
                @click="
                  run(
                    async () =>
                      (detail = await api('instances/' + i.id + '/' + a)),
                  )
                "
              >
                {{ a }}
              </button>
              <button @click="run(() => change('instances/' + i.id, 'DELETE'))">
                删除
              </button>
            </div></template
          >
          <h4>实例设置</h4>
          <div class="controls">
            <select v-if="tab === 4" v-model="profileId">
              <option value="">选择方案</option>
              <option v-for="p in profiles" :key="str(p.id)" :value="p.id">
                {{ p.name }}
              </option>
            </select>
            <input v-model="alias" placeholder="公开模型名" /><label
              >端口（0 自动）<input v-model.number="port" type="number"
            /></label>
            <label><input type="checkbox" v-model="auto" />自动恢复</label
            ><label><input type="checkbox" v-model="schedule" />加入调度</label>
            <template v-if="tab === 4"
              ><button class="primary" @click="run(saveInstance)">
                {{ instanceId ? "保存修改" : "创建实例" }}</button
              ><button
                @click="
                  instanceId = '';
                  port = 0;
                "
              >
                新实例
              </button></template
            >
            <template v-else
              ><button @click="run(estimate)" :disabled="!selected.name">
                资源预估</button
              ><button
                class="primary"
                :disabled="!label || !alias"
                @click="run(deploy)"
              >
                确认部署</button
              ><button
                @click="
                  plan = false;
                  tab = 1;
                "
              >
                返回</button
              >{{ stage }}</template
            >
          </div>
        </template>
        <template v-if="tab === 5">
          <p v-if="!downloads.length">暂无下载任务</p>
          <div class="line" v-for="t in tasks" :key="str(t.id)">
            <b>{{ t.file || t.type }}</b
            ><progress :value="Number(t.progress)" max="100" />{{ t.progress }}%
            · {{ t.status }} {{ t.error }}
            <template v-if="t.type === 'model.download'"
              ><button
                v-for="a in ['pause', 'resume', 'retry']"
                :key="a"
                @click="run(() => change('downloads/' + t.id + '/' + a))"
              >
                {{ a }}</button
              ><button
                @click="run(() => change('downloads/' + t.id, 'DELETE'))"
              >
                取消 / 清理
              </button></template
            >
          </div>
        </template>
        <template v-if="tab === 6">
          <div class="line" v-if="object(info)">
            <b v-for="(ready, key) in info" :key="key"
              >{{ key }} · {{ ready ? "已安装" : "未安装" }}</b
            >
          </div>
          <small
            >自动检测 Vulkan，否则安装 CPU 版本。任务进度见「下载任务」。</small
          >
          <div class="controls">
            <select v-model="backend">
              <option>auto</option>
              <option>cpu</option>
              <option>vulkan</option>
            </select>
            <button
              v-for="name in ['llmfit', 'llama-server']"
              :key="name"
              @click="
                run(() =>
                  change('dependencies/install', 'POST', { name, backend }),
                )
              "
            >
              安装 {{ name }}
            </button>
          </div>
          <div class="controls">
            <label
              >llmfit 端口<input
                v-model.number="fitPort"
                type="number" /></label
            ><select v-model="bind">
              <option>127.0.0.1</option>
              <option>0.0.0.0</option></select
            ><button
              @click="run(() => change('config', 'PATCH', { fitPort, bind }))"
            >
              保存（重启 Manager 生效）
            </button>
          </div></template
        >
      </fieldset>
      <pre v-if="detail">{{ detail }}</pre>
    </template>
    <p role="status">{{ busy ? "正在处理…" : notice }}</p>
  </section>
</template>
<style scoped>
.specs {
  margin: 16px 0;
}
.specs div {
  border: 1px solid #dde5f2;
  padding: 12px;
  border-radius: 8px;
  background: #f7faff;
}
summary {
  cursor: pointer;
  color: #315da7;
}
.manager {
  margin: 18px 0;
  padding: 20px;
  scroll-margin: 16px;
}
nav,
.controls,
.line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin: 14px 0;
}
.line {
  border-bottom: 1px solid #e5ebf4;
  padding: 10px 0;
}
.line > :first-child {
  flex: 1;
  min-width: 170px;
}
fieldset {
  border: none;
  padding: 0;
  min-width: 0;
}
.grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(145px, 1fr));
  gap: 12px;
}
.grid label {
  display: grid;
  gap: 5px;
  color: #536581;
}
input,
select {
  border: 1px solid #cfdaeb;
  border-radius: 6px;
  padding: 9px;
  max-width: 100%;
  min-width: 0;
}
input:not([type="checkbox"]) {
  flex: 1;
}
.market,
pre {
  max-height: 310px;
  overflow: auto;
  background: #f5f8fc;
  padding: 12px;
  border-radius: 8px;
  margin: 12px 0;
  white-space: pre-wrap;
}
p {
  color: #315da7;
}
h4 {
  margin: 14px 0 8px;
}
</style>
