<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import {
  LayoutDashboard,
  SlidersHorizontal,
  Globe,
  Cookie,
  Rss,
  ListFilter,
  Search,
  Download,
  RefreshCw,
  PanelLeft,
  X,
} from "lucide-vue-next";
const sections = [
  {
    id: "overview",
    name: "总览",
    hint: "模块状态与今日概况",
    icon: LayoutDashboard,
  },
  {
    id: "settings",
    name: "模块与下载器",
    hint: "总开关与下载器连接",
    icon: SlidersHorizontal,
  },
  { id: "sites", name: "站点管理", hint: "站点地址与认证方式", icon: Globe },
  { id: "cloud", name: "CookieCloud", hint: "站点登录凭据同步", icon: Cookie },
  { id: "feeds", name: "订阅管理", hint: "订阅来源与更新周期", icon: Rss },
  {
    id: "rules",
    name: "订阅规则",
    hint: "关键词、语言与大小筛选",
    icon: ListFilter,
  },
  { id: "items", name: "候选资源", hint: "筛选资源与确认下载", icon: Search },
  {
    id: "jobs",
    name: "下载与入库",
    hint: "下载进度与入库结果",
    icon: Download,
  },
];
const drawer = ref<HTMLDialogElement>();
const current = computed(() => sections.find((item) => item.id === tab.value)!);
function chooseTab(id: string) {
  tab.value = id;
  drawer.value?.close();
  window.scrollTo({ top: 0 });
}
import { request } from "./store";
import PTSites from "./PTSites.vue";
import PTRules from "./PTRules.vue";
import CookieSettings from "./CookieSettings.vue";
type Config = {
  enabled: boolean;
  download_limits: {
    daily: number;
    mib: number;
    active: number;
    seconds: number;
  };
  downloader_url: string;
  username: string;
  has_password: boolean;
  save_path: string;
  revision: number;
};
type Feed = {
  id: string;
  name: string;
  kind: string;
  keyword: string;
  enabled: boolean;
  interval_minutes: number;
  root_id: string | null;
  remote_path: string;
  revision: number;
  last_error: string;
  last_run_at: string | null;
  next_run_at: string;
};
type Item = {
  id: string;
  title: string;
  feed_name: string;
  size_bytes: number;
  download_id: string | null;
  download_state: string | null;
};
type Download = {
  id: string;
  title: string;
  state: string;
  progress: number;
  note: string;
  scan_task_id: string | null;
};
const config = ref<Config>(),
  password = ref(""),
  feeds = ref<Feed[]>([]),
  roots = ref<{ id: string; name: string }[]>([]),
  items = ref<Item[]>([]),
  jobs = ref<Download[]>([]),
  tab = ref("overview"),
  busy = ref(false),
  error = ref(""),
  notice = ref(""),
  query = ref(""),
  feedFilter = ref(""),
  page = ref(1),
  jobPage = ref(1),
  more = ref(false),
  jobMore = ref(false);
