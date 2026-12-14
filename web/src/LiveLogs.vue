<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from "vue";
import { ScrollText, Pause, Play, X } from "lucide-vue-next";
import { request, ApiError } from "./store";

type Entry = { category?:string; id: number; time: string; level: string; msg: string; note?: string; task_id?: string; trigger?: string; counts?: Record<string, number> };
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
const categories=['系统','扫描','登录','阅读','Komga','OPDS','PT','AI','OCR','通知']
const historyMode=ref(false),category=ref(''),from=ref(''),to=ref(''),days=ref(14),lost=ref(0),entries=ref<Entry[]>([]),loading=ref(false),message=ref(''),criteria=ref('')
const endpoint='operations/logs/history'
function params(){const p=new URLSearchParams({category:category.value,level:level.value,q:query.value});if(from.value)p.set('from',new Date(from.value).toISOString());if(to.value)p.set('to',new Date(to.value).toISOString());return p.toString()}
async function browse(older=false){if(loading.value)return;loading.value=true;message.value='';try{const p=older?criteria.value:params();const cursor=older?'&before='+entries.value.at(-1)?.id:'';const data=await request<{items:Entry[],days:number,lost:number}>(endpoint+'?'+p+cursor);if(!older)days.value=data.days;lost.value=data.lost;criteria.value=p;entries.value=data.items??[];if(!entries.value.length)message.value='没有匹配的日志'}catch(e){message.value=String(e);entries.value=[]}finally{loading.value=false}}
async function saveDays(){try{await request(endpoint,'PUT',{days:days.value});message.value='已保存，系统每小时清理一次'}catch(e){message.value=String(e)}}
function switchMode(){historyMode.value=!historyMode.value;if(historyMode.value)void browse();else void update()}
const filtered = computed(() => {
  if(historyMode.value)return entries.value;
  const word = query.value.trim().toLowerCase();
  return logs.value.filter(row => (!category.value||category.value===row.category)&& (!level.value || level.value === row.level) && (!word || [row.msg,row.note,row.task_id,detail(row)].join(" ").toLowerCase().includes(word)));
});
const clock = new Intl.DateTimeFormat("zh-CN", {month:"2-digit",day:"2-digit",hour:"2-digit",minute:"2-digit",second:"2-digit",hour12:false});
let epoch = "", last = 0, timer: number | undefined, busy = false, alive = true;
async function update() {
  if (!alive || busy || historyMode.value || paused.value || document.hidden) return;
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
          <small :class="{ live: !paused && status === '实时更新' }">{{ historyMode?'历史查询':paused ? '已暂停' : status }}</small>
          <button type="button" class="icon-button" aria-label="关闭实时日志" @click="dialog?.close()"><X :size="19"/></button>
        </div>
        <div class="controls"><button type="button" @click="switchMode">{{historyMode?'返回实时':'历史与导出'}}</button>
<select v-model="category" aria-label="日志分类"><option value="">全部分类</option><option v-for="item in categories" :key="item">{{item}}</option></select>
<template v-if="historyMode"><label>从 <input type="datetime-local" v-model="from"></label><label>至 <input type="datetime-local" v-model="to"></label>
<label>保留天数 <input type="number" min="1" max="90" v-model.number="days"></label><button @click="saveDays">保存期限</button><a :href="'/api/v1/'+endpoint+'?'+params()+'&download=1'" download>导出 JSON（最多 1 万条）</a><span v-if="lost">本进程未存入 {{lost}} 条</span><span role="status">{{message}}</span></template></div>
<div class="filters">
          <input type="search" v-model="query" placeholder="搜索内容或任务编号" aria-label="搜索日志" />
          <select v-model="level" aria-label="日志级别"><option value="">全部级别</option><option v-for="(name,key) in levels" :key="key" :value="key">{{ name }}</option></select>
          <button v-if="historyMode" :disabled="loading" @click="browse()">查询</button><button v-else type="button" :aria-pressed="paused" @click="toggle"><component :is="paused ? Play : Pause" :size="15"/>{{ paused ? '继续' : '暂停' }}</button>
        </div>
        <div class="entries" tabindex="0" aria-label="日志列表，最新在前">
          <div class="empty" v-if="!historyMode && !filtered.length">{{ logs.length ? '没有匹配的日志' : status === '连接中' ? '正在读取日志…' : '暂无日志，开始扫描后会在这里显示' }}</div>
          <div v-for="row in filtered" :key="row.id" class="entry">
            <div class="meta"><time :datetime="row.time">{{ clock.format(new Date(row.time)) }}</time><span :class="row.level">{{ levels[row.level] || row.level }}</span></div>
            <div class="content"><b>{{row.category}} · {{ row.msg }}</b><div v-if="row.note">{{ row.note }}</div><div v-if="row.counts || row.trigger">{{ detail(row) }}</div><code v-if="row.task_id">{{ row.task_id }}</code></div>
          </div>
        </div>
        <footer><template v-if="historyMode"><button :disabled="loading" @click="browse()">最新一页</button><button v-if="entries.length===300" :disabled="loading" @click="browse(true)">更早记录</button></template><template v-else>当前进程最近 300 条 · 最新在前</template><span>{{ filtered.length }} 条</span></footer>
      </div>
    </dialog>
  </Teleport>
</template>

<style scoped>
.controls{display:flex;flex-wrap:wrap;gap:8px;align-items:center;padding:4px 16px 12px;font-size:13px;overflow:auto;max-height:35%;flex-shrink:0}.controls select,.controls input{width:auto;max-width:100%}.controls input[type=number]{width:72px}.controls a{color:var(--accent)}.entries{min-height:80px}.panel{overflow:auto}.live-logs { position: fixed; inset: 0; margin: auto; padding: 0; border: 1px solid var(--line); border-radius: 18px; color: var(--ink); background: var(--card); width: min(790px, 95vw); max-width: 95vw; max-height: 94dvh; overflow: hidden; box-shadow: 0 20px 80px #11142b35; }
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
