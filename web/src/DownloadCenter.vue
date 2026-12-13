<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref } from "vue";
import { request, useAdmin } from "./store";
import NoticeChannels from "./NoticeChannels.vue";
const admin = useAdmin();
const props = defineProps<{ inbox?: boolean }>();
const state = ref(""),
  importState = ref(""),
  selected = ref<string[]>([]),
  summary = ref("");
function filterJobs() {
  page.value = 1;
  selected.value = [];
  void load();
}
async function batch(action: "sync" | "retry-import") {
  if (busy.value || !admin.isAdmin) return;
  const list = jobs.value.filter(
    (j) => selected.value.includes(j.id) && (action === "sync" || retryable(j)),
  );
  if (!list.length) {
    summary.value = "所选任务中没有可重试的项目";
    return;
  }
  if (
    !window.confirm(
      `确认${action === "sync" ? "同步" : "重试入库"} ${list.length} 项任务？`,
    )
  )
    return;
  busy.value = true;
  const failures: string[] = [];
  try {
    for (const job of list) {
      if (!alive) break;
      try {
        await request(`pt/downloads/${job.id}/${action}`, "POST", {});
      } catch (e) {
        failures.push(
          `${job.title}（${e instanceof Error ? e.message : "操作失败"}）`,
        );
      }
    }
    summary.value =
      `成功 ${list.length - failures.length} / ${list.length} 项。` +
      failures.join("、");
    selected.value = [];
  } finally {
    busy.value = false;
  }
  if (alive) await load();
}
function retryable(j: Job) {
  return (
    ["failed", "unmapped"].includes(j.import_state) ||
    (j.state === "completed" && j.import_state === "pending")
  );
}
type Job = {
  id: string;
  title: string;
  state: string;
  progress: number;
  note: string;
  download_speed: number;
  upload_speed: number;
  eta: number;
  category: string;
  tags: string;
  import_state: string;
  result_series_id: string | null;
};
type Notice = {
  id: string;
  title: string;
  message: string;
  read: boolean;
  created_at: string;
};
const jobs = ref<Job[]>([]),
  notices = ref<Notice[]>([]),
  page = ref(1),
  more = ref(false),
  busy = ref(false),
  error = ref(""),
  enabled = ref(false);
let alive = true,
  timer: ReturnType<typeof setTimeout> | undefined;
const states: Record<string, string> = {
  pending: "等待发送",
  submitted: "下载中",
  uncertain: "发送结果待核对",
  completed: "下载完成",
  imported: "进入入库流程",
  ignored: "已停止跟踪",
};
const imports: Record<string, string> = {
  pending: "等待入库",
  scanning: "扫描中",
  indexed: "已入库",
  failed: "入库失败",
  unmapped: "路径映射待处理",
};
const speed = (n: number) =>
  n >= 1048576
    ? (n / 1048576).toFixed(1) + " MiB/s"
    : (n / 1024).toFixed(1) + " KiB/s";
const eta = (n: number) =>
  n <= 0 || n >= 8640000
    ? "未知"
    : n < 60
      ? n + " 秒"
      : Math.ceil(n / 60) + " 分钟";