const edit = ref({
  id: "",
  name: "",
  kind: "rss",
  url: "",
  keyword: "",
  enabled: false,
  interval_minutes: 60,
  root_id: "",
  remote_path: "",
  revision: 0,
});
const preview = ref<{
  id: string;
  title: string;
  save_path: string;
  root_id: string;
} | null>(null);
const states: Record<string, string> = {
  pending: "等待发送",
  submitted: "下载器处理中",
  uncertain: "发送结果待核对",
  completed: "下载完成",
  imported: "已提交入库扫描",
  ignored: "已停止跟踪",
};
async function run(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = notice.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = e instanceof Error ? e.message : "操作失败";
  } finally {
    busy.value = false;
  }
}
type Overview = {
  sites: {
    total: number;
    disabled: number;
    unchecked: number;
    ok: number;
    failed: number;
  };
  feeds: { total: number; failed: number; latest: string | null };
  resources: number;
  downloads: {
    new: number;
    indexed: number;
    attention: number;
    down: number;
    up: number;
  };
};
const overview = ref<Overview>();
const rate = (bytes: number) => (bytes / 1048576).toFixed(2) + " MiB/s";
async function load() {
  [overview.value, config.value, feeds.value, roots.value] = await Promise.all([
    request<Overview>("pt/overview"),
    request<Config>("pt/settings"),
    request<Feed[]>("pt/feeds"),
    request<typeof roots.value>("libraries"),
  ]);
  if (config.value.enabled) {
    await loadItems();
    await loadJobs();
  } else {
    items.value = [];
    jobs.value = [];
    preview.value = null;
  }
}
async function loadItems() {
  const v = await request<{ items: Item[]; more: boolean }>(
    "pt/items?" +
      new URLSearchParams({
        q: query.value,
        page: String(page.value),
        feed: feedFilter.value,
      }),
  );
  items.value = v.items;
  more.value = v.more;
}
async function loadJobs() {
  const v = await request<{ items: Download[]; more: boolean }>(
    "pt/downloads?page=" + jobPage.value,
  );
  jobs.value = v.items;
  jobMore.value = v.more;
}
async function save() {
  await request("pt/settings", "PUT", {
    ...config.value,
    ...(password.value ? { password: password.value } : {}),
  });
  password.value = "";
  await load();
  notice.value = config.value?.enabled
    ? "PT已启用；默认人工确认下载，明确启用自动下载的订阅按其规则执行"
    : "PT已关闭，不再发起站点请求、下载器同步或新的入库触发。外部下载与做种保持不变";
}
function choose(f?: Feed) {
  edit.value = f
    ? { ...f, root_id: f.root_id || "", url: "" }
    : {
        id: "",
        name: "",
        kind: "rss",
        url: "",
        keyword: "",
        enabled: false,
        interval_minutes: 60,
        root_id: "",
        remote_path: "",
        revision: 0,
      };
}
async function saveFeed() {
  await request(
    "pt/feeds" + (edit.value.id ? "/" + edit.value.id : ""),
    edit.value.id ? "PUT" : "POST",
    edit.value,
  );
  choose();
  await load();
  notice.value = "订阅已保存；敏感订阅地址不回显";
}
async function refresh(id: string) {
  const v = await request<{ items: number }>(
    "pt/feeds/" + id + "/refresh",
    "POST",
    {},
  );
  await load();
  notice.value =
    "订阅读取完成，本次匹配 " +
    v.items +
    " 条候选；启用自动下载的订阅按规则处理";
}
async function prepare(i: Item) {
  const v = await request<{
    title: string;
    save_path: string;
    root_id: string;
  }>("pt/items/" + i.id + "/download", "POST", { confirm: false });
  preview.value = { id: i.id, ...v };
}
async function download() {
  if (!preview.value) return;
  await request("pt/items/" + preview.value.id + "/download", "POST", {
    confirm: true,
  });
  preview.value = null;
  await loadItems();
  await loadJobs();
  notice.value = "已记录下载请求，后台将在约30秒内尝试发送；不会自动重复提交";
}
async function sync(id: string) {
  await request("pt/downloads/" + id + "/sync", "POST", {});
  await loadJobs();
  notice.value = "任务已同步；入库扫描结果请查看任务中心";
}
async function ignore(id: string) {
  await request("pt/downloads/" + id + "/ignore", "POST", {});
  await loadJobs();
  notice.value = "已停止本地跟踪，不会暂停或删除外部任务";
}
onMounted(() => run(load));
</script>
<template>
  <div class="pt-panel">
    <div class="pt-heading">
      <Rss :size="22" />
      <div>
        <h1>PT 与订阅</h1>
        <p>管理站点、订阅规则、下载器与入库目录</p>
      </div>
      <button
        :disabled="busy"
        aria-label="刷新状态"
        title="刷新状态"
        @click="run(load)"
      >
        <RefreshCw :size="17" />
      </button>
    </div>
    <div class="pt-layout">
      <nav class="pt-rail" aria-label="PT 与订阅">
        <button
          v-for="t in sections"
          :key="t.id"
          :aria-current="tab === t.id ? 'page' : undefined"
          @click="chooseTab(t.id)"
        >
          <component :is="t.icon" :size="18" /><span
            >{{ t.name }}<small>{{ t.hint }}</small></span
          >
        </button>
      </nav>
      <button
        class="pt-open"
        aria-label="打开 PT 菜单"
        aria-haspopup="dialog"
        @click="drawer?.showModal()"
      >
        <PanelLeft :size="20" />
      </button>
      <dialog
        ref="drawer"
        class="pt-drawer"
        aria-label="PT 与订阅"
        @click.self="drawer?.close()"
      >
        <nav class="pt-rail" aria-label="PT 与订阅">
          <div>
            PT 与订阅<button aria-label="关闭 PT 菜单" @click="drawer?.close()">
              <X :size="18" />
            </button>
          </div>
          <button
            v-for="t in sections"
            :key="t.id"
            :aria-current="tab === t.id ? 'page' : undefined"
            @click="chooseTab(t.id)"
          >
            <component :is="t.icon" :size="18" /><span
              >{{ t.name }}<small>{{ t.hint }}</small></span
            >
          </button>
        </nav>
      </dialog>
      <div class="pt-body">
        <div class="pt-current">
          <component :is="current.icon" :size="18" />
          <div>
            <strong>{{ current.name }}</strong><small>{{ current.hint }}</small>
          </div>
        </div>
        <p v-if="error" role="alert">{{ error }}</p>
        <p v-if="notice" role="status">{{ notice }}</p>
        <template v-if="config">
          <section v-if="tab === 'overview' && overview">
            <h2>{{ config.enabled ? "PT 已开启" : "PT 已关闭" }} · 今日概况</h2>
            <p>
              多个站点可通过 RSS 或 Torznab 订阅，共用 qBittorrent
              下载器。默认由你确认下载，也可在订阅规则中开启自动下载。入库只读扫描，不移动、重命名或删除漫画。
            </p>
            <p>
              按北京时间统计。速度取自最近同步的下载任务，关闭模块后数据不再刷新。
            </p>
            <div
              style="
                display: grid;
                grid-template-columns: repeat(
                  auto-fit,
                  minmax(min(100%, 240px), 1fr)
                );
                gap: 1rem;
              "
            >
              <article class="pt-card">
                <h3>站点 {{ overview.sites.total }} 个</h3>
                <p>
                  正常 {{ overview.sites.ok }} · 异常
                  {{ overview.sites.failed }}
                </p>
                <p>
                  未检查 {{ overview.sites.unchecked }} · 已停用
                  {{ overview.sites.disabled }}
                </p>
                <button @click="tab = 'sites'">管理站点</button>
              </article>
              <article class="pt-card">
                <h3>订阅 {{ overview.feeds.total }} 条</h3>
                <p>
                  异常 {{ overview.feeds.failed }} · 今日新增资源
                  {{ overview.resources }}
                </p>
                <p>
                  最近读取
                  {{
                    overview.feeds.latest
                      ? new Date(overview.feeds.latest).toLocaleString()
                      : "暂无记录"
                  }}
                </p>
                <button @click="tab = 'feeds'">查看订阅</button>
              </article>
              <article class="pt-card">
                <h3>今日新增下载 {{ overview.downloads.new }} 项</h3>
                <p>
                  今日入库 {{ overview.downloads.indexed }} · 待处理
                  {{ overview.downloads.attention }}
                </p>
                <a href="#page/downloads">打开下载中心</a>
              </article>
              <article class="pt-card">
                <h3>下载器{{ config.downloader_url ? "已配置" : "未配置" }}</h3>
                <p>
                  下载 {{ rate(overview.downloads.down) }} · 上传
                  {{ rate(overview.downloads.up) }}
                </p>
                <button @click="tab = 'settings'">配置与连接测试</button>
              </article>
            </div>
          </section>
          <PTSites v-if="tab === 'sites'" />
          <CookieSettings v-if="tab === 'cloud'" :pt-enabled="config.enabled" />
          <PTRules v-if="tab === 'rules'" />
          <form v-if="tab === 'settings'" @submit.prevent="run(save)">
            <h2>模块与下载器</h2>
            <label class="pt-check"
              ><input
                type="checkbox"
                v-model="config.enabled"
              />启用PT模块</label
            >
            <p>
              关闭会等待正在处理的请求结束，然后阻止新站点访问、订阅调度、下载器请求与入库触发。保留配置和历史，不停止外部下载或做种。普通漫画扫描不受影响。
            </p>
            <label
              >qBittorrent地址<input
                v-model="config.downloader_url"
                aria-label="qBittorrent地址"
                placeholder="http://192.168.1.2:8080"
            /></label>
            <label
              >下载器用户名<input
                v-model="config.username"
                autocomplete="off" /></label
            ><label
              >下载器密码<input
                type="password"
                v-model="password"
                autocomplete="new-password"
                :placeholder="
                  config.has_password ? '已保存，留空保持原值' : '输入密码'
                "
            /></label>
            <label
              >下载器保存目录<input
                v-model="config.save_path"
                aria-label="下载器保存目录"
                placeholder="下载器所在机器的目录，不是本站Windows路径"
            /></label>
            <h3>用户下载限制</h3>
            <p>
              普通读者和资源管理员按账号分别计量。0
              表示不限，每天北京时间零点重置。搜索、预览和重复申请同一资源不扣额度。系统管理员免限。
            </p>
            <div class="limit-grid">
              <label
                >每日申请次数<input
                  v-model.number="config.download_limits.daily"
                  type="number"
                  required
                  min="0"
                  max="100000"
              /></label>
              <label
                >每天下载容量（MiB）<input
                  v-model.number="config.download_limits.mib"
                  type="number"
                  required
                  min="0"
                  max="1000000000"
              /></label>
              <label
                >同时进行的任务数<input
                  v-model.number="config.download_limits.active"
                  type="number"
                  required
                  min="0"
                  max="10000"
              /></label>
              <label
                >申请间隔（秒）<input
                  v-model.number="config.download_limits.seconds"
                  type="number"
                  required
                  min="0"
                  max="86400"
              /></label>
            </div>
            <p>
              启用容量限制后，大小未知的资源无法申请。等待提交、下载中和状态不确定的任务均计入并发。
            </p>
            <p>
              账号密码与订阅凭据存入数据库，不回显到列表。请限制数据库访问并使用可信内网或HTTPS。
            </p>
            <div class="pt-actions">
              <button class="primary" :disabled="busy">保存PT设置</button
              ><button
                type="button"
                :disabled="busy || !config.enabled"
                @click="
                  run(async () => {
                    await request('pt/test', 'POST', {});
                    notice = '下载器连接成功';
                  })
                "
              >
                测试下载器连接
              </button>
            </div>
          </form>
          <template v-else-if="tab === 'feeds'">
            <form @submit.prevent="run(saveFeed)">
              <h2>{{ edit.id ? "编辑订阅" : "新增订阅" }}</h2>
              <label
                >订阅名称<input
                  v-model="edit.name"
                  required
                  maxlength="100" /></label
              ><label
                >订阅类型<select v-model="edit.kind">
                  <option value="rss">RSS</option>
                  <option value="torznab">Torznab搜索</option>
                </select></label
              >
              <label
                >完整订阅地址<input
                  type="password"
                  v-model="edit.url"
                  autocomplete="new-password"
                  :required="!edit.id"
                  :placeholder="
                    edit.id
                      ? '留空保留已保存地址'
                      : '可包含passkey或API key，不会回显'
                  "
              /></label>
              <label
                >标题关键词<input
                  v-model="edit.keyword"
                  maxlength="200"
                  placeholder="留空显示全部；大小写不敏感的包含匹配"
              /></label>
              <label
                >订阅周期（分钟）<input
                  type="number"
                  v-model.number="edit.interval_minutes"
                  min="15"
                  max="10080"
                  required /></label
              ><label class="pt-check"
                ><input
                  type="checkbox"
                  v-model="edit.enabled"
                />启用定期订阅</label
              >
              <label
                >完成后扫描资源库<select v-model="edit.root_id">
                  <option value="">不自动入库</option>
                  <option v-for="r in roots" :key="r.id" :value="r.id">
                    {{ r.name }}
                  </option>
                </select></label
              >
              <label
                >下载器侧映射目录<input
                  v-model="edit.remote_path"
                  placeholder="例如 /downloads/comics，对应选中资源库根目录"
              /></label>
              <p>
                下载器与本机路径不同时填写目录映射。仅当下载完成且映射后的内容实际存在于选中资源库内时，才创建只读扫描。不会复制、移动或整理下载文件。
              </p>
              <div class="pt-actions">
                <button class="primary" :disabled="busy">保存订阅</button
                ><button type="button" @click="choose()">清空编辑</button>
              </div>
            </form>
            <article v-for="f in feeds" :key="f.id" class="pt-card">
              <h3>{{ f.name }}</h3>
              <p>
                {{ f.kind.toUpperCase() }} ·
                {{ f.enabled ? "定期订阅已启用" : "定期订阅未启用" }} ·
                {{ f.interval_minutes }}分钟
              </p>
              <p>
                关键词：{{ f.keyword || "全部" }} · 入库：{{
                  roots.find((r) => r.id === f.root_id)?.name || "未绑定"
                }}
              </p>
              <p v-if="f.last_run_at">
                上次读取：{{ new Date(f.last_run_at).toLocaleString("zh-CN") }}
              </p>
              <p v-if="f.last_error" role="alert">{{ f.last_error }}</p>
              <div class="pt-actions">
                <button @click="choose(f)">编辑订阅</button
                ><button
                  :disabled="busy || !config.enabled"
                  @click="run(() => refresh(f.id))"
                >
                  读取订阅
                </button>
              </div>
            </article></template
          >
          <template v-else-if="!config.enabled"
            ><p class="pt-card">
              PT模块已关闭。开启后可查看候选资源及下载历史；已有外部任务不受影响。
            </p></template
          >
          <template v-else-if="tab === 'items'">
            <form
              role="search"
              aria-label="PT 候选筛选"
              @submit.prevent="
                run(async () => {
                  page = 1;
                  await loadItems();
                })
              "
            >
              <label
                >来源站点与订阅<select v-model="feedFilter">
                  <option value="">全部站点</option>
                  <option v-for="f in feeds" :key="f.id" :value="f.id">
                    {{ f.name }}
                  </option>
                </select></label
              >
              <label
                >筛选候选标题<input
                  type="search"
                  v-model="query"
                  maxlength="200" /></label
              ><button class="primary" :disabled="busy">筛选候选</button>
            </form>
            <section
              v-if="preview"
              class="pt-card pt-preview"
              role="dialog"
              aria-label="确认下载"
            >
              <h2>确认下载</h2>
              <strong>{{ preview.title }}</strong>
              <p>下载器目录：{{ preview.save_path || "未配置" }}</p>
              <p>
                完成后扫描：{{
                  roots.find((r) => r.id === preview?.root_id)?.name ||
                  "不自动入库"
                }}
              </p>
              <p>确认会向外部下载器提交任务，下载与做种由下载器管理。</p>
              <div class="pt-actions">
                <button class="primary" :disabled="busy" @click="run(download)">
                  确认提交下载</button
                ><button @click="preview = null">取消下载确认</button>
              </div>
            </section>
            <article v-for="i in items" :key="i.id" class="pt-card">
              <h3>{{ i.title }}</h3>
              <p>
                {{ i.feed_name }} ·
                {{
                  i.size_bytes
                    ? Math.round(i.size_bytes / 1024 / 1024) + " MiB"
                    : "大小未知"
                }}
              </p>
              <p v-if="i.download_id">
                {{ states[i.download_state || ""] || i.download_state }}
              </p>
              <button v-else :disabled="busy" @click="run(() => prepare(i))">
                预览下载
              </button>
            </article>
            <p v-if="!items.length">暂无匹配候选，请先读取订阅。</p>
            <div class="pt-actions">
              <button
                :disabled="busy || page <= 1"
                @click="
                  run(async () => {
                    page--;
                    await loadItems();
                  })
                "
              >
                上一页候选</button
              ><span>第{{ page }}页</span
              ><button
                :disabled="busy || !more"
                @click="
                  run(async () => {
                    page++;
                    await loadItems();
                  })
                "
              >
                下一页候选
              </button>
            </div></template
          >
          <template v-else-if="tab === 'jobs'">
            <p>
              <a href="#page/downloads"
                >打开下载与入库中心，查看速度、入库结果和处理通知 →</a
              >
            </p>
            <article v-for="j in jobs" :key="j.id" class="pt-card">
              <h3>{{ j.title }}</h3>
              <p>
                {{ states[j.state] || j.state }} ·
                {{ Math.round(j.progress * 100) }}%
              </p>
              <p>{{ j.note }}</p>
              <p v-if="j.scan_task_id">扫描任务：{{ j.scan_task_id }}</p>
              <div
                v-if="!['imported', 'ignored'].includes(j.state)"
                class="pt-actions"
              >
                <button :disabled="busy" @click="run(() => sync(j.id))">
                  同步任务</button
                ><button
                  class="danger"
                  :disabled="busy"
                  @click="run(() => ignore(j.id))"
                >
                  停止本地跟踪
                </button>
              </div>
            </article>
            <p v-if="!jobs.length">暂无下载任务。订阅读取不会自动下载。</p>
            <div class="pt-actions">
              <button
                :disabled="busy || jobPage <= 1"
                @click="
                  run(async () => {
                    jobPage--;
                    await loadJobs();
                  })
                "
              >
                上一页下载</button
              ><span>第{{ jobPage }}页</span
              ><button
                :disabled="busy || !jobMore"
                @click="
                  run(async () => {
                    jobPage++;
                    await loadJobs();
                  })
                "
              >
                下一页下载
              </button>
            </div></template
          >
        </template>
      </div>
    </div>
  </div>
