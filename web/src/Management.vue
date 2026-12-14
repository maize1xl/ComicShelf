<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { request, ApiError, useAdmin } from "./store";
import Operations from "./Operations.vue";
import ScanSettings from "./ScanSettings.vue";
import ScanProgress, { type ScanSnapshot } from "./ScanProgress.vue";
type Root = {
  id: string;
  name: string;
  path: string;
  status: string;
  scan_note: string;
  scanned_at: string | null;
  sources: number;
  issues: number;
  missing: number;
  pages: number;
};
type Task = {
  id: string;
  root_id: string;
  name: string;
  path: string;
  trigger: string;
  state: string;
  attempt: number;
  available_at:string; cancel_requested: boolean;
  created_at: string;
  started_at: string | null;
  finished_at: string | null;
  note: string;
  result: ScanSnapshot & {
    sources?: number;
    issues?: number;
    pages?: number;
    reused?: number;
    cleaned?: number;
    scan_ms?: number;
  };
};
type Schedule = {
  root_id: string;
  name: string;
  path: string;
  enabled: boolean;
  interval_minutes: number;
  revision: number;
  next_run_at: string | null;
  last_enqueued_at: string | null;
};
const cache = ref<Record<string, number | boolean> | null>(null);
const clearConfirm = ref(false);
const mb = (v: number | boolean | undefined) =>
  (Number(v || 0) / 1048576).toFixed(1);
async function loadCache() {
  cache.value = await request<Record<string, number | boolean>>("cache");
}
async function clearCache() {
  await request("cache/clear", "POST", {});
  clearConfirm.value = false;
  await loadCache();
  notice.value = "图片缓存已清理，之后按需重新生成。";
}
const props = withDefaults(defineProps<{ initialTab?: string }>(), {
  initialTab: "overview",
});
const emit = defineEmits<{
  openLibrary: [id: string];
  navigate: [page: string];
}>();
const admin = useAdmin(),
  tab = ref(props.initialTab),
  roots = ref<Root[]>([]),
  counts = ref<{ state: string; count: number }[]>([]),
  tasks = ref<Task[]>([]),
  schedules = ref<Schedule[]>([]),
  error = ref(""),
  notice = ref(""),
  busy = ref(false),
  loaded = ref(false),
  state = ref(""),
  root = ref(""),
  page = ref(1),
  total = ref(0),
  editing = ref("");
watch(
  () => props.initialTab,
  (value) => {
    tab.value = value;
  },
);
watch(tab, (value) => {
  emit("navigate", value === "overview" ? "management" : value);
  if (value === "cache" && admin.isAdmin) void run(loadCache);
});
const pageTitles: Record<string, string> = {
  overview: "运行概览",
  tasks: "扫描任务",
  schedules: "计划扫描",
  cache: "图片缓存",
  operations: "运行诊断",
};
const labels: Record<string, string> = {
  paused:"已暂停",queued: "排队中",
  running: "扫描中",
  succeeded: "已完成",
  failed: "失败",
  cancelled: "已取消",
  ready: "可用",
  new: "尚未扫描",
  offline: "目录离线",
  empty: "目录为空",
};
const triggers: Record<string, string> = {
  manual: "手动扫描",
  pt: "PT完成入库",
  schedule: "定时同步",
  watch: "文件监听",
  retry: "手动重试",
};
const totals = computed(() =>
  roots.value.reduce(
    (v, r) => ({
      sources: v.sources + r.sources,
      pages: v.pages + r.pages,
      issues: v.issues + r.issues,
      missing: v.missing + r.missing,
    }),
    { sources: 0, pages: 0, issues: 0, missing: 0 },
  ),
);
const count = (s: string) =>
  counts.value.find((v) => v.state === s)?.count || 0;
const time = (s: string | null) =>
  s ? new Date(s).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai" }) : "—";
let events: EventSource | undefined,
  alive = true;
