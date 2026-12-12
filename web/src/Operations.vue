<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref, watch } from "vue";
import { request } from "./store";
type Diagnostics = {
  version: string; schema_version: number; uptime_seconds: number;
  platform: string; go_version: string; heap_bytes: number; heap_inuse_bytes: number;
  gc_cycles: number; goroutines: number; checked_at: string;
  database: {
    type: string; ready: boolean; address: string; name: string; pool_type: string;
    connections: number; busy: number; idle: number; maximum: number; usage_percent: number;
    max_lifetime_seconds: number; max_idle_seconds: number; wait_count: number; cancelled_acquire_count: number;
  };
  cache: {
    type: string; connected: boolean; fallback: boolean; note?: string; address?: string;
    database?: number; version?: string; memory_bytes: number; memory_limit_bytes: number;
    entries: number; memory_hits: number; disk_hits: number; redis_hits: number; redis_errors: number;
    misses: number; failures: number; disk_bytes: number; disk_entries: number; rendering: number;
    redis_memory_bytes?: number; redis_memory_limit_bytes?: number; keys?: number; clients?: number; uptime_seconds?: number;
  };
  queue: { queued?: number; running?: number; failed?: number };
  media: { available: boolean; node?: string; sharp?: string; libvips?: string; pdfjs?: string };
};
const data = ref<Diagnostics>(), busy = ref(false), error = ref("");
const autoRefresh = ref(false);
let timer: ReturnType<typeof setInterval> | undefined;
let disposed = false;
function bytes(n?: number) {
  if (n === undefined) return "暂不可用";
  if (n < 1048576) return `${(n / 1024).toFixed(1)} KiB`;
  return `${(n / 1048576).toFixed(1)} MiB`;
}
function duration(n?: number) {
  if (n === undefined) return "暂不可用";
  if (n >= 86400) return `${Math.floor(n / 86400)} 天 ${Math.floor(n % 86400 / 3600)} 小时`;
  if (n >= 3600) return `${Math.floor(n / 3600)} 小时 ${Math.floor(n % 3600 / 60)} 分钟`;
  return `${Math.floor(n / 60)} 分钟`;
}
const cacheUsage = computed(() => {
  const c = data.value?.cache;
  if (!c) return null;
  const used = c.type === "redis" ? c.redis_memory_bytes : c.memory_bytes;
  const limit = c.type === "redis" ? c.redis_memory_limit_bytes : c.memory_limit_bytes;
  return used !== undefined && limit ? Math.min(100, used * 100 / limit) : null;
});
const hitRate = computed(() => {
  const c = data.value?.cache;
  if (!c) return "—";
  const hits = c.memory_hits + c.disk_hits + c.redis_hits;
  return hits + c.misses ? `${(hits * 100 / (hits + c.misses)).toFixed(1)}%` : "暂无请求";
});
const alerts = computed(() => {
  if (!data.value) return [];
  const d = data.value, items: string[] = [];
  if (d.database.usage_percent >= 80) items.push("数据库连接池使用率较高，请关注请求量和慢查询。");
  if (d.cache.fallback) items.push("Redis 暂不可用，正在使用本机缓存，阅读服务继续可用。");
  if (!d.media.available) items.push("媒体引擎检查未通过，部分图片或 PDF 可能无法渲染。");
  if ((d.queue.failed ?? 0) > 0) items.push(`有 ${d.queue.failed} 条失败扫描记录，可前往扫描任务查看原因。`);
  return items;
});
async function load() {
  if (busy.value || disposed) return;
  busy.value = true; error.value = "";
  try {
    const result = await request<Diagnostics>("operations");
    if (!disposed) data.value = result;
  } catch (e) {
    if (!disposed) error.value = e instanceof Error ? e.message : "诊断暂不可用";
  } finally { busy.value = false; }
}
watch(autoRefresh, enabled => {
  if (timer) clearInterval(timer);
  timer = enabled ? setInterval(() => { if (!document.hidden) void load(); }, 30000) : undefined;
});
onMounted(load);
onBeforeUnmount(() => { disposed = true; if (timer) clearInterval(timer); });
</script>