</template>
<style scoped>
.limit-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 205px), 1fr));
  gap: 12px;
}
.limit-grid label,
.limit-grid input {
  min-width: 0;
  width: 100%;
}
.pt-panel {
  container-type: inline-size;
  min-width: 0;
  --blue: light-dark(#426edb, #adc4ff);
  --wash: light-dark(#eff3ff, #313a59);
  --soft: light-dark(#f6f9ff, #292d46);
  --text: light-dark(#2a3547, var(--ink));
  color: var(--text);
}
.pt-heading,
.pt-current,
.pt-rail > div {
  display: flex;
  align-items: center;
  gap: 14px;
}
.pt-heading {
  padding: 18px;
  background: linear-gradient(105deg, var(--wash), var(--card));
  border-radius: 14px;
  margin-bottom: 16px;
}
.pt-heading h1 {
  font-size: 22px;
  margin: 0;
  line-height: 1.4;
}
.pt-heading p {
  font-size: 14px;
  color: var(--muted);
  margin: 3px 0 0;
}
.pt-heading button,
.pt-rail > div button {
  margin-left: auto;
  flex: none;
}
.pt-layout {
  display: grid;
  grid-template-columns: clamp(220px, 26%, 280px) minmax(0, 1fr);
  align-items: start;
  background: var(--card);
  border-radius: 14px;
  border: 1px solid var(--line);
}
.pt-rail {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 10px;
  position: sticky;
  top: 80px;
  max-height: calc(100dvh - 92px);
  overflow: auto;
}
.pt-panel .pt-rail > button {
  display: flex;
  align-items: center;
  gap: 12px;
  text-align: left;
  padding: 8px 12px;
  border: 0;
  box-shadow: none;
  border-radius: 10px;
  background: transparent;
  color: var(--text);
  font-size: 15px;
  font-weight: 600;
  line-height: 20px;
  min-height: 56px;
  flex: none;
}
.pt-rail small,
.pt-current small {
  display: block;
  font-size: 13px;
  color: var(--muted);
  font-weight: 400;
  line-height: 19px;
}
.pt-panel .pt-rail > button:hover,
.pt-panel .pt-rail > button[aria-current] {
  background: var(--wash);
  color: var(--blue);
}
.pt-rail > button svg,
.pt-heading > svg,
.pt-current > svg {
  box-sizing: content-box;
  padding: 9px;
  flex: none;
  background: var(--wash);
  border-radius: 10px;
  color: var(--blue);
}
.pt-heading > svg {
  padding: 11px;
}
.pt-rail > button[aria-current] svg {
  background: #5d87ff;
  color: white;
}
.pt-body {
  min-width: 0;
  border-left: 1px solid var(--line);
  padding: 16px;
  overflow-wrap: anywhere;
}
.pt-current {
  padding: 14px;
  background: var(--soft);
  border-radius: 12px;
  gap: 10px;
  margin-bottom: 16px;
}
.pt-panel .pt-open {
  display: none;
}
.pt-drawer {
  position: fixed;
  inset: 0 auto 0 0;
  padding: 0;
  border: 0;
  margin: 0;
  width: min(300px, 90vw);
  max-height: 100dvh;
  height: 100dvh;
  background: var(--card);
  color: var(--ink);
  border-radius: 0 16px 16px 0;
}
.pt-drawer::backdrop {
  background: #10162a66;
}
.pt-drawer .pt-rail {
  position: static;
  max-height: none;
}
.pt-rail > div {
  padding-left: 12px;
  font-weight: 600;
}
@container (max-width:760px) {
  .pt-layout {
    display: block;
  }
  .pt-layout > .pt-rail {
    display: none;
  }
  .pt-body {
    border: 0;
    padding: 10px;
  }
  .pt-heading {
    padding: 12px;
    gap: 10px;
  }
  .pt-heading h1 {
    font-size: 18px;
  }
  .pt-heading p {
    font-size: 12px;
  }
  .pt-panel .pt-open {
    display: grid;
    place-items: center;
    position: fixed;
    bottom: calc(24px + env(safe-area-inset-bottom));
    left: calc(var(--sidebar-width) + 6px);
    z-index: 30;
    background: var(--blue);
    color: var(--card);
    width: 44px;
    height: 44px;
    padding: 0;
    box-shadow: 0 4px 16px #15265530;
  }
  .pt-body {
    padding-bottom: 76px;
  }
}
.pt-panel h2 {
  font-size: 1.2rem;
  font-weight: 700;
}
.pt-panel h3 {
  font-weight: 700;
  overflow-wrap: anywhere;
}
.pt-panel label {
  margin: 14px 0;
}
.pt-check {
  display: flex;
  gap: 10px;
  align-items: center;
}
.pt-check input {
  width: auto;
}
.pt-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin: 16px 0;
}
.pt-panel .pt-rail > button:focus-visible {
  outline: 2px solid var(--blue);
  outline-offset: -2px;
}
.pt-card {
  border: 1px solid var(--line);
  border-radius: 14px;
  padding: 20px;
  margin: 16px 0;
  background: var(--card);
  color: var(--ink);
  overflow-wrap: anywhere;
}
.pt-preview {
  border: 2px solid var(--accent);
}
.pt-panel form[role="search"] {
  display: flex;
  flex-wrap: wrap;
  align-items: end;
  gap: 12px;
  margin: 16px 0;
}
.pt-panel form[role="search"] label {
  flex: 1 1 200px;
  min-width: 0;
  margin: 0;
}
.pt-panel form:not([role="search"]) {
  padding: 20px;
  margin: 20px 0;
}
.pt-panel select {
  max-width: 100%;
}
</style>