async function load() {
  const [summary, list] = await Promise.all([
    request<{ roots: Root[]; tasks: { state: string; count: number }[] }>(
      "management",
    ),
    request<{ items: Task[]; total: number }>(
      `tasks?state=${state.value}&root=${root.value}&page=${page.value}`,
    ),
  ]);
  if (!alive) return;
  roots.value = summary.roots;
  counts.value = summary.tasks;
  tasks.value = list.items;
  total.value = list.total;
  loaded.value = true;
  if (!editing.value) schedules.value = await request<Schedule[]>("schedules");
}
async function run(fn: () => Promise<void>, clear = true) {
  if (busy.value) return;
  busy.value = true;
  if (clear) {
    error.value = "";
    notice.value = "";
  }
  try {
    await fn();
  } catch (e) {
    error.value = e instanceof Error ? e.message : "读取失败，请刷新重试";
    if (e instanceof ApiError && e.status === 401) {
      events?.close();
      await admin.load();
    }
  } finally {
    busy.value = false;
  }
}
async function scan(id: string) {
  const v = await request<{ created: boolean }>(
    "libraries/" + id + "/scan",
    "POST",
    {},
  );
  notice.value = v.created
    ? "扫描任务已加入队列"
    : "该目录已有任务，已复用现有任务";
  tab.value = "tasks";
  page.value = 1;
  state.value = "";
  await load();
}
async function action(t: Task, kind: string) {
  await request(`tasks/${t.id}/${kind}`, "POST", {});
  notice.value =
    kind === "cancel"
      ? "已请求取消，正在提交完成结果的任务可能已结束"
      : kind==="pause"?"已暂停，已保存批次保留":kind==="resume"?"已加入继续扫描队列":"已加入重试队列";
  await load();
}
async function save(s: Schedule) {
  await request("schedules/" + s.root_id, "PUT", {
    enabled: s.enabled,
    interval_minutes: s.interval_minutes,
    revision: s.revision,
  });
  editing.value = "";
  notice.value = s.enabled
    ? "计划已保存，从现在起按周期执行"
    : "计划已停用；已排队或运行的任务可在任务中心取消";
  await load();
}
async function filter() {
  page.value = 1;
  await run(load);
}
onMounted(async () => {
  await run(load);
  if (tab.value === "cache" && admin.isAdmin) await run(loadCache);
  if (!alive) return;
  events = new EventSource("/api/v1/tasks/events");
  events.addEventListener("refresh", () => {
    if (document.visibilityState === "visible") void run(load, false);
  });
  events.onerror = () => {
    if (alive) void run(load, false);
  };
});
onUnmounted(() => {
  alive = false;
  events?.close();
});
</script>
<template>
  <div class="management">
    <div class="management-heading">
      <div>
        <small class="chapter">COMICSHELF / OPERATIONS</small>
        <h1>{{ pageTitles[tab] }}</h1>
      </div>
      <button
        :disabled="busy"
        @click="
          editing = '';
          run(load);
        "
      >
        刷新状态
      </button>
    </div>
    <p>只读扫描 · 同一目录任务自动合并 · 全局单任务运行</p>
    <div class="management-tabs" role="group" aria-label="管理页面">
      <button
        v-for="[id, name] in [
          ['overview', '运行概览'],
          ['tasks', '任务中心'],
        ]"
        :key="id"
        :class="{ selected: tab === id }"
        @click="tab = id"
      >
        {{ name }}
      </button>
      <button
        v-if="admin.isAdmin"
        :class="{ selected: tab === 'cache' }"
        :disabled="busy"
        @click="
          tab = 'cache';
          run(loadCache);
        "
      >
        图片缓存
      </button>
      <button
        v-if="admin.isAdmin"
        :class="{ selected: tab === 'operations' }"
        @click="tab = 'operations'"
      >
        运行诊断
      </button>
    </div>
    <Operations v-if="tab === 'operations' && admin.isAdmin" />
    <section v-if="tab === 'cache' && admin.isAdmin" class="root-summary">
      <h2>图片缓存</h2>
      <p>
        仅管理生成的封面和阅读图片。容量与处理并发数在系统设置中调整。开启自动清理后，访问图片时会清理生成超过30天的磁盘缓存。命中次数自本次服务启动累计。
      </p>
      <div v-if="cache" class="management-stats">
        <div>
          <small>内存占用</small
          ><strong>{{ mb(cache.memory_bytes) }} MiB</strong
          ><small>{{ cache.memory_entries }} 张</small>
        </div>
        <div>
          <small>磁盘占用</small><strong>{{ mb(cache.disk_bytes) }} MiB</strong
          ><small>{{ cache.disk_entries }} 张</small>
        </div>
        <div>
          <small>内存 / 磁盘命中</small
          ><strong>{{ cache.memory_hits }} / {{ cache.disk_hits }}</strong>
        </div>
        <div>
          <small>生成 / 失败</small
          ><strong>{{ cache.misses }} / {{ cache.failures }}</strong>
        </div>
      </div>
      <p v-if="cache && !cache.disk_available">
        磁盘缓存不可用，当前只使用内存缓存。
      </p>
      <div class="management-actions">
        <button :disabled="busy" @click="run(loadCache)">刷新缓存统计</button>
        <button class="danger" :disabled="busy" @click="clearConfirm = true">
          清理图片缓存
        </button>
      </div>
      <div v-if="clearConfirm" role="alert">
        <p>清理后首次打开图片需要重新生成，漫画源文件和阅读进度不受影响。</p>
        <div class="action-row">
          <button class="danger" :disabled="busy" @click="run(clearCache)">
            确认清理
          </button>
          <button :disabled="busy" @click="clearConfirm = false">取消</button>
        </div>
      </div>
    </section>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="!loaded">正在读取管理状态…</p>
    <template v-if="tab === 'overview' && loaded"
      ><div class="management-stats">
        <div
          v-for="[name, n] in [
            ['来源', totals.sources],
            ['已知页数', totals.pages],
            ['待复核', totals.issues],
            ['缺失来源', totals.missing],
            ['排队任务', count('queued')],
            ['运行任务', count('running')],
          ]"
          :key="name"
        >
          <small>{{ name }}</small><strong>{{
            Number(n).toLocaleString()
          }}</strong>
        </div>
      </div>
      <section v-for="r in roots" :key="r.id" class="root-summary">
        <div class="management-heading">
          <h2>{{ r.name }}</h2>
          <span>{{ labels[r.status] || r.status }}</span>
        </div>
        <p class="path">{{ r.path }}</p>
        <p>上次成功扫描：{{ time(r.scanned_at) }}（北京时间）</p>
        <p v-if="r.scan_note">{{ r.scan_note }}</p>
        <p>
          {{ r.sources }} 个来源 · {{ r.issues }} 项待复核 ·
          {{ r.missing }} 项缺失
        </p>
        <div class="management-actions">
          <button :disabled="busy" @click="run(() => scan(r.id))">
            扫描此目录</button
          ><button @click="emit('openLibrary', r.id)">查看资源与异常</button
          ><button
            @click="
              root = r.id;
              tab = 'tasks';
              filter();
            "
          >
            查看任务
          </button>
        </div>
      </section>
      <p v-if="!roots.length">
        暂无授权资源库。系统管理员可在资源库页面添加目录。
      </p></template
    >
    <template v-if="tab === 'tasks'"
      ><ScanSettings v-if="admin.isAdmin"/><div class="management-filters">
        <label
          >任务状态<select
            aria-label="任务状态"
            v-model="state"
            :disabled="busy"
            @change="filter"
          >
            <option value="">全部状态</option>
            <option
              v-for="s in [
                'queued','paused',
                'running',
                'succeeded',
                'failed',
                'cancelled',
              ]"
              :key="s"
              :value="s"
            >
              {{ labels[s] }}
            </option>
          </select></label
        ><label
          >资源目录<select
            aria-label="任务资源目录"
            v-model="root"
            :disabled="busy"
            @change="filter"
          >
            <option value="">全部授权目录</option>
            <option v-for="r in roots" :key="r.id" :value="r.id">
              {{ r.name }} · {{ r.path }}
            </option>
          </select></label
        >
      </div>
      <p>
        共 {{ total }} 条 ·
        每页 30 条。枚举完成后按来源计算进度，暂停后可继续。
      </p>
      <article v-for="t in tasks" :key="t.id" class="task-card">
        <div class="management-heading">
          <strong>{{ t.name }}</strong><span
            :class="['task-state', 'state-' + t.state]"
            >{{ labels[t.state]
            }}{{
              t.cancel_requested && t.state === "running" ? " · 正在取消" : ""
            }}</span
          >
        </div>
        <p class="path">{{ t.path }}</p>
        <small
          >{{ triggers[t.trigger] }} · 第 {{ t.attempt }} 次执行 · 创建
          {{ time(t.created_at) }}</small
        >
        <ScanProgress v-if="t.state === 'running'" :snapshot="t.result" :cancelling="t.cancel_requested" />
        <p v-else>{{ t.note || "等待执行，关闭页面不影响任务" }}</p>
        <small v-if="t.state==='queued' && Date.parse(t.available_at)>Date.now()">预计 {{time(t.available_at)}} 后重新领取</small>
 <p v-if="t.state === 'succeeded'">
          {{ t.result.sources }} 个来源 · {{ t.result.pages }} 页 ·
          {{ t.result.issues }} 项待复核 · 复用 {{ t.result.reused }} 个来源 · 重复 {{ t.result.duplicates ?? 0 }} 个 ·
          {{ ((t.result.scan_ms || 0) / 1000).toFixed(2) }} 秒
          <span v-if="t.result.cleaned"> · 已清理 {{ t.result.cleaned }} 条缺失记录</span>
        </p>
        <small v-if="t.started_at"
          >开始 {{ time(t.started_at) }} · 结束
          {{ time(t.finished_at) }}（北京时间）</small
        >
        <div class="management-actions">
          <button v-if="['queued','running','paused'].includes(t.state)" :disabled="busy||t.cancel_requested" @click="run(()=>action(t,t.state==='paused'?'resume':'pause'))">{{t.state==='paused'?'继续扫描':'暂停扫描'}}</button>
 <button v-if="['queued', 'running','paused'].includes(t.state)"
            class="danger"
            :disabled="busy || t.cancel_requested"
            @click="run(() => action(t, 'cancel'))"
          >
            取消任务</button
          ><button
            v-if="['failed', 'cancelled'].includes(t.state)"
            :disabled="busy"
            @click="run(() => action(t, 'retry'))"
          >
            重试任务
          </button>
        </div>
        <details>
          <summary>任务编号</summary>
          <code>{{ t.id }}</code>
        </details>
      </article>
      <p v-if="loaded && !tasks.length">当前条件下没有任务。</p>
      <div class="management-actions">
        <button
          :disabled="busy || page <= 1"
          @click="
            page--;
            run(load);
          "
        >
          上一页</button
        ><span>第 {{ page }} 页</span
        ><button
          :disabled="busy || page * 30 >= total"
          @click="
            page++;
            run(load);
          "
        >
          下一页
        </button>
      </div></template
    >
    <template v-if="tab === 'schedules'"
      ><p>
        每个目录独立设置15分钟至7天的扫描周期。停机期间错过的计划只补一次，不集中补跑。停用计划不会取消已创建任务。
      </p>
      <section v-for="s in schedules" :key="s.root_id" class="schedule-card">
        <h2>{{ s.name }}</h2>
        <p class="path">{{ s.path }}</p>
        <p>
          {{ s.enabled ? "已启用" : "未启用" }} · 每
          {{ s.interval_minutes }} 分钟 · 下次 {{ time(s.next_run_at) }}
        </p>
        <small>最近调度 {{ time(s.last_enqueued_at) }}（北京时间）</small>
        <form v-if="editing === s.root_id" @submit.prevent="run(() => save(s))">
          <label class="schedule-check"
            ><input type="checkbox" v-model="s.enabled" />启用计划扫描</label
          ><label
            >扫描间隔（分钟）<input
              aria-label="扫描间隔（分钟）"
              type="number"
              v-model.number="s.interval_minutes"
              min="15"
              max="10080"
              required
          /></label>
          <div class="management-actions">
            <button class="primary" :disabled="busy">保存计划</button
            ><button
              type="button"
              :disabled="busy"
              @click="
                editing = '';
                run(load);
              "
            >
              取消编辑
            </button>
          </div>
        </form>
        <button
          v-else
          :disabled="busy || !!editing"
          @click="editing = s.root_id"
        >
          编辑计划
        </button>
      </section>
      <p v-if="loaded && !schedules.length">暂无可配置的授权目录。</p></template
    >
  </div>