<template>
  <section class="operations-diagnostics">
    <header class="monitor-heading">
      <div><h2>运行状态</h2><p>数据库、缓存与服务健康状态，仅系统管理员可见。</p></div>
      <div class="monitor-controls">
        <label><input v-model="autoRefresh" type="checkbox" /> 每 30 秒刷新</label>
        <button :disabled="busy" @click="load">{{ busy ? "检查中…" : "刷新状态" }}</button>
      </div>
    </header>
    <p v-if="error" class="monitor-notice" role="alert">{{ error }}<span v-if="data"> · 下方保留上次结果，不代表当前状态。</span></p>
    <template v-if="data">
      <p class="checked-at">最后检查：{{ new Date(data.checked_at).toLocaleString() }} · 累计指标自进程启动计数</p>
      <div v-if="alerts.length" class="monitor-notice" role="status"><p v-for="alert in alerts" :key="alert">{{ alert }}</p></div>
      <div class="infrastructure-grid">
        <article>
          <div class="card-heading"><h3>数据库 <span class="engine-badge">{{ data.database.type }}</span></h3><span class="state-badge">{{ data.database.ready ? "已连接" : "连接异常" }}</span></div>
          <div class="metric-row">
            <div class="gauge" :style="{ '--usage': `${data.database.usage_percent}%` }" role="img" :aria-label="`连接池使用率 ${data.database.usage_percent.toFixed(1)}%`"><strong>{{ data.database.usage_percent.toFixed(0) }}%</strong><small>连接池</small></div>
            <div class="metric"><span>使用中</span><strong>{{ data.database.busy }}</strong></div>
            <div class="metric"><span>空闲</span><strong>{{ data.database.idle }}</strong></div>
            <div class="metric"><span>连接上限</span><strong>{{ data.database.maximum }}</strong></div>
          </div>
          <dl class="detail-grid">
            <div><dt>地址</dt><dd>{{ data.database.address }}</dd></div><div><dt>数据库</dt><dd>{{ data.database.name }}</dd></div>
            <div><dt>池类型</dt><dd>{{ data.database.pool_type }}</dd></div><div><dt>当前连接</dt><dd>{{ data.database.connections }}</dd></div>
            <div><dt>连接最长寿命</dt><dd>{{ duration(data.database.max_lifetime_seconds) }}</dd></div><div><dt>最大空闲时长</dt><dd>{{ duration(data.database.max_idle_seconds) }}</dd></div>
            <div><dt>累计等待获取</dt><dd>{{ data.database.wait_count }}</dd></div><div><dt>累计取消获取</dt><dd>{{ data.database.cancelled_acquire_count }}</dd></div>
          </dl>
          <small>使用率为本应用占用连接数 / 连接池上限；迁移版本 {{ data.schema_version }}。</small>
        </article>
        <article>
          <div class="card-heading"><h3>缓存 <span class="engine-badge">{{ data.cache.type === "redis" ? "Redis" : "内存" }}</span></h3><span class="state-badge" :class="{ degraded: data.cache.fallback }">{{ data.cache.fallback ? "已回退本机" : data.cache.type === "redis" ? "已连接" : "运行中" }}</span></div>
          <div class="metric-row">
            <div class="gauge" :style="{ '--usage': `${cacheUsage ?? 0}%` }" role="img" :aria-label="cacheUsage === null ? '内存使用率不可计算' : `内存使用率 ${cacheUsage.toFixed(1)}%`"><strong>{{ cacheUsage === null ? "—" : `${cacheUsage.toFixed(0)}%` }}</strong><small>内存</small></div>
            <div class="metric"><span>{{ data.cache.type === "redis" ? "逻辑库键数" : "内存条目" }}</span><strong>{{ data.cache.type === "redis" ? (data.cache.keys ?? "—") : data.cache.entries }}</strong></div>
            <div class="metric"><span>{{ data.cache.type === "redis" ? "客户端" : "渲染中" }}</span><strong>{{ data.cache.type === "redis" ? (data.cache.clients ?? "—") : data.cache.rendering }}</strong></div>
            <div class="metric"><span>总命中率</span><strong>{{ hitRate }}</strong></div>
          </div>
          <dl class="detail-grid">
            <div><dt>地址</dt><dd>{{ data.cache.type === "redis" ? `${data.cache.address}/${data.cache.database}` : "当前服务进程" }}</dd></div>
            <div><dt>版本</dt><dd>{{ data.cache.type === "redis" ? (data.cache.version || "暂不可用") : "内置 LRU" }}</dd></div>
            <div><dt>已用内存</dt><dd>{{ bytes(data.cache.type === "redis" ? data.cache.redis_memory_bytes : data.cache.memory_bytes) }}</dd></div>
            <div><dt>内存上限</dt><dd>{{ data.cache.type === "redis" && data.cache.redis_memory_limit_bytes === 0 ? "Redis 未配置上限" : bytes(data.cache.type === "redis" ? data.cache.redis_memory_limit_bytes : data.cache.memory_limit_bytes) }}</dd></div>
            <div><dt>本机图片缓存</dt><dd>{{ bytes(data.cache.disk_bytes) }} · {{ data.cache.disk_entries }} 张</dd></div>
            <div><dt>运行时长</dt><dd>{{ duration(data.cache.type === "redis" ? data.cache.uptime_seconds : data.uptime_seconds) }}</dd></div>
          </dl>
          <small>{{ data.cache.note || "内存缓存与磁盘图片缓存独立管理，重启不影响数据库中的阅读记录。" }}</small>
        </article>
      </div>
      <div class="diagnostic-grid">
        <article><h3>服务</h3><p>ComicShelf {{ data.version }}</p><p>{{ data.platform }} · {{ data.go_version }}</p><p>运行 {{ duration(data.uptime_seconds) }}</p><p>Go 堆内存 {{ bytes(data.heap_bytes) }} · {{ data.goroutines }} 个协程</p><p>累计 GC {{ data.gc_cycles }} 次</p><small>堆内存不包含媒体子进程。</small></article>
        <article><h3>缓存请求 · 累计</h3><dl class="detail-grid"><div><dt>内存命中</dt><dd>{{ data.cache.memory_hits }}</dd></div><div><dt>磁盘命中</dt><dd>{{ data.cache.disk_hits }}</dd></div><div><dt>Redis 命中</dt><dd>{{ data.cache.redis_hits }}</dd></div><div><dt>重新渲染</dt><dd>{{ data.cache.misses }}</dd></div><div><dt>渲染失败</dt><dd>{{ data.cache.failures }}</dd></div><div><dt>Redis 回退次数</dt><dd>{{ data.cache.redis_errors }}</dd></div></dl><small>命中率统计本服务实例三层图片缓存，不包含浏览器缓存。</small></article>
        <article><h3>扫描队列</h3><p>等待执行 {{ data.queue.queued ?? "暂不可用" }}</p><p>运行中 {{ data.queue.running ?? "暂不可用" }}</p><p>失败记录 {{ data.queue.failed ?? "暂不可用" }}</p><small>失败记录为保留的历史任务，重试状态请到扫描任务查看。</small></article>
        <article><h3>媒体引擎</h3><p>{{ data.media.available ? "图片处理检查通过" : "媒体引擎不可用，请检查部署依赖" }}</p><template v-if="data.media.available"><p>Node {{ data.media.node }}</p><p>Sharp {{ data.media.sharp }} · libvips {{ data.media.libvips }}</p><p>PDF.js {{ data.media.pdfjs }}</p></template></article>
      </div>
    </template>
    <article class="backup-guide"><h3>备份与恢复</h3><p>使用 comicshelf-ops 工具制作加密数据库备份。备份包含账号、配置、阅读进度、作品资料和 PT 凭据，不包含漫画源文件；图片缓存可重新生成。</p><p>备份密钥需要独立妥善保管，丢失后无法恢复。恢复仅允许写入单独的空数据库；完成后先核对数据、资源库路径及计划任务，再切换应用连接。</p><p>健康检查：<code>/live</code> 检查进程，<code>/health</code> 检查数据库就绪状态。</p></article>
  </section>
