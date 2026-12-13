<script setup lang="ts">
import { computed, ref, watch, onMounted, onBeforeUnmount } from "vue";
import { request } from "./store";
type Comic = {
  id: string;
  display_title: string;
  title: string;
  author: string;
  books: number;
};
type Resource = {
  id?: string;
  title: string;
  source: string;
  origin: string;
  size_bytes: number;
  published: string | null;
  language: string;
};
const query = ref(""),
  scope = ref("all"),
  ptAvailable = ref(false),
  local = ref<Comic[]>([]),
  remote = ref<Resource[]>([]),
  sources = ref<{ name: string; status: string }[]>([]),
  localBusy = ref(false),
  ptBusy = ref(false),
  error = ref(""),
  ptError = ref(""),
  total = ref(0),
  searched = ref(false),
  input = ref<HTMLInputElement>();
const page = ref(1),
  language = ref(""),
  rating = ref(""),
  sort = ref("updated");
let generation = 0,
  active = true;
let lastLocalParams = new URLSearchParams();
async function localPage(next: number) {
  if (localBusy.value) return;
  const current = generation;
  page.value = next;
  localBusy.value = true;
  error.value = "";
  const params = new URLSearchParams(lastLocalParams);
  params.set("page", String(next));
  try {
    const v = await request<{ items: Comic[]; total: number }>(
      "search?" + params,
    );
    if (current === generation) {
      local.value = v.items;
      total.value = v.total;
    }
  } catch (e) {
    if (current === generation)
      error.value = e instanceof Error ? e.message : "搜索失败";
  } finally {
    if (current === generation) localBusy.value = false;
  }
}
function pendingSearch() {
  const pending = sessionStorage.getItem("cs_pending_search");
  if (pending) {
    sessionStorage.removeItem("cs_pending_search");
    query.value = pending;
    void search();
  }
}
onMounted(async () => {
  input.value?.focus();
  try {
    ptAvailable.value = (
      await request<{ pt: boolean }>("search/capabilities")
    ).pt;
  } catch {
    ptAvailable.value = false;
  }
  if (!active) return;
  window.addEventListener("comicshelf-search", pendingSearch);
  pendingSearch();
});
onBeforeUnmount(() => {
  active = false;
  generation++;
  window.removeEventListener("comicshelf-search", pendingSearch);
});
async function search() {
  const q = query.value.trim();
  if (!q || downloadBusy.value) return;
  selectedResources.value = [];
  batchPreview.value = false;
  downloadPreview.value = undefined;
  const current = ++generation;
  error.value = ptError.value = "";
  local.value = [];
  remote.value = [];
  sources.value = [];
  searched.value = true;
  total.value = 0;
  page.value = 1;
  remotePage.value = 1;
  source.value = "";
  downloadNotice.value = "";
  const params = new URLSearchParams({
    q,
    language: language.value,
    rating: rating.value,
    sort: sort.value,
  });
  lastLocalParams = new URLSearchParams(params);
  localBusy.value = !ptAvailable.value || scope.value !== "pt";
  ptBusy.value = ptAvailable.value && scope.value !== "local";
  const jobs: Promise<void>[] = [];
  if (localBusy.value)
    jobs.push(
      request<{ items: Comic[]; total: number }>("search?" + params)
        .then((v) => {
          if (current === generation) {
            local.value = v.items;
            total.value = v.total;
          }
        })
        .catch((e) => {
          if (current === generation) error.value = e.message;
        })
        .finally(() => {
          if (current === generation) localBusy.value = false;
        }),
    );
  if (ptBusy.value)
    jobs.push(
      request<{
        items: Resource[];
        sources: { name: string; status: string }[];
      }>("search/pt?" + params)
        .then((v) => {
          if (current === generation) {
            remote.value = v.items;
            sources.value = v.sources;
          }
        })
        .catch((e) => {
          if (current === generation) ptError.value = e.message;
        })
        .finally(() => {
          if (current === generation) ptBusy.value = false;
        }),
    );
  await Promise.all(jobs);
}
const selectedResources = ref<string[]>([]),
  batchPreview = ref(false);
const downloadPreview = ref<{ id: string; title: string }>(),
  downloadBusy = ref(false),
  downloadNotice = ref("");
