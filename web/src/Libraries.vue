<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import {
  FolderPlus,
  RefreshCw,
  FolderOpen,
  ShieldCheck,
} from "lucide-vue-next";
import { request, ApiError, useAdmin } from "./store";
import SourceCover from "./SourceCover.vue";
import Catalog from "./Catalog.vue";
import DirectoryPicker from "./DirectoryPicker.vue";
import ScanProgress, { type ScanSnapshot } from "./ScanProgress.vue";
type Library = {
  id: string;
  name: string;
  path: string;
  total: number;
  issues: number;
  missing: number;
  pages: number;
  status: string;
  scanned_at: string | null;
  scan_ms: number;
  reused: number;
  scan_note: string;
  scan_progress?: ScanSnapshot | null;
};
type Source = {
  id: string;
  path: string;
  format: string;
  pages: number;
  parts: number;
  issue: string;
  missing: boolean;
  missing_since: string | null;
};
type Schedule = {
  root_id: string;
  enabled: boolean;
  interval_minutes: number;
  watch_enabled: boolean;
  watch_state: "off" | "starting" | "active" | "retry";
  hide_missing: boolean;
  auto_cleanup: boolean;
  retention_days: number;
  revision: number;
  next_run_at: string | null;
  last_enqueued_at: string | null;
};
const watchLabels = { off: "已关闭", starting: "启动中", active: "监听中", retry: "连接异常，正在重试" };
const schedules = ref<Schedule[]>([]);
const scheduleDraft = ref<Schedule | null>(null);
const scheduleNotice = ref("");
const scheduleMap = computed(() =>
  Object.fromEntries(schedules.value.map((s) => [s.root_id, s])),
);
const scheduleTime = (value: string | null | undefined) =>
  value
    ? new Date(value).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai" })
    : "—";
const intervalText = (minutes: number) =>
  minutes % 1440 === 0
    ? `${minutes / 1440} 天`
    : minutes % 60 === 0
      ? `${minutes / 60} 小时`
      : `${minutes} 分钟`;
function editSchedule(id: string) {
  const saved = scheduleMap.value[id];
  if (saved) scheduleDraft.value = { ...saved };
  scheduleNotice.value = "";
}
async function saveSchedule() {
  const draft = scheduleDraft.value;
  if (!draft) return;
  await request(`schedules/${draft.root_id}`, "PUT", {
    enabled: draft.enabled,
    interval_minutes: draft.interval_minutes,
    watch_enabled: draft.watch_enabled,
    hide_missing: draft.hide_missing,
    ...(admin.isAdmin ? {
      auto_cleanup: draft.auto_cleanup,
      retention_days: draft.retention_days,
    } : {}),
    revision: draft.revision,
  });
  scheduleDraft.value = null;
  scheduleNotice.value = "扫描设置已保存";
  await load();
}
const labels: Record<string, string> = {
  paused:"已暂停",queued: "等待扫描队列",
  new: "等待首次扫描",
  running: "扫描中…",
  cancelled: "已取消，保留上次索引",
  ready: "扫描完成",
  offline: "目录不可用，已保留原索引",
  empty: "未发现来源，已保留原索引",
  failed: "扫描中断，已保留原索引，请重试",
};
const props = defineProps<{ initialRoot?: string }>();
const onlyIssues = ref(!!props.initialRoot);
const admin = useAdmin(),
  roots = ref<Library[]>([]),
  sources = ref<Source[]>([]),
  active = ref(props.initialRoot || ""),
  name = ref(""),
  path = ref(""),
  error = ref(""),
  busy = ref(false),
  adding = ref(false),
  filter = ref(""),
  loaded = ref(false);
const mode = ref<"series" | "covers" | "list">(
  props.initialRoot ? "list" : "series",
);
const serial = ref(0);
const running = computed(() =>
  roots.value.some((x) => ["queued", "running","paused"].includes(x.status)),
);
const visible = computed(() =>
  sources.value.filter(
    (s) =>
      s.path.toLowerCase().includes(filter.value.toLowerCase()) &&
      (!onlyIssues.value || s.missing || !!s.issue),
  ),
);
let timer: number | undefined,
  alive = true;
