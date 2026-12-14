<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from "vue";
import { ScrollText, Pause, Play, X } from "lucide-vue-next";
import { request, ApiError } from "./store";

type Entry = { id: number; time: string; level: string; msg: string; note?: string; task_id?: string; trigger?: string; counts?: Record<string, number> };
type Page = { epoch: string; last: number; reset: boolean; items: Entry[] };
const emit = defineEmits<{ close: [] }>();
const dialog = ref<HTMLDialogElement>();
const logs = ref<Entry[]>([]), paused = ref(false), level = ref(""), query = ref("");
const status = ref("连接中");
const levels: Record<string, string> = { INFO: "信息", WARN: "警告", ERROR: "错误" };
const triggers: Record<string,string> = { manual:"手动", retry:"重试", schedule:"定时", watch:"目录监听", pt:"PT 入库" };
const labels: Record<string,string> = { files:"文件",sources:"来源",total_sources:"来源总数",pages:"页数",issues:"待复核",reused:"复用",batches:"批次",saved:"已保存",attempt:"执行次数" };
function detail(row: Entry) {
  return [triggers[row.trigger ?? ""], ...Object.entries(row.counts ?? {}).map(([key,n]) => {
    if (key === "elapsed_ms") return `耗时 ${(n/1000).toFixed(1)} 秒`;
    if (key === "hashed_bytes") return `已校验 ${(n/1048576).toFixed(1)} MiB`;
    return `${labels[key] ?? key} ${n.toLocaleString()}`;
  })].filter(Boolean).join(" · ");
}
const filtered = computed(() => {
  const word = query.value.trim().toLowerCase();
  return logs.value.filter(row => (!level.value || level.value === row.level) && (!word || [row.msg,row.note,row.task_id,detail(row)].join(" ").toLowerCase().includes(word)));
});
const clock = new Intl.DateTimeFormat("zh-CN", {month:"2-digit",day:"2-digit",hour:"2-digit",minute:"2-digit",second:"2-digit",hour12:false});
let epoch = "", last = 0, timer: number | undefined, busy = false, alive = true;
async function update() {
  if (!alive || busy || paused.value || document.hidden) return;
  busy = true;
  try {
    const data = await request<Page>(`operations/logs?epoch=${encodeURIComponent(epoch)}&after=${last}`);
    if (!alive || paused.value) return;
    if (data.reset || data.items.length) logs.value = data.items.reverse().concat(data.reset ? [] : logs.value).slice(0,300);
    epoch = data.epoch; last = data.last; status.value = "实时更新";
  } catch (e) {
    if (!alive) return;
    if (e instanceof ApiError && [401,403].includes(e.status)) { logs.value = []; dialog.value?.close(); return; }
    status.value = "连接中断，正在重试";
  } finally { busy = false; }
}
function toggle() { paused.value = !paused.value; if (!paused.value) void update(); }
onMounted(() => {
  dialog.value?.showModal(); void update();
  timer = window.setInterval(update,2000);
  document.addEventListener("visibilitychange",update);
});
onBeforeUnmount(() => { alive = false; window.clearInterval(timer); document.removeEventListener("visibilitychange",update); });
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" class="live-logs" aria-labelledby="log-title" @close="emit('close')" @click.self="dialog?.close()">
      <div class="panel">
        <div class="bar">
          <ScrollText :size="21"/><strong id="log-title">实时日志</strong>
          <small :class="{ live: !paused && status === '实时更新' }">{{ paused ? '已暂停' : status }}</small>
          <button type="button" class="icon-button" aria-label="关闭实时日志" @click="dialog?.close()"><X :size="19"/></button>
        </div>
        <div class="filters">
          <input type="search" v-model="query" placeholder="搜索内容或任务编号" aria-label="搜索日志" />
          <select v-model="level" aria-label="日志级别"><option value="">全部级别</option><option v-for="(name,key) in levels" :key="key" :value="key">{{ name }}</option></select>
          <button type="button" :aria-pressed="paused" @click="toggle"><component :is="paused ? Play : Pause" :size="15"/>{{ paused ? '继续' : '暂停' }}</button>
        </div>
        <div class="entries" tabindex="0" aria-label="日志列表，最新在前">
          <div class="empty" v-if="!filtered.length">{{ logs.length ? '没有匹配的日志' : status === '连接中' ? '正在读取日志…' : '暂无日志，开始扫描后会在这里显示' }}</div>
          <div v-for="row in filtered" :key="row.id" class="entry">
            <div class="meta"><time :datetime="row.time">{{ clock.format(new Date(row.time)) }}</time><span :class="row.level">{{ levels[row.level] || row.level }}</span></div>
            <div class="content"><b>{{ row.msg }}</b><div v-if="row.note">{{ row.note }}</div><div v-if="row.counts || row.trigger">{{ detail(row) }}</div><code v-if="row.task_id">{{ row.task_id }}</code></div>
          </div>
        </div>
        <footer>启动与扫描 · 当前进程最近 300 条 · 最新在前<span>{{ filtered.length }} 条</span></footer>
      </div>
    </dialog>
  </Teleport>
</template>

<style scoped>
.live-logs { position: fixed; inset: 0; margin: auto; padding: 0; border: 1px solid var(--line); border-radius: 18px; color: var(--ink); background: var(--card); width: min(790px, 95vw); max-width: 95vw; max-height: 94dvh; overflow: hidden; box-shadow: 0 20px 80px #11142b35; }
.live-logs::backdrop { background: rgb(12 15 38 / .43); }
.panel { display: flex; flex-direction: column; height: min(660px, 88dvh); }
.bar, .filters, footer, .meta { display:flex; align-items:center; gap:10px; }
.bar { padding: 15px 20px 10px; font-size: 17px; }
.bar button, footer span { margin-left: auto; }
.bar small, footer, .meta, code { color: var(--muted); font-size: 12px; }
.live { color: light-dark(#11774d,#70dfae) !important; }
.live::before { content:''; display:inline-block; width:7px; height:7px; background:currentColor; border-radius:50%; margin-right:6px; }
.filters { padding: 0 20px 14px; display:grid; grid-template-columns:minmax(0,1fr) auto auto; }
.filters input, .filters select { width:100%; min-width:0; font-size:14px; }
.filters button { display:inline-flex; align-items:center; justify-content:center; gap:5px; white-space:nowrap; }
.entries { overflow:auto; overscroll-behavior:contain; flex:1; border-block:1px solid var(--line); }
.entry { display:grid; grid-template-columns: 165px minmax(0,1fr); gap:12px; padding:13px 20px; font-size:13px; line-height:1.65; }
.entry + .entry { border-top:1px solid var(--line); }
.meta { align-self:start; font-variant-numeric:tabular-nums; }
.meta span { font-weight:600; color:var(--accent); }
.meta .WARN { color:light-dark(#925900,#ffca77); }
.meta .ERROR { color:light-dark(#b72842,#ff8794); }
.content { overflow-wrap:anywhere; color:var(--muted); }
.content b { color:var(--ink); font-size:14px; }
code { user-select:all; }
.empty { text-align:center; padding:45px 10px; color:var(--muted); }
footer { padding:12px 20px; }
@media(max-width:580px){ .entry { grid-template-columns:1fr; gap:4px; } .filters { grid-template-columns:1fr auto; } .filters input { grid-column:1/-1; } .entry,.filters,.bar,footer { padding-inline:14px; } footer { font-size:11px; } }
</style>