</template>
<style scoped>
.management {
  min-width: 0;
}
.management select {
  background: var(--bg);
  color: var(--ink);
  border: 1px solid var(--line);
  border-radius: 10px;
  padding: 10px;
  margin-top: 8px;
}
.management h2,
.management strong {
  overflow-wrap: anywhere;
  min-width: 0;
}
.management-heading > div {
  min-width: 0;
}
.management-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
.management-heading h1 {
  margin-bottom: 0;
}
.management-tabs,
.management-actions {
  display: flex;
  gap: 10px;
  align-items: center;
  flex-wrap: wrap;
  margin: 16px 0;
}
.management-stats {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  margin: 24px 0;
}
.management-stats > div {
  padding: 16px;
  border: 1px solid var(--line);
  border-radius: 14px;
}
.management-stats strong {
  display: block;
  font-size: 1.55rem;
}
.path,
code,
.task-card {
  overflow-wrap: anywhere;
}
.management-filters {
  display: grid;
  grid-template-columns: 1fr 2fr;
  gap: 12px;
  margin: 20px 0;
}
.management-filters label {
  min-width: 0;
}
.management-filters select {
  width: 100%;
  min-width: 0;
}
.task-card {
  padding: 20px 0;
  border-bottom: 1px solid var(--line);
}
.task-state {
  border: 1px solid var(--line);
  border-radius: 20px;
  padding: 4px 12px;
  font-size: 0.85rem;
}
.schedule-check {
  display: flex;
  align-items: center;
  gap: 10px;
}
.schedule-check input {
  width: auto;
}
.schedule-card > button {
  margin-top: 16px;
}
details {
  font-size: 0.8rem;
  margin-top: 12px;
}
summary {
  cursor: pointer;
}
form label {
  margin: 12px 0;
}
@media (max-width: 600px) {
  .management-stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .management-filters {
    grid-template-columns: 1fr;
  }
  .management-stats > div {
    padding: 12px;
  }
}
</style>