onUnmounted(() => {
  alive = false;
  clearTimeout(timer);
});
async function act(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  clearTimeout(timer);
  try {
    await fn();
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      admin.$reset();
      admin.page = "login";
    }
    error.value = e instanceof ApiError ? e.message : "连接失败，请刷新重试";
  } finally {
    busy.value = false;
    if (alive && (running.value || schedules.value.some(s => s.watch_enabled || s.enabled))) {
      const fast = running.value || schedules.value.some(s => s.watch_state === "starting");
      timer = window.setTimeout(() => act(() => load(true)), fast ? 1800 : 15000);
    }
  }
}
async function load(poll = false) {
  const previous = roots.value.find(r => r.id === active.value);
  const [libraries, plans] = await Promise.all([
    request<Library[]>("libraries"),
    request<Schedule[]>("schedules"),
  ]);
  roots.value = libraries || [];
  schedules.value = plans || [];
  if (!loaded.value) adding.value = !roots.value.length;
  loaded.value = true;
  const current = roots.value.find(r => r.id === active.value);
  if (active.value && (!poll || previous?.scanned_at !== current?.scanned_at || previous?.status !== current?.status)
      && !["queued", "running","paused"].includes(current?.status ?? "")) await details(active.value);
}
async function create() {
  await request("libraries", "POST", { name: name.value, path: path.value });
  name.value = path.value = "";
  adding.value = false;
  await load();
}
function confirmCleanup(root: Library) {
  if (window.confirm(`重新扫描「${root.name}」并清理仍缺失的 ${root.missing} 条记录？\n本次忽略保留期限。不会删除漫画文件、收藏、书签或阅读进度。`)) {
    void act(() => scan(root.id, true));
  }
}
async function scan(id: string, cleanup = false) {
  await request(`libraries/${id}/scan${cleanup ? '?cleanup=missing' : ''}`, "POST", {});
  scheduleNotice.value = cleanup ? "已提交复核扫描，成功后清理仍然缺失的记录。" : "";
  active.value = id;
  sources.value = [];
  filter.value = "";
  await load();
}
async function details(id: string) {
  if (active.value !== id) filter.value = "";
  serial.value++;
  sources.value = (await request<Source[]>(`libraries/${id}/sources`)) || [];
  active.value = id;
}
act(load);
</script>
<template>
  <div class="flex justify-between items-center flex-wrap gap-3">
    <h1>资源库</h1>
    <div class="flex gap-4">
      <button aria-label="刷新" :disabled="busy" @click="act(load)">
        <RefreshCw :size="17" /></button
      ><button
        v-if="admin.isAdmin"
        class="primary flex gap-2 items-center"
        @click="adding = !adding"
      >
        <FolderPlus :size="18" />{{ adding ? "收起" : "添加目录" }}
      </button>
    </div>
  </div>
  <p class="flex items-center gap-2 mt-2">
    <ShieldCheck :size="17" />仅索引文件，源目录保持只读。
  </p>
  <form v-if="adding && admin.isAdmin" @submit.prevent="act(create)">
    <label
      >资源库名称<input
        v-model.trim="name"
        required
        maxlength="60"
        placeholder="例如 日本漫画"
    /></label>
    <p>使用已有名称即可为该库添加另一个目录。</p>
    <DirectoryPicker v-model="path" />
    <p>选择服务器可访问的文件夹，添加后可手动扫描。</p>
    <button :disabled="busy || !path" class="primary mt-5">添加到资源库</button>
  </form>
  <p role="alert" v-if="error">{{ error }}</p>
  <p role="status" v-if="scheduleNotice">{{ scheduleNotice }}</p>
  <p v-if="!loaded && busy">正在读取资源库…</p>
  <section v-for="r in roots" :key="r.id">
    <div class="flex gap-3 items-center">
      <FolderOpen /><strong class="break-all text-lg">{{ r.name }}</strong
      ><small class="ml-auto">{{ labels[r.status] }}</small>
    </div>
    <p class="break-all mt-1">{{ r.path }}</p>
    <ScanProgress v-if="r.status === 'running'" :snapshot="r.scan_progress" />
    <p v-else-if="r.status === 'queued' && r.scan_progress?.available_at && Date.parse(r.scan_progress.available_at)>Date.now()">等待恢复，预计 {{ scheduleTime(r.scan_progress.available_at) }} 后重试</p>
    <p v-else-if="r.scan_note && r.status !== 'queued'">{{ r.scan_note }}</p>
    <p v-if="r.scan_ms && r.status === 'ready'">
      本次耗时 {{ (r.scan_ms / 1000).toFixed(2) }} 秒 · 复用
      {{ r.reused }} 个来源
    </p>
    <button class="mt-3" v-if="r.scan_progress?.task_id" :disabled="busy || r.scan_progress.cancelling" @click="act(async()=>{await request(`tasks/${r.scan_progress?.task_id}/${r.status==='paused'?'resume':'pause'}`,'POST',{});await load()})">{{r.status==='paused'?'继续扫描':'暂停扫描'}}</button>
 <button class="danger mt-3"
      v-if="['queued', 'running','paused'].includes(r.status)"
      :disabled="busy"
      @click="
        act(async () => {
          await request(`libraries/${r.id}/cancel`, 'POST', {});
          await load();
        })
      "
    >
      取消扫描
    </button>
    <div class="grid grid-cols-2 sm:grid-cols-4 gap-3 my-6">
      <div
        v-for="[label, value] in [
          ['来源', r.total],
          ['已知页数', r.pages],
          ['待复核', r.issues],
          ['缺失', r.missing],
        ]"
        :key="label"
      >
        <p>{{ label }}</p>
        <strong class="text-2xl">{{ value }}</strong>
      </div>
    </div>
    <div class="flex items-center flex-wrap gap-4">
      <small class="mr-auto">{{
        r.scanned_at
          ? new Date(r.scanned_at).toLocaleString("zh-CN")
          : "暂无成功扫描"
      }}</small
      ><button
        :disabled="busy"
        @click="active === r.id ? (active = '') : act(() => details(r.id))"
      >
        {{ active === r.id ? "收起明细" : "查看明细" }}</button
      ><button
        class="primary"
        :disabled="['queued', 'running','paused'].includes(r.status) || busy"
        @click="act(() => scan(r.id))"
      >
        {{
          r.status === "paused" ? "已暂停" : r.status === "queued"
            ? "已加入队列"
            : r.status === "running"
              ? "扫描中…"
              : "扫描目录"
        }}
      </button>
    </div>
    <div v-if="scheduleMap[r.id]" class="library-schedule">
      <div class="schedule-summary">
        <div>
          <strong>实时监听</strong>
          <span>{{ watchLabels[scheduleMap[r.id]!.watch_state] }}</span>
          <strong>定时同步</strong
          ><span>{{
            scheduleMap[r.id]?.enabled
              ? "每 " + intervalText(scheduleMap[r.id]!.interval_minutes)
              : "已关闭"
          }}</span>
          <small v-if="scheduleMap[r.id]?.enabled"
            >下次执行
            {{
              scheduleTime(scheduleMap[r.id]?.next_run_at)
            }}（北京时间）</small
          >
        </div>
        <button
          type="button"
          :disabled="busy"
          :aria-expanded="scheduleDraft?.root_id === r.id"
          @click="
            scheduleDraft?.root_id === r.id
              ? (scheduleDraft = null)
              : editSchedule(r.id)
          "
        >
          {{ scheduleDraft?.root_id === r.id ? "收起设置" : "扫描设置" }}
        </button>
      </div>
      <form
        v-if="scheduleDraft?.root_id === r.id"
        class="schedule-editor"
        @submit.prevent="act(saveSchedule)"
      >
        <label class="schedule-toggle">
          <input type="checkbox" v-model="scheduleDraft.watch_enabled" :disabled="busy" />实时监听文件变化
        </label>
        <p>启动、重连或文件变化后自动扫描。连续变化会合并处理。NAS 或容器挂载可能漏报，建议同时开启定时同步。</p>
        <label class="schedule-toggle">
          <input type="checkbox" v-model="scheduleDraft.enabled" :disabled="busy" />定时同步
        </label>
        <label
          >扫描间隔（分钟）<input
            type="number"
            v-model.number="scheduleDraft.interval_minutes"
            min="15"
            max="10080"
            step="1"
            required
            :disabled="busy"
        /></label>
        <p>
          支持 15 分钟至 7 天。停机错过的计划只补一次。关闭监听或定时同步后，已创建的任务会继续执行。
        </p>
        <small
          >最近调度
          {{
            scheduleTime(scheduleMap[r.id]?.last_enqueued_at)
          }}（北京时间）</small
        >
        <h3 class="mt-4 font-semibold">缺失文件处理</h3>
        <label class="schedule-toggle">
          <input type="checkbox" v-model="scheduleDraft.hide_missing" :disabled="busy" />自动隐藏缺失漫画
        </label>
        <p>扫描后隐藏缺失卷册。整部作品都缺失时从书架隐藏。全局搜索始终只显示有文件的作品。</p>
        <template v-if="admin.isAdmin">
          <label class="schedule-toggle">
            <input type="checkbox" v-model="scheduleDraft.auto_cleanup" :disabled="busy"
              @change="scheduleDraft.auto_cleanup && !scheduleDraft.retention_days && (scheduleDraft.retention_days = 30)" />自动清理缺失记录
          </label>
          <label>缺失记录保留时间
            <select v-model.number="scheduleDraft.retention_days" :disabled="busy || !scheduleDraft.auto_cleanup"
              @change="!scheduleDraft.retention_days && (scheduleDraft.auto_cleanup = false)">
              <option :value="0">永久保留</option>
              <option v-for="days in [7, 30, 90]" :key="days" :value="days">{{ days }} 天</option>
            </select>
          </label>
          <p>从首次发现缺失起计时，到期后在下一次成功扫描时清理。目录为空、离线或扫描失败时保留索引。清理不删除文件、收藏、书签或阅读进度。</p>
        </template>
        <div class="schedule-buttons">
          <button class="primary" :disabled="busy">保存设置</button
          ><button type="button" :disabled="busy" @click="scheduleDraft = null">
            取消
          </button>
        </div>
      </form>
      <div v-if="admin.isAdmin && r.missing > 0" class="action-row mt-3">
        <button type="button" :disabled="busy || ['running','queued','paused'].includes(r.status)"
          @click="confirmCleanup(r)">复核并清理缺失记录（{{ r.missing }}）</button>
      </div>
    </div>
    <div v-if="active === r.id && r.status !== 'running'" class="mt-6">
      <label v-if="mode !== 'series'" class="flex items-center gap-2"
        ><input
          type="checkbox"
          v-model="onlyIssues"
          style="width: auto"
        />仅显示异常或缺失来源</label
      >
      <input
        v-if="mode !== 'series'"
        v-model="filter"
        placeholder="按相对路径筛选"
        aria-label="筛选来源"
      />
      <div class="flex items-center justify-between gap-2 my-4">
        <small>{{
          mode === "series" ? "按作品归类" : visible.length + " 个来源"
        }}</small>
        <div role="group" aria-label="展示方式" class="flex flex-wrap gap-1">
          <button
            class="rounded-lg px-3 py-1"
            :class="{ selected: mode === 'series' }"
            :aria-pressed="mode === 'series'"
            @click="mode = 'series'"
          >
            作品
          </button>
          <button
            class="rounded-lg px-3 py-1"
            :aria-pressed="mode === 'covers'"
            :class="{ selected: mode === 'covers' }"
            @click="mode = 'covers'"
          >
            封面</button
          ><button
            class="rounded-lg px-3 py-1"
            :aria-pressed="mode === 'list'"
            :class="{ selected: mode === 'list' }"
            @click="mode = 'list'"
          >
            列表
          </button>
        </div>
      </div>
      <Catalog
        v-if="mode === 'series'"
        :root="r.id"
        :key="r.id + serial"
        :revision="r.scanned_at"
        @rescan="act(() => scan(r.id))"
      />
      <div
        v-else
        :class="mode === 'covers' ? 'cover-grid' : 'max-h-96 overflow-auto'"
      >
        <p v-if="!visible.length">暂无匹配来源</p>
        <article v-for="s in visible" :key="s.id" class="py-3 break-all">
          <SourceCover
            v-if="mode === 'covers'"
            :key="s.id + (r.scanned_at || '')"
            :id="s.id"
            :format="s.format"
            :pages="s.format === 'EPUB' ? s.parts : s.pages"
            :missing="s.missing"
            :revision="r.scanned_at"
          />
          <strong
            :title="s.path"
            :class="{ 'mt-3 line-clamp-2': mode === 'covers' }"
            >{{ s.path === "." ? "根目录图片" : s.path }}</strong
          >
          <p>
            {{ s.format }} ·
            {{
              s.format === "EPUB" ? s.parts + " 个书脊条目" : s.pages + " 页"
            }}
            <span v-if="s.missing"> · 缺失于 {{ scheduleTime(s.missing_since) }}</span> {{ s.issue }}
          </p>
        </article>
      </div>
    </div>
  </section>
