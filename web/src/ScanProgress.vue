<script lang="ts">
export type ScanSnapshot = {
  task_id?:string; available_at?:string; mode?:'quick'|'standard'|'deep'; volume?:number;bytes_done?:number;speed?:number;issues?:number;reused?:number;verified?:number;duplicates?:number;
 files?: number;
  batches?: number;
  saved?: number;
  hashed_bytes?: number;
  processed?: number;
  total_sources?: number;
  elapsed_seconds?: number;
  cancelling?: boolean;
};
</script>

<script setup lang="ts">
import { computed } from "vue";
const props = defineProps<{ snapshot?: ScanSnapshot | null; cancelling?: boolean }>();
const total = computed(() => props.snapshot?.total_sources ?? 0);
const done = computed(() => props.snapshot?.processed ?? 0);
const stage = computed(() => {
  if (props.cancelling || props.snapshot?.cancelling) return "正在取消";
  if (!total.value) return props.snapshot?.files == null ? "准备扫描" : "统计目录";
  return done.value < total.value ? "解析漫画" : "提交索引";
});
const percent = computed(() => stage.value === "解析漫画"
  ? Math.floor(done.value * 100 / total.value) : undefined);
const elapsed = computed(() => {
  const sec = props.snapshot?.elapsed_seconds ?? 0;
  return sec < 60 ? `${sec} 秒` : `${Math.floor(sec / 60)} 分 ${sec % 60} 秒`;
});
</script>

<template>
  <div class="scan-meter">
    <div class="scan-line">
      <b>{{ stage }}</b>
      <span v-if="total">{{ done.toLocaleString() }} / {{ total.toLocaleString() }} 个来源</span>
      <b v-if="percent != null" class="scan-percent">{{ percent }}%</b>
    </div>
    <div class="scan-track" role="progressbar" :aria-label="stage" :aria-valuenow="percent" aria-valuemin="0" aria-valuemax="100">
      <div :class="{ moving: percent == null }" :style="percent == null ? {} : { width: `${percent}%` }" />
    </div>
    <div v-if="snapshot?.files != null" class="scan-line details">
      <span>已检查 {{ snapshot.files.toLocaleString() }} 个文件</span>
      <span v-if="snapshot.batches">已保存 {{ snapshot.batches }} 批 · {{ snapshot.saved }} 个来源</span>
      <span v-if="snapshot.hashed_bytes">已校验 {{ snapshot.hashed_bytes >= 1073741824 ? `${(snapshot.hashed_bytes / 1073741824).toFixed(2)} GiB` : `${(snapshot.hashed_bytes / 1048576).toFixed(1)} MiB` }}</span>
      <span v-if="snapshot.mode">{{({quick:'快速',standard:'标准',deep:'深度'})[snapshot.mode]}}扫描 · 复用 {{snapshot.reused}} · 异常 {{snapshot.issues}}</span>
 <span v-if="snapshot.volume">来源容量 {{((snapshot.bytes_done||0)/1073741824).toFixed(2)}} / {{(snapshot.volume/1073741824).toFixed(2)}} GiB</span>
 <span v-if="snapshot.mode && snapshot.mode!=='quick'">哈希读取 {{((snapshot.speed||0)/1048576).toFixed(1)}} MiB/s</span><span v-if="snapshot.verified">已试读 {{snapshot.verified}} 页</span>
 <span>耗时 {{ elapsed }}</span><span v-if="done && done<total && snapshot.elapsed_seconds">按来源估算还需约 {{Math.ceil((total-done)*snapshot.elapsed_seconds/done/60)}} 分钟</span>
    </div>
  </div>
</template>

<style scoped>
.scan-meter { margin: 14px 0; font-size: 14px; font-variant-numeric: tabular-nums; }
.scan-line { display: flex; flex-wrap: wrap; gap: 4px 12px; align-items: baseline; }
.scan-percent { margin-left: auto; color: var(--brand, var(--accent)); }
.scan-track { height: 7px; overflow: hidden; border-radius: 10px; margin: 9px 0; background: color-mix(in srgb, currentColor 12%, transparent); }
.scan-track > div { height: 100%; background: var(--brand, var(--accent)); border-radius: inherit; transition: width .35s ease; }
.moving { width: 35%; animation: sweep 1.6s ease-in-out infinite alternate; }
.details { justify-content: space-between; font-size: 13px; opacity: .8; }
@keyframes sweep { to { transform: translateX(185%); } }
@media (prefers-reduced-motion: reduce) { .moving { animation: none; } .scan-track > div { transition: none; } }
</style>