</template>

<style scoped>
.operations-diagnostics { min-width: 0; }
.monitor-heading, .monitor-controls, .card-heading { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.monitor-controls label { display: flex; align-items: center; gap: 8px; min-height: 44px; }
.monitor-controls input { width: 18px; height: 18px; }
.infrastructure-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; margin: 18px 0; }
.diagnostic-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 230px), 1fr)); gap: 16px; margin: 18px 0; }
article { min-width: 0; border: 1px solid var(--line); border-radius: 16px; padding: 18px; overflow-wrap: anywhere; background: color-mix(in srgb, var(--card) 90%, transparent); }
h3 { font-size: 16px; font-weight: 700; margin: 0; }
p { margin: 10px 0; }
small, dt, .metric span, .checked-at { opacity: .72; font-size: 12px; }
.engine-badge, .state-badge { display: inline-block; border-radius: 6px; padding: 4px 7px; font-size: 11px; background: color-mix(in srgb, currentColor 9%, transparent); }
.state-badge.degraded, .monitor-notice { border: 1px solid var(--line); background: color-mix(in srgb, var(--card) 95%, transparent); }
.monitor-notice { padding: 10px 16px; border-radius: 12px; }
.metric-row { display: grid; grid-template-columns: 84px repeat(3, minmax(0, 1fr)); align-items: center; gap: 12px; margin: 20px 0; }
.metric { display: grid; gap: 8px; }
.metric strong { font-size: clamp(16px, 1.6vw, 23px); font-variant-numeric: tabular-nums; }
.gauge { --usage: 0%; position: relative; width: 80px; height: 80px; display: flex; flex-direction: column; align-items: center; justify-content: center; border-radius: 50%; background: conic-gradient(currentColor var(--usage), var(--line) 0); isolation: isolate; }
.gauge::before { content: ""; position: absolute; inset: 5px; border-radius: 50%; background: var(--card); z-index: -1; }
.gauge small { font-size: 10px; margin-top: 3px; }
.detail-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px 18px; margin: 16px 0; }
.detail-grid div { min-width: 0; }
dd { margin: 4px 0 0; font-size: 13px; font-variant-numeric: tabular-nums; }
@media (max-width: 1050px) { .infrastructure-grid { grid-template-columns: 1fr; } }
@media (max-width: 540px) { article { padding: 14px; } .monitor-controls { width: 100%; } .monitor-controls button { flex: 1; min-height: 44px; } .metric-row { grid-template-columns: 68px repeat(3, minmax(0, 1fr)); gap: 8px; } .gauge { width: 64px; height: 64px; } .metric strong { font-size: 16px; } }
</style>