</template>
<style scoped>
.library-schedule {
  margin-top: 20px;
  border-top: 1px solid var(--line);
  padding-top: 16px;
}
.schedule-summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}
.schedule-summary > div {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  min-width: 0;
}
.schedule-summary span {
  color: var(--brand);
  background: var(--tint);
  padding: 4px 10px;
  border-radius: 6px;
  font-size: 13px;
}
.schedule-summary small {
  flex-basis: 100%;
  color: var(--muted);
}
.schedule-summary button,
.schedule-buttons button {
  min-height: 44px;
  padding: 10px 16px;
  flex-shrink: 0;
  border: 1px solid var(--line);
  border-radius: 8px;
}
.schedule-editor {
  margin-top: 16px;
  padding: 16px;
  box-shadow: none;
  border: 1px solid var(--line);
  border-radius: 12px;
}
.schedule-editor > label {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-bottom: 16px;
}
.schedule-editor .schedule-toggle {
  flex-direction: row;
  align-items: center;
  min-height: 44px;
}
.schedule-toggle input {
  width: 18px;
  height: 18px;
  margin: 0;
  accent-color: var(--brand);
}
.schedule-editor input[type="number"] {
  width: 100%;
  max-width: 280px;
  min-height: 44px;
}
.schedule-editor p,
.schedule-editor small {
  color: var(--muted);
  font-size: 13px;
}
.schedule-buttons {
  display: flex;
  gap: 10px;
  margin-top: 16px;
}
@media (max-width: 600px) {
  .schedule-summary {
    align-items: flex-start;
    gap: 10px;
  }
  .schedule-editor {
    padding: 12px;
  }
  .schedule-buttons button {
    flex: 1;
  }
  .schedule-editor input[type="number"] {
    max-width: none;
    font-size: 16px;
  }
}
</style>