async function downloadBatch() {
  if (downloadBusy.value) return;
  downloadBusy.value = true;
  let succeeded = 0;
  const failed: string[] = [];
  const ids = [...selectedResources.value];
  for (const id of ids) {
    try {
      await request(`pt/items/${id}/download`, "POST", { confirm: true });
      succeeded++;
    } catch (e) {
      failed.push(
        (remote.value.find((r) => r.id === id)?.title || id) +
          "：" +
          (e instanceof Error ? e.message : "提交失败"),
      );
    }
  }
  downloadBusy.value = false;
  batchPreview.value = false;
  selectedResources.value = [];
  downloadNotice.value =
    `已提交 ${succeeded} / ${ids.length} 项。` +
    (failed.length ? "未提交：" + failed.join("；") : "");
}
async function prepareDownload(item: Resource) {
  if (!item.id || downloadBusy.value) return;
  downloadBusy.value = true;
  downloadNotice.value = "";
  try {
    const v = await request<{ title: string }>(
      `pt/items/${item.id}/download`,
      "POST",
      { confirm: false },
    );
    downloadPreview.value = { id: item.id, title: v.title };
  } catch (e) {
    downloadNotice.value = e instanceof Error ? e.message : "无法下载";
  } finally {
    downloadBusy.value = false;
  }
}
async function confirmDownload() {
  if (!downloadPreview.value || downloadBusy.value) return;
  downloadBusy.value = true;
  try {
    await request(`pt/items/${downloadPreview.value.id}/download`, "POST", {
      confirm: true,
    });
    downloadPreview.value = undefined;
    downloadNotice.value =
      "下载请求已提交，将使用管理员配置的下载器与入库规则。";
  } catch (e) {
    downloadNotice.value = e instanceof Error ? e.message : "提交失败";
  } finally {
    downloadBusy.value = false;
  }
}
const source = ref(""),
  lang = ref(""),
  minMiB = ref<number | string>(""),
  maxMiB = ref<number | string>(""),
  days = ref(0),
  order = ref("default"),
  remotePage = ref(1);
const languages: Record<string, string> = {
  "zh-Hans": "简体中文",
  "zh-Hant": "繁体中文",
  ja: "日语",
  multi: "多语言",
  unknown: "未确认",
};
const sourceOptions = computed(() =>
  Array.from(new Set(remote.value.map((r) => r.source))),
);
const published = (r: Resource) =>
  r.published ? Date.parse(r.published) || 0 : 0;
const filtered = computed(() => {
  const cutoff = Date.now() - days.value * 86400000;
  const items = remote.value.filter(
    (r) =>
      (!source.value || r.source === source.value) &&
      (!lang.value || r.language === lang.value) &&
      (!days.value || published(r) >= cutoff) &&
      (!Number(minMiB.value) ||
        r.size_bytes >= Number(minMiB.value) * 1048576) &&
      (maxMiB.value === "" ||
        (r.size_bytes > 0 && r.size_bytes <= Number(maxMiB.value) * 1048576)),
  );
  if (order.value === "recent")
    items.sort((a, b) => published(b) - published(a));
  if (order.value === "large")
    items.sort((a, b) => b.size_bytes - a.size_bytes);
  if (order.value === "small")
    items.sort(
      (a, b) => (a.size_bytes || Infinity) - (b.size_bytes || Infinity),
    );
  return items;
});
const visible = computed(() =>
  filtered.value.slice((remotePage.value - 1) * 20, remotePage.value * 20),
);
watch([source, lang, minMiB, maxMiB, days, order], () => {
  remotePage.value = 1;
  selectedResources.value = [];
  batchPreview.value = false;
  downloadPreview.value = undefined;
});
function selectPage() {
  selectedResources.value = Array.from(
    new Set([
      ...selectedResources.value,
      ...visible.value.flatMap((r) => (r.id ? [r.id] : [])),
    ]),
  );
}
const size = (n: number) =>
  n ? `${(n / 1024 / 1024).toFixed(1)} MiB` : "大小未知";