async function load() {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    if (props.inbox) {
      notices.value = await request<Notice[]>("notices");
      return;
    }
    const cap = await request<{ pt: boolean; pt_enabled?: boolean }>(
      "search/capabilities",
    );
    if (!alive) return;
    admin.ptEnabled = enabled.value = cap.pt_enabled ?? cap.pt;
    const result = await (enabled.value
        ? request<{ items: Job[]; more: boolean }>(
            "pt/downloads?" +
              new URLSearchParams({
                page: String(page.value),
                state: state.value,
                import_state: importState.value,
              }),
          )
        : Promise.resolve({ items: [], more: false }));
    if (alive) {
      jobs.value = result.items;
      selected.value = selected.value.filter((id) =>
        result.items.some((j) => j.id === id),
      );
      more.value = result.more;
      if (!enabled.value) admin.page = "notices";
    }
  } catch (e) {
    if (alive) error.value = e instanceof Error ? e.message : "加载失败";
  } finally {
    busy.value = false;
  }
}
async function action(job: Job, action: string) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await request(`pt/downloads/${job.id}/${action}`, "POST", {});
  } catch (e) {
    error.value = e instanceof Error ? e.message : "操作失败";
    return;
  } finally {
    busy.value = false;
  }
  await load();
}
async function read(n?: Notice) {
  if (busy.value) return;
  busy.value = true;
  try {
    await request(n ? `notices/${n.id}/read` : "notices/read-all", "PUT", {});
    if (n) n.read = true;
    else notices.value.forEach((item) => (item.read = true));
    window.dispatchEvent(new Event("notices-changed"));
  } catch (e) {
    error.value = e instanceof Error ? e.message : "标记失败";
  } finally {
    busy.value = false;
  }
}
async function turn(delta: number) {
  selected.value = [];
  page.value += delta;
  await load();
}
async function poll() {
  await load();
  if (alive) timer = setTimeout(poll, 15000);
}
onMounted(poll);
onBeforeUnmount(() => {
  alive = false;
  if (timer) clearTimeout(timer);
});
</script>
<template>
  <section class="downloads">
    <header>
      <div v-if="enabled">
        <small>COMICSHELF / DOWNLOADS</small>
        <h2>{{ admin.isAdmin ? "下载与入库中心" : "我的下载" }}</h2>
        <p>同一资源复用下载任务；入库后按资源库权限提供阅读。</p>
      </div>
      <h2 v-else-if="inbox">消息通知</h2>
      <button :disabled="busy" @click="load">刷新状态</button>
    </header>
    <NoticeChannels v-if="inbox" />
    <p v-if="error" role="alert">{{ error }}</p>
    <div v-if="enabled" class="actions" style="flex-wrap: wrap">
      <label
        >下载状态<select v-model="state" :disabled="busy" @change="filterJobs">
          <option value="">全部</option>
          <option v-for="(name, id) in states" :key="id" :value="id">
            {{ name }}
          </option>
        </select></label
      ><label
        >入库状态<select
          v-model="importState"
          :disabled="busy"
          @change="filterJobs"
        >
          <option value="">全部</option>
          <option v-for="(name, id) in imports" :key="id" :value="id">
            {{ name }}
          </option>
        </select></label
      ><template v-if="admin.isAdmin"
        ><button
          :disabled="busy"
          @click="selected = selected.length ? [] : jobs.map((j) => j.id)"
        >
          {{ selected.length ? "取消选择" : "全选本页" }}</button
        ><button :disabled="busy || !selected.length" @click="batch('sync')">
          批量同步</button
        ><button
          :disabled="busy || !selected.length"
          @click="batch('retry-import')"
        >
          批量重试入库
        </button></template
      >
    </div>
    <p v-if="enabled" role="status">{{ summary }}</p>
    <div v-if="enabled" class="download-grid">
      <article v-for="job in jobs" :key="job.id">
        <label v-if="admin.isAdmin"
          ><input
            type="checkbox"
            v-model="selected"
            :value="job.id"
            :disabled="busy"
            style="width: auto"
          />
          选择任务</label
        >
        <h3>{{ job.title }}</h3>
        <p>
          {{ states[job.state] || job.state }} ·
          {{ Math.round(job.progress * 100) }}%
        </p>
        <progress
          :value="job.progress"
          max="1"
          :aria-label="job.title + '下载进度'"
        />
        <p>
          下载 {{ speed(job.download_speed) }} · 上传
          {{ speed(job.upload_speed) }} · 剩余 {{ eta(job.eta) }}
        </p>
        <p v-if="job.category || job.tags">
          {{ job.category || "未分类" }} · {{ job.tags }}
        </p>
        <p>
          {{ imports[job.import_state] || job.import_state }} · {{ job.note }}
        </p>
        <a v-if="job.result_series_id" :href="'#work/' + job.result_series_id"
          >进入作品阅读</a
        >
        <div v-if="admin.isAdmin" class="actions">
          <button :disabled="busy" @click="action(job, 'sync')">同步</button
          ><button
            v-if="
              ['failed', 'unmapped'].includes(job.import_state) ||
              (job.state === 'completed' && job.import_state === 'pending')
            "
            :disabled="busy"
            @click="action(job, 'retry-import')"
          >
            重试入库
          </button>
        </div>
      </article>
    </div>
    <p v-if="enabled && !busy && !jobs.length">
      暂无下载请求，可从全局搜索选择资源。
    </p>
    <nav v-if="enabled">
      <button :disabled="busy || page <= 1" @click="turn(-1)">上一页</button
      ><span>第 {{ page }} 页</span
      ><button :disabled="busy || !more" @click="turn(1)">下一页</button>
    </nav>
    <template v-if="inbox">
    <header>
      <h2>站内消息</h2>
      <button :disabled="busy || !notices.length" @click="read()">
        全部标为已读
      </button>
    </header>
    <p v-if="!notices.length">暂无通知</p>
    <article v-for="n in notices" :key="n.id">
      <h3>
        {{ n.title }} <small>{{ n.read ? "已读" : "未读" }}</small>
      </h3>
      <p>{{ n.message }}</p>
      <time>{{ new Date(n.created_at).toLocaleString() }}</time
      ><button v-if="!n.read" @click="read(n)">标记已读</button>
    </article>
    </template>
  </section>
</template>
<style scoped>
.downloads {
  min-width: 0;
}
.downloads header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
}
.downloads header > button {
  flex: none;
}
.downloads nav {
  flex-wrap: wrap;
}
.download-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 340px), 1fr));
  gap: 1rem;
}
.downloads article {
  padding: 1rem;
  margin: 1rem 0;
  border: 1px solid var(--line);
  border-radius: 14px;
  overflow-wrap: anywhere;
}
.downloads progress {
  width: 100%;
  accent-color: var(--accent);
}
.downloads h2 {
  font-size: 1.3rem;
  margin: 1rem 0;
}
.downloads h3 {
  font-weight: 600;
}
.downloads nav,
.actions {
  display: flex;
  align-items: center;
  gap: 0.75rem;
}
.downloads time {
  display: block;
  font-size: 0.85rem;
  color: var(--muted);
}
.downloads p {
  margin: 0.65rem 0;
}
</style>