</script>
<template>
  <section class="global-search">
    <small>COMICSHELF / SEARCH</small>
    <h1>发现你的下一本漫画</h1>
    <p>搜索中文名称、原名、作者或别名。</p>
    <form
      class="search-form"
      role="search"
      aria-label="漫画与资源搜索"
      @submit.prevent="search"
    >
      <input
        ref="input"
        v-model="query"
        type="search"
        maxlength="200"
        aria-label="搜索漫画"
        placeholder="输入漫画名称或作者"
        required
      /><select v-if="ptAvailable" v-model="scope" aria-label="搜索范围">
        <option value="all">全部来源</option>
        <option value="local">本地漫画</option>
        <option value="pt">PT资源</option></select
      ><button class="primary">搜索</button>
    </form>
    <div v-if="!ptAvailable || scope !== 'pt'" class="search-filters">
      <label
        >正文语言<select v-model="language">
          <option value="">全部语言</option>
          <option value="unknown">未确认</option>
          <option value="zh-Hans">简体中文</option>
          <option value="zh-Hant">繁体中文</option>
          <option value="ja">日语</option>
          <option value="multi">多语言</option>
          <option value="other">其他</option>
        </select></label
      ><label
        >内容分级<select v-model="rating">
          <option value="">全部分级</option>
          <option value="unknown">无法确认</option>
          <option value="general">非成人</option>
          <option value="adult">成人</option>
        </select></label
      ><label
        >本地排序<select v-model="sort">
          <option value="updated">最近更新</option>
          <option value="title">作品名称</option>
        </select></label
      >
    </div>
    <p v-if="error" role="alert">{{ error }}</p>
    <section v-if="scope !== 'pt'">
      <h2>
        本地漫画 <small v-if="searched">{{ total }} 部</small>
      </h2>
      <p v-if="localBusy" role="status">正在搜索本地库…</p>
      <p v-else-if="searched && !local.length && !error">
        没有找到匹配作品，试试原名或其他别名。
      </p>
      <div class="result-grid">
        <a
          v-for="item in local"
          :key="item.id"
          :href="'#work/' + item.id"
          class="comic-result"
          ><strong>{{ item.display_title }}</strong
          ><span v-if="item.display_title !== item.title">{{ item.title }}</span
          ><span>{{
            [item.author?.trim(), `${item.books} 卷册`]
              .filter(Boolean)
              .join(" · ")
          }}</span
          ><b>查看作品 →</b></a
        >
      </div>
      <nav v-if="total > 30" aria-label="本地搜索翻页">
        <button :disabled="page <= 1 || localBusy" @click="localPage(page - 1)">
          上一页</button
        ><span>第 {{ page }} / {{ Math.ceil(total / 30) }} 页</span
        ><button
          :disabled="page * 30 >= total || localBusy"
          @click="localPage(page + 1)"
        >
          下一页
        </button>
      </nav>
    </section>
    <section v-if="ptAvailable && scope !== 'local'">
      <h2>PT 资源</h2>
      <p v-if="ptBusy" role="status">正在查询已启用的站点，本地结果可先查看…</p>
      <p v-if="ptError" role="alert">{{ ptError }}</p>
      <p v-for="s in sources.filter((s) => s.status !== 'ok')" :key="s.name">
        {{ s.name }} 暂时不可用，其他结果不受影响。
      </p>
      <p v-if="searched && !ptBusy && !remote.length && !ptError">
        暂无匹配的PT资源。
      </p>
      <fieldset
        v-if="remote.length"
        class="search-filters"
        :disabled="downloadBusy"
      >
        <legend>
          本次返回 {{ remote.length }} 项，筛选后 {{ filtered.length }} 项
        </legend>
        <label
          >来源<select v-model="source">
            <option value="">全部来源</option>
            <option v-for="s in sourceOptions" :key="s">{{ s }}</option>
          </select></label
        >
        <label
          >资源语言标签<select v-model="lang">
            <option value="">全部语言</option>
            <option v-for="(name, id) in languages" :key="id" :value="id">
              {{ name }}
            </option>
          </select></label
        >
        <label
          >发布时间<select v-model="days">
            <option :value="0">不限</option>
            <option v-for="n in [1, 7, 30, 90]" :key="n" :value="n">
              近 {{ n }} 天
            </option>
          </select></label
        >
        <label
          >最小 MiB<input
            type="number"
            min="0"
            step="any"
            v-model="minMiB" /></label
        ><label
          >最大 MiB<input type="number" min="0" step="any" v-model="maxMiB"
        /></label>
        <label
          >排序<select v-model="order">
            <option value="default">默认顺序</option>
            <option value="recent">最新发布</option>
            <option value="large">从大到小</option>
            <option value="small">从小到大</option>
          </select></label
        >
      </fieldset>
      <div v-if="filtered.length" class="batch-actions">
        <button
          :disabled="downloadBusy || !selectedResources.length"
          @click="batchPreview = true"
        >
          下载选中的 {{ selectedResources.length }} 项</button
        ><button :disabled="downloadBusy" @click="selectPage">全选本页</button
        ><button
          :disabled="downloadBusy"
          @click="
            selectedResources = [];
            batchPreview = false;
          "
        >
          清空选择
        </button>
      </div>
      <article
        v-for="(r, index) in visible"
        :key="r.id || index"
        class="remote-result"
      >
        <label v-if="r.id" class="resource-check"
          ><input
            v-model="selectedResources"
            type="checkbox"
            :value="r.id"
            :disabled="downloadBusy"
            :aria-label="'选择' + r.title"
          /><strong>{{ r.title }}</strong></label
        ><strong v-else>{{ r.title }}</strong>
        <p>
          {{ r.source }} ·
          {{ r.origin === "live" ? "站点实时结果" : "RSS历史候选" }} ·
          {{ size(r.size_bytes) }}
        </p>
        <details>
          <summary>资源详情</summary>
          <p>
            语言标签 · {{ languages[r.language] || "未确认" }}<br />发布时间 ·
            {{
              published(r) ? new Date(published(r)).toLocaleString() : "未知"
            }}
          </p>
          <a
            v-for="book in local.filter((b) =>
              [b.title, b.display_title].some(
                (t) => t && r.title.toLowerCase().includes(t.toLowerCase()),
              ),
            )"
            :key="book.id"
            :href="'#work/' + book.id"
            >本页同名作品 · {{ book.display_title }}</a
          >
        </details>
        <button
          v-if="r.id"
          :disabled="downloadBusy"
          @click="prepareDownload(r)"
        >
          下载资源
        </button>
      </article>
      <nav v-if="filtered.length > 20" aria-label="PT 资源翻页">
        <button :disabled="remotePage === 1" @click="remotePage--">
          上一页</button
        >{{ remotePage }} / {{ Math.ceil(filtered.length / 20)
        }}<button
          :disabled="remotePage * 20 >= filtered.length"
          @click="remotePage++"
        >
          下一页
        </button>
      </nav>
    </section>
    <section v-if="batchPreview" class="remote-result">
      <h2>确认批量下载 {{ selectedResources.length }} 项</h2>
      <ul>
        <li
          v-for="r in remote.filter(
            (r) => r.id && selectedResources.includes(r.id),
          )"
          :key="r.id"
        >
          {{ r.title }}
        </li>
      </ul>
      <p>已有下载会复用任务，每项提交结果会单独记录。</p>
      <div class="action-row mt-3">
        <button class="primary" :disabled="downloadBusy" @click="downloadBatch">
          确认提交
        </button>
        <button :disabled="downloadBusy" @click="batchPreview = false">
          取消
        </button>
      </div>
    </section>
    <p v-if="downloadNotice" role="status">{{ downloadNotice }}</p>
    <section v-if="downloadPreview" class="remote-result">
      <h2>确认下载</h2>
      <p>{{ downloadPreview.title }}</p>
      <p>将使用系统配置的下载器。下载后的阅读权限由资源库授权决定。</p>
      <div class="action-row mt-3">
        <button
          class="primary"
          :disabled="downloadBusy"
          @click="confirmDownload"
        >
          确认下载
        </button>
        <button :disabled="downloadBusy" @click="downloadPreview = undefined">
          取消
        </button>
      </div>
    </section>
  </section>
</template>
<style scoped>
fieldset.search-filters {
  border: 0;
  min-width: 0;
  margin: 1rem 0;
  padding: 0;
}
fieldset.search-filters label {
  flex: 1 1 140px;
  min-width: 0;
}
fieldset.search-filters input,
fieldset.search-filters select {
  min-width: 0;
  width: 100%;
}
.remote-result details {
  margin: 0.75rem 0;
}
.remote-result a {
  display: block;
}
.batch-actions,
.resource-check {
  display: flex;
  gap: 0.7rem;
  align-items: center;
  flex-wrap: wrap;
}
.resource-check input {
  width: auto;
}
.search-filters {
  display: flex;
  flex-wrap: wrap;
  gap: 1rem;
}
.search-filters label {
  display: grid;
  gap: 0.4rem;
}
.global-search nav {
  display: flex;
  align-items: center;
  gap: 1rem;
  margin-top: 1rem;
}
.global-search {
  max-width: 1200px;
  margin: auto;
  min-width: 0;
}
.global-search h1 {
  font-size: 1.8rem;
  margin: 12px 0;
}
.global-search h2 {
  font-size: 1.15rem;
  margin: 28px 0 14px;
}
.global-search h2 small {
  color: var(--muted);
  font-size: 0.85rem;
}
.search-form {
  display: flex;
  gap: 10px;
  margin: 24px 0;
}
.search-form input {
  flex: 1;
  min-width: 0;
}
.search-form select {
  width: 145px;
}
.result-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(230px, 1fr));
  gap: 14px;
}
.comic-result,
.remote-result {
  padding: 18px;
  border: 1px solid var(--line);
  border-radius: 16px;
  background: var(--card);
  color: var(--ink);
  overflow-wrap: anywhere;
}
.comic-result {
  display: flex;
  gap: 9px;
  flex-direction: column;
  text-decoration: none;
}
.comic-result span,
.remote-result p {
  color: var(--muted);
  font-size: 0.9rem;
}
.comic-result b,
.remote-result a {
  color: var(--accent);
}
.remote-result {
  margin: 12px 0;
}
.search-form button,
.comic-result {
  min-height: 44px;
}
@media (max-width: 540px) {
  .global-search h1 {
    font-size: 1.4rem;
  }
  .search-form {
    flex-wrap: wrap;
  }
  .search-form input {
    flex-basis: 100%;
  }
  .search-form select {
    flex: 1;
  }
  .result-grid {
    grid-template-columns: 1fr;
  }
}
</style>
