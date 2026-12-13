<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import {
  BookOpen,
  SlidersHorizontal,
  Clock3,
  LayoutGrid,
  List,
  Shuffle,
  ArrowDownAZ,
  ArrowLeft,
  ChevronLeft,
  ChevronRight,
  Pencil,
  X,
} from "lucide-vue-next";
import { request, useAdmin, ApiError } from "./store";
import SourceCover from "./SourceCover.vue";
import Reader from "./Reader.vue";
import SeriesPersonal from "./SeriesPersonal.vue";
import SeriesFollow from "./SeriesFollow.vue";
import SeriesMetadata from "./SeriesMetadata.vue";
const readerBookmark = ref("");
const readerID = ref(""),
  readerSource = ref("");
function readBook(id: string, source = "") {
  location.hash = "read/" + id + (source ? "?source=" + source : "");
  route();
}
function closeReader(seriesId: string) {
  readerID.value = "";
  readerSource.value = "";
  if (seriesId) open(seriesId);
  else back();
}
type Work = {
  id: string;
  root_id: string;
  title: string;
  chinese_title: string;
  display_title: string;
  translation_note: string;
  author: string;
  description: string;
  aliases: string[];
  tags: string[];
  status: string;
  revision: number;
  cover: string;
  custom_cover: boolean;
  books: number;
  sources: number;
  pages: number;
  created_at: string;
  activity?: string;
  updated_at: string;
};
type Volume = {
  id: string;
  number: string;
  kind: string;
  position: number;
  edition_id: string;
  edition: string;
  publisher: string;
  language: string;
  source_id: string;
  path: string;
  format: string;
  pages: number;
  parts: number;
  missing: boolean;
  issue: string;
};
type Detail = Work & {
  volumes: Volume[];
  gaps: string[];
  collection_links: Record<string, string>;
  prefer_collections: boolean;
};
async function toggleCollections(d: Detail) {
  saving.value = true;
  try {
    await request(
      "personal/collections/" + d.id,
      d.prefer_collections ? "DELETE" : "PUT",
    );
    d.prefer_collections = !d.prefer_collections;
  } catch (e) {
    handle(e);
  } finally {
    saving.value = false;
  }
}
const admin = useAdmin(),
  roots = ref<{ id: string; name: string }[]>([]),
  items = ref<Work[]>([]),
  total = ref(0),
  page = ref(1),
  size = 24;
const root = ref(""),
  q = ref(""),
  author = ref(""),
  tag = ref(""),
  status = ref(""),
  format = ref(""),
  sort = ref("added"),
  seed = ref(String(Math.random()));
const mode = ref("grid"),
  coverSize = ref(170),
  busy = ref(false),
  error = ref(""),
  notice = ref(""),
  detail = ref<Detail>(),
  edit = ref(false),
  saving = ref(false);
const draft = ref({
  title: "",
  chinese_title: "",
  translation_note: "",
  author: "",
  description: "",
  aliases: "",
  tags: "",
  status: "",
  cover: "",
  image: "",
  clear_image: false,
});
const selected = ref<string[]>([]),
  splitTitle = ref(""),
  mergeTarget = ref(""),
  mergeOptions = ref<Work[]>([]);
let generation = 0,
  detailGeneration = 0,
  timer: ReturnType<typeof setTimeout> | undefined;
const pages = computed(() => Math.max(1, Math.ceil(total.value / size)));
const volumes = computed(
  () =>
    detail.value?.volumes.filter(
      (v, i, a) =>
        a.findIndex((x) => x.id === v.id) === i &&
        (edit.value ||
          !detail.value?.prefer_collections ||
          !detail.value.collection_links[v.id]),
    ) || [],
);
const filtersOpen = ref(false);
const filterCount = computed(
  () =>
    [q, author, tag, status, format].filter((field) => field.value.trim())
      .length,
);
const shelfOrders = [
  { key: "added", label: "最近添加", icon: BookOpen },
  { key: "updated", label: "最近更新", icon: Clock3 },
  { key: "title", label: "按名称", icon: ArrowDownAZ },
  { key: "random", label: "随机推荐", icon: Shuffle },
];
function handle(e: unknown) {
  if (e instanceof ApiError && e.status === 401) {
    admin.$reset();
    admin.page = "login";
  }
  error.value = e instanceof Error ? e.message : "连接失败，请重试";
}
async function load() {
  const n = ++generation;
  busy.value = true;
  error.value = "";
  try {
    const params = new URLSearchParams({
      root: root.value,
      q: q.value,
      author: author.value,
      tag: tag.value,
      status: status.value,
      format: format.value,
      sort: sort.value,
      seed: seed.value,
      page: String(page.value),
      size: String(size),
    });
    const data = await request<{ items: Work[]; total: number }>(
      "shelf?" + params,
    );
    if (n === generation) {
      items.value = data.items || [];
      total.value = data.total;
    }
  } catch (e) {
    if (n === generation) handle(e);
  } finally {
    if (n === generation) busy.value = false;
  }
}
async function open(id: string) {
  const n = ++detailGeneration;
  error.value = "";
  edit.value = false;
  selected.value = [];
  try {
    const d = await request<Detail>("shelf/" + id);
    if (n !== detailGeneration) return;
    detail.value = d;
    location.hash = "work/" + id;
    window.scrollTo({ top: 0 });
  } catch (e) {
    handle(e);
  }
}
function back() {
  ++detailGeneration;
  detail.value = undefined;
  edit.value = false;
  location.hash = "";
  load();
}
function route() {
  const reading = location.hash.match(
    /^#read\/([a-f0-9-]{36})(?:\?source=([a-f0-9-]{36})(?:&bookmark=([a-f0-9-]{36}))?)?$/i,
  );
  if (reading) {
    readerID.value = reading[1]!;
    readerSource.value = reading[2] || "";
    readerBookmark.value = reading[3] || "";
    return;
  }
  readerID.value = "";
  readerSource.value = "";
  const id = location.hash.match(/^#work\/([a-f0-9-]{36})$/i)?.[1];
  if (id) {
    if (detail.value?.id !== id) open(id);
  } else {
    ++detailGeneration;
    detail.value = undefined;
    edit.value = false;
  }
}
async function beginEdit() {
  if (!detail.value) return;
  const d = detail.value;
  draft.value = {
    title: d.title,
    chinese_title: d.chinese_title || "",
    translation_note: d.translation_note || "",
    author: d.author,
    description: d.description,
    aliases: d.aliases.join("，"),
    tags: d.tags.join("，"),
    status: d.status,
    cover: d.cover,
    image: "",
    clear_image: false,
  };
  edit.value = true;
  notice.value = "";
  mergeTarget.value = "";
  splitTitle.value = "";
  try {
    const r = await request<{ items: Work[] }>(
      "shelf?" +
        new URLSearchParams({ root: d.root_id, size: "60", sort: "title" }),
    );
    mergeOptions.value = (r.items || []).filter((x) => x.id !== d.id);
  } catch (e) {
    handle(e);
  }
}
async function upload(ev: Event) {
  const file = (ev.target as HTMLInputElement).files?.[0];
  if (!file) return;
  if (file.size > 2 * 1024 * 1024) {
    error.value = "自定义封面不能超过 2 MiB";
    return;
  }
  try {
    const bytes = new Uint8Array(await file.arrayBuffer());
    let s = "";
    for (const b of bytes) s += String.fromCharCode(b);
    draft.value.image = btoa(s);
    draft.value.clear_image = false;
    notice.value = "封面已选择，保存后生效";
  } catch (e) {
    handle(e);
  }
}
async function save() {
  if (!detail.value || saving.value) return;
  saving.value = true;
  error.value = "";
  const id = detail.value.id;
  try {
    const split = (s: string) => [
      ...new Set(
        s
          .split(/[,，\n]/)
          .map((x) => x.trim())
          .filter(Boolean),
      ),
    ];
    await request("shelf/" + id, "PUT", {
      ...draft.value,
      aliases: split(draft.value.aliases),
      tags: split(draft.value.tags),
      revision: detail.value.revision,
    });
    await open(id);
    notice.value = "作品信息已保存";
    await load();
  } catch (e) {
    handle(e);
  } finally {
    saving.value = false;
  }
}
async function structure(
  action: "split" | "merge" | "order",
  books = selected.value,
) {
  if (!detail.value || saving.value) return;
  saving.value = true;
  error.value = "";
  const id = detail.value.id;
  try {
    await request("shelf/" + id + "/structure", "PUT", {
      revision: detail.value.revision,
      action,
      books,
      target: mergeTarget.value,
      title: splitTitle.value,
    });
    if (action === "merge") {
      await open(mergeTarget.value);
    } else await open(id);
    notice.value = "整理已保存";
    await load();
  } catch (e) {
    handle(e);
  } finally {
    saving.value = false;
  }
}
function move(i: number, delta: number) {
  const ids = volumes.value.map((x) => x.id),
    j = i + delta;
  if (j < 0 || j >= ids.length) return;
  [ids[i], ids[j]] = [ids[j]!, ids[i]!];
  structure("order", ids);
}
function chooseSort(value: string) {
  sort.value = value;
  seed.value = String(Math.random());
  page.value = 1;
  load();
}
function reset() {
  q.value = author.value = tag.value = status.value = format.value = "";
  root.value = "";
}
watch([root, q, author, tag, status, format], () => {
  page.value = 1;
  clearTimeout(timer);
  timer = setTimeout(load, 220);
});
onMounted(async () => {
  try {
    roots.value = await request("libraries");
  } catch (e) {
    handle(e);
  }
  await load();
  route();
  window.addEventListener("hashchange", route);
});
onUnmounted(() => {
  generation++;
  detailGeneration++;
  clearTimeout(timer);
  window.removeEventListener("hashchange", route);
});
</script>
<template>
  <Reader
    v-if="readerID"
    :key="readerID + readerSource + readerBookmark"
    :bookmark-id="readerBookmark"
    :book-id="readerID"
    :source-id="readerSource"
    @close="closeReader"
  />
  <main v-else class="panel shelf-shell" :class="{ 'shelf-browser': !detail }">
    <div class="shelf-main">
      <p v-if="error" role="alert" class="shelf-alert">
        {{ error }}
        <button @click="detail ? open(detail.id) : load()">重试</button>
      </p>
      <p v-if="notice" role="status">{{ notice }}</p>
      <template v-if="detail">
        <div class="shelf-toolbar">
          <button @click="back"><ArrowLeft :size="17" />返回书架</button
          ><button v-if="admin.canManage" @click="beginEdit">
            <Pencil :size="17" />编辑与整理
          </button>
        </div>
        <div class="work-hero">
          <div class="detail-cover">
            <img
              v-if="detail.custom_cover"
              :src="`/api/v1/shelf/${detail.id}/cover?cs_static=cover&v=${detail.revision}`"
              :alt="detail.title"
            /><SourceCover
              v-else-if="detail.cover"
              :key="detail.cover + detail.revision"
              :id="detail.cover"
              format="ZIP"
              :pages="1"
              :missing="false"
              :revision="String(detail.revision)"
            /><span v-else>暂无封面</span>
          </div>
          <div>
            <span class="chapter">COMICSHELF / SERIES</span>
            <h1>{{ detail.display_title || detail.title }}</h1>
            <p
              v-if="
                detail.chinese_title && detail.chinese_title !== detail.title
              "
              class="original-title"
            >
              {{ detail.title }}
            </p>
            <small v-if="detail.translation_note">{{
              detail.translation_note
            }}</small>
            <p>
              {{
                [detail.author?.trim(), detail.status || "状态未标注"]
                  .filter(Boolean)
                  .join(" · ")
              }}
            </p>
            <p v-if="detail.aliases.length">
              又名：{{ detail.aliases.join(" / ") }}
            </p>
            <div class="tag-row">
              <span v-for="t in detail.tags" :key="t">{{ t }}</span>
            </div>
            <p class="work-description">
              {{
                detail.description ||
                "这部作品还没有简介，可以在「编辑与整理」中补充。"
              }}
            </p>
            <strong
              >{{ detail.books }} 册 · {{ detail.sources }} 个来源 ·
              {{ detail.pages.toLocaleString() }} 页</strong
            >
            <p>选择下方卷册即可开始阅读，已有进度会自动恢复。</p>
            <SeriesPersonal :key="detail.id" :series-id="detail.id" />
            <SeriesFollow
              :key="'follow-' + detail.id"
              :series-id="detail.id"
              :volumes="detail.volumes"
            />
            <SeriesMetadata
              :key="'metadata-' + detail.id"
              :series-id="detail.id"
              :volumes="detail.volumes"
            />
          </div>
        </div>
        <form v-if="edit" class="work-editor" @submit.prevent="save">
          <div class="shelf-toolbar">
            <h2>作品资料</h2>
            <button type="button" @click="edit = false" aria-label="关闭编辑">
              <X :size="18" />
            </button>
          </div>
          <div class="edit-grid">
            <label
              >中文展示名<input
                v-model="draft.chinese_title"
                maxlength="300"
                placeholder="优先显示；留空则使用原名"
            /></label>
            <label
              >译名说明<input
                v-model="draft.translation_note"
                maxlength="300"
                placeholder="例如：暂译，可手动修正"
            /></label>
            <label
              >原始作品名称<input
                v-model="draft.title"
                required
                maxlength="300" /></label
            ><label>作者<input v-model="draft.author" maxlength="300" /></label
            ><label>别名（逗号分隔）<input v-model="draft.aliases" /></label
            ><label>标签（逗号分隔）<input v-model="draft.tags" /></label
            ><label
              >状态<select v-model="draft.status">
                <option value="">未标注</option>
                <option>连载中</option>
                <option>已完结</option>
                <option>暂停</option>
                <option
                  v-if="
                    draft.status &&
                    !['连载中', '已完结', '暂停'].includes(draft.status)
                  "
                >
                  {{ draft.status }}
                </option>
              </select></label
            ><label
              >使用来源封面<select v-model="draft.cover">
                <option value="">自动选择</option>
                <option
                  v-for="v in detail.volumes"
                  :key="v.source_id"
                  :value="v.source_id"
                >
                  {{ v.path }}
                </option>
              </select></label
            >
          </div>
          <label
            >简介<textarea
              v-model="draft.description"
              maxlength="4000"
              rows="4"
            />
          </label>
          <label
            >上传自定义封面（JPEG / PNG / WebP / GIF，最多 2 MiB）<input
              type="file"
              accept="image/jpeg,image/png,image/webp,image/gif"
              @change="upload"
          /></label>
          <label v-if="detail.custom_cover" class="check-label"
            ><input
              type="checkbox"
              v-model="draft.clear_image"
            />移除自定义封面，使用来源封面</label
          >
          <button class="primary" :disabled="saving">
            {{ saving ? "正在保存…" : "保存作品信息" }}
          </button>
        </form>
        <div class="volume-heading">
          <h2>卷册与版本</h2>
          <small>同卷多来源保留，可展开查看</small>
        </div>
        <div
          v-if="
            !edit &&
            (detail.prefer_collections ||
              Object.keys(detail.collection_links || {}).length)
          "
          class="action-row"
        >
          <button :disabled="saving" @click="toggleCollections(detail)">
            {{ detail.prefer_collections ? "恢复单卷显示" : "优先显示合集" }}
          </button>
          <small
            >同版本可折叠
            {{
              Object.keys(detail.collection_links).length
            }}
            本单册。按编号和平均页数推断，未逐页核对。原文件和阅读记录保留。</small
          >
        </div>
        <p v-for="gap in detail.gaps" :key="gap" class="shelf-alert">
          {{ gap.replace(/[a-f0-9-]{36}\s*/i, "") }}（按已有卷号推断）
        </p>
        <div class="volume-list">
          <article v-for="(v, i) in volumes" :key="v.id" class="volume-row">
            <input
              v-if="edit"
              type="checkbox"
              :value="v.id"
              v-model="selected"
              :aria-label="`选择${v.number || v.kind}`"
            />
            <div class="volume-info">
              <strong>{{
                v.number ? `第 ${v.number} ${v.kind}` : v.kind || "单册"
              }}</strong>
              <p>
                {{
                  [v.edition || "默认版本", v.publisher, v.language]
                    .filter(Boolean)
                    .join(" · ")
                }}
              </p>
              <details>
                <summary>
                  {{ detail.volumes.filter((x) => x.id === v.id).length }}
                  个来源
                </summary>
                <div
                  v-for="s in detail.volumes.filter((x) => x.id === v.id)"
                  :key="s.source_id"
                  class="source-line"
                >
                  <span
                    >{{ s.format }} ·
                    {{
                      s.format === "EPUB" ? s.parts + " 章节" : s.pages + " 页"
                    }}
                    <b v-if="s.missing">来源缺失</b
                    ><b v-else-if="s.issue">{{ s.issue }}</b></span
                  >
                  <p>{{ s.path }}</p>
                  <button
                    v-if="
                      !s.missing && !s.issue && (s.pages > 0 || s.parts > 0)
                    "
                    @click="readBook(v.id, s.source_id)"
                  >
                    使用此来源阅读
                  </button>
                </div>
              </details>
            </div>
            <button
              v-if="!edit"
              class="primary volume-read-button"
              :aria-label="`阅读${v.number ? '第 ' + v.number + ' ' + v.kind : v.kind || '单册'}`"
              :disabled="
                !detail.volumes.some(
                  (s) =>
                    s.id === v.id &&
                    !s.missing &&
                    !s.issue &&
                    (s.pages > 0 || s.parts > 0),
                )
              "
              @click="readBook(v.id)"
            >
              <BookOpen :size="18" aria-hidden="true" /><span>阅读</span>
            </button>
            <div v-if="edit" class="volume-actions">
              <button
                type="button"
                :disabled="saving || i === 0"
                @click="move(i, -1)"
              >
                上移</button
              ><button
                type="button"
                :disabled="saving || i === volumes.length - 1"
                @click="move(i, 1)"
              >
                下移
              </button>
            </div>
          </article>
        </div>
        <section v-if="edit" class="organize">
          <h2>整理作品</h2>
          <p>仅调整书架关联，漫画文件保持原样。拆分时先勾选卷册。</p>
          <div class="edit-grid">
            <label
              >拆分后的新作品名称<input
                v-model="splitTitle"
                maxlength="300"
              /><button
                :disabled="saving || !selected.length || !splitTitle.trim()"
                @click="structure('split')"
              >
                拆分选中的 {{ selected.length }} 册
              </button></label
            ><label
              >合并到同库作品<select v-model="mergeTarget">
                <option value="">选择目标作品</option>
                <option v-for="w in mergeOptions" :key="w.id" :value="w.id">
                  {{ w.display_title || w.title }}
                </option></select
              ><button
                :disabled="saving || !mergeTarget"
                @click="structure('merge')"
              >
                将本作品卷册合并到目标
              </button></label
            >
          </div>
        </section>
      </template>
      <template v-else>
        <div class="browse-bar">
          <div class="browse-heading">
            <h1>{{ root ? "当前资源库" : "全部漫画" }}</h1>
            <span aria-live="polite">{{
              busy ? "加载中" : `${total.toLocaleString()} 部`
            }}</span>
          </div>
          <div class="order-options" role="group" aria-label="作品排序">
            <button
              v-for="item in shelfOrders"
              :key="item.key"
              :aria-pressed="sort === item.key"
              @click="chooseSort(item.key)"
              :title="item.key === 'random' ? '再随机一次' : item.label"
            >
              <component :is="item.icon" :size="16" />{{ item.label }}
            </button>
          </div>
          <div class="browse-actions">
            <select v-model="root" aria-label="选择资源库">
              <option value="">所有资源库</option>
              <option v-for="r in roots" :key="r.id" :value="r.id">
                {{ r.name }}
              </option>
            </select>
            <button
              class="filter-toggle"
              :aria-expanded="filtersOpen"
              aria-controls="shelf-filters"
              @click="filtersOpen = !filtersOpen"
            >
              <SlidersHorizontal :size="16" />筛选{{ filterCount || "" }}
            </button>
            <label v-if="mode === 'grid'" class="size-control"
              >封面<input
                v-model.number="coverSize"
                type="range"
                min="130"
                max="240"
                step="10"
                aria-label="封面宽度"
            /></label>
            <div class="view-switch" role="group" aria-label="书架视图">
              <button
                :aria-pressed="mode === 'grid'"
                @click="mode = 'grid'"
                aria-label="网格视图"
                title="网格视图"
              >
                <LayoutGrid :size="18" />
              </button>
              <button
                :aria-pressed="mode === 'list'"
                @click="mode = 'list'"
                aria-label="列表视图"
                title="列表视图"
              >
                <List :size="18" />
              </button>
            </div>
          </div>
        </div>
        <div
          v-show="filtersOpen"
          id="shelf-filters"
          class="filter-panel"
          @keydown.esc="filtersOpen = false"
        >
          <div class="edit-grid">
            <label
              >书架内查找<input
                v-model="q"
                type="search"
                placeholder="书名、别名、作者或标签"
            /></label>
            <label>作者<input v-model="author" placeholder="作者名" /></label
            ><label>标签<input v-model="tag" placeholder="完整标签名" /></label
            ><label
              >格式<select v-model="format">
                <option value="">全部格式</option>
                <option
                  v-for="f in [
                    'ZIP',
                    'RAR4',
                    'RAR5',
                    '7Z',
                    'IMAGES',
                    'PDF',
                    'EPUB',
                  ]"
                  :key="f"
                >
                  {{ f }}
                </option>
              </select></label
            ><label
              >状态<input v-model="status" placeholder="例如：已完结"
            /></label>
          </div>
          <div class="filter-buttons">
            <button @click="reset">清除筛选</button
            ><button class="primary" @click="filtersOpen = false">收起</button>
          </div>
        </div>
        <div
          :class="['book-grid', { 'book-list': mode === 'list' }]"
          :style="{ '--cover-size': coverSize + 'px' }"
          :aria-busy="busy"
        >
          <button
            v-for="w in items"
            :key="w.id"
            class="book-card"
            @click="open(w.id)"
          >
            <div class="card-cover">
              <img
                v-if="w.custom_cover"
                loading="lazy"
                :src="`/api/v1/shelf/${w.id}/cover?cs_static=cover&v=${w.revision}`"
                :alt="w.title"
              /><SourceCover
                v-else-if="w.cover"
                :key="w.cover + w.revision"
                :id="w.cover"
                format="ZIP"
                :pages="1"
                :missing="false"
                :revision="String(w.revision)"
              />
              <div v-else class="empty-cover">
                <BookOpen :size="32" /><span>暂无封面</span>
              </div>
              <span v-if="w.activity" class="absolute left-2 top-2 z-10 rounded-md px-2 py-1 text-xs font-semibold text-white" :class="w.activity === '新增' ? 'bg-emerald-700' : 'bg-violet-700'">{{ w.activity }}</span>
              <span class="book-count">{{ w.books }} 册</span>
            </div>
            <div class="card-copy">
              <strong>{{ w.display_title || w.title }}</strong>
              <p
                v-if="w.chinese_title && w.chinese_title !== w.title"
                class="original-title"
              >
                {{ w.title }}
              </p>
              <p v-if="w.author?.trim()">{{ w.author.trim() }}</p>
              <small v-if="mode === 'list'"
                >{{ w.status || "状态未标注" }} ·
                {{ w.pages.toLocaleString() }} 页 ·
                {{ w.sources }} 个来源</small
              >
              <div v-if="mode === 'list'" class="tag-row">
                <span v-for="t in w.tags" :key="t">{{ t }}</span>
              </div>
            </div>
          </button>
        </div>
        <section v-if="!items.length && !busy" class="empty-shelf">
          <BookOpen :size="40" />
          <h2>
            {{
              q || author || tag || status || format
                ? "没有找到匹配的作品"
                : "书架等待新的故事"
            }}
          </h2>
          <p>
            {{
              admin.canManage
                ? "可以调整筛选条件，或进入管理中心检查资源库。"
                : "可以调整筛选条件；如果尚未获得资源库权限，请联系管理员。"
            }}
          </p>
          <button v-if="admin.canManage" @click="admin.page = 'libraries'">
            管理资源库
          </button>
        </section>
        <div v-if="total" class="pagination">
          <button
            :disabled="page <= 1 || busy"
            @click="
              page--;
              load();
            "
          >
            <ChevronLeft :size="18" />上一页</button
          ><span>{{ page }} / {{ pages }}</span
          ><button
            :disabled="page >= pages || busy"
            @click="
              page++;
              load();
            "
          >
            下一页<ChevronRight :size="18" />
          </button>
        </div>
      </template>
    </div>
  </main>
</template>
<style scoped>
.panel.shelf-shell.shelf-browser {
  max-width: none;
  margin: 0;
  container-type: inline-size;
}
.shelf-toolbar button,
.pagination button,
.browse-bar,
.browse-heading,
.order-options,
.browse-actions,
.view-switch,
.browse-bar button,
.filter-buttons {
  display: flex;
  align-items: center;
  gap: 8px;
}
.browse-bar,
.filter-panel {
  padding: 10px 14px;
  border: 1px solid var(--line);
  border-radius: 14px;
  background: color-mix(in srgb, var(--card) 95%, transparent);
  margin: 0 0 16px;
}
.browse-bar {
  gap: 18px;
  flex-wrap: wrap;
  font-size: 14px;
  white-space: nowrap;
}
.browse-heading h1 {
  font-size: 21px;
  line-height: 1.35;
  margin: 0;
  color: var(--ink);
  font-weight: 700;
}
.browse-heading span {
  background: color-mix(in srgb, var(--brand) 10%, var(--card));
  color: var(--brand);
  border-radius: 20px;
  padding: 3px 9px;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.browse-actions {
  margin-left: auto;
  min-width: 0;
  gap: 10px;
}
.browse-bar button {
  justify-content: center;
  gap: 6px;
  padding: 0 11px;
  color: var(--muted);
  font-weight: 550;
  height: 38px;
  transition:
    background-color 0.15s,
    color 0.15s;
}
.browse-bar button:hover,
.browse-bar button[aria-expanded="true"] {
  color: var(--brand);
  background: var(--tint);
}
.order-options {
  gap: 2px;
}
.order-options button[aria-pressed="true"] {
  background: color-mix(in srgb, var(--brand) 12%, var(--card));
  color: var(--brand);
  font-weight: 650;
}
.browse-actions select {
  width: clamp(130px, 11vw, 175px);
  margin: 0;
  text-overflow: ellipsis;
}
.filter-toggle {
  border: 1px solid var(--line);
}
.view-switch {
  gap: 2px;
  background: var(--bg);
  border: 1px solid var(--line);
  border-radius: 10px;
  padding: 2px;
}
.view-switch button {
  width: 36px;
  height: 36px;
  padding: 0;
}
.view-switch button[aria-pressed="true"] {
  color: var(--brand);
  background: var(--card);
  box-shadow: 0 1px 4px #1019421c;
}
.filter-panel .edit-grid {
  grid-template-columns: 1.5fr repeat(4, minmax(0, 1fr));
  margin: 4px 0 12px;
  gap: 12px;
}
.filter-panel label {
  font-size: 13px;
  min-width: 0;
  display: grid;
  gap: 6px;
}
.filter-panel .edit-grid label :is(input, select) {
  margin: 0;
  align-self: start;
}
.filter-buttons {
  justify-content: flex-end;
}
.filter-buttons button {
  padding: 6px 14px;
}
@container (max-width:1180px) {
  .browse-bar {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 6px 10px;
  }
  .order-options {
    grid-row: 2;
    grid-column: 1/-1;
  }
  .browse-heading h1 {
    font-size: 19px;
  }
}
@container (max-width:760px) {
  .filter-panel .edit-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .filter-panel label:first-child {
    grid-column: 1/-1;
  }
  .browse-bar .size-control {
    display: none;
  }
  .browse-heading h1 {
    font-size: 17px;
  }
  .browse-bar {
    padding: 8px;
    gap: 6px;
  }
  .order-options button {
    padding: 0 7px;
    flex: 1;
  }
  .browse-actions {
    gap: 6px;
  }
}
@container (max-width:560px) {
  .browse-bar {
    display: flex;
    gap: 6px;
  }
  .browse-heading {
    width: 100%;
    padding: 2px 5px;
  }
  .order-options {
    width: 100%;
  }
  .order-options button {
    padding: 0 2px;
    font-size: 13px;
  }
  .order-options svg {
    display: none;
  }
  .browse-actions {
    width: 100%;
  }
  .browse-actions select {
    flex: 1;
    width: 0;
  }
  .browse-bar button {
    height: 42px;
  }
  .browse-bar .view-switch button {
    width: 40px;
  }
  .book-grid:not(.book-list) {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px 12px;
  }
}
@container (min-width:450px) and (max-width:760px) {
  .book-grid:not(.book-list) {
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 16px 12px;
  }
}
@container (max-width:365px) {
  .filter-panel .edit-grid {
    grid-template-columns: 1fr;
  }
  .order-options button {
    font-size: 12px;
  }
}
.shelf-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  margin: 24px 0;
}
.size-control {
  display: flex;
  align-items: center;
  font-size: 12px;
  gap: 8px;
}
.size-control input {
  width: 80px;
  padding: 0;
}
.book-grid {
  display: grid;
  grid-template-columns: repeat(
    auto-fill,
    minmax(min(100%, var(--cover-size)), 1fr)
  );
  gap: 20px 16px;
}
.book-card {
  text-align: left;
  color: var(--ink);
  padding: 0;
  min-width: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  background: color-mix(in srgb, var(--card) 94%, transparent);
  box-shadow:
    0 2px 6px #16215c09,
    0 0 0 1px var(--line);
}
.book-grid:not(.book-list) .card-cover {
  width: 100%;
  border-radius: 0;
  box-shadow: none;
}
.book-list .book-card {
  gap: 16px;
  flex-direction: row;
  align-items: center;
  padding: 10px;
}
.book-card:hover {
  box-shadow:
    0 4px 15px #16215c19,
    0 0 0 1px var(--brand);
}
.book-card .card-copy {
  min-width: 0;
  width: 100%;
  padding: 10px 11px 12px;
  overflow-wrap: anywhere;
}
.book-card .card-copy strong {
  font-size: 15px;
  line-height: 1.45;
}
.book-card .card-copy p {
  display: block;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.book-card .book-count {
  background: #101628c9;
  color: white;
  font-size: 12px;
  font-weight: 500;
}
.card-cover {
  position: relative;
  aspect-ratio: 2/3;
  overflow: hidden;
  border-radius: 12px;
  background: var(--tint);
  box-shadow: 3px 6px 0 var(--line);
}
.card-cover img,
.detail-cover img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.card-cover :deep(.cover),
.detail-cover :deep(.cover) {
  width: 100%;
  height: 100%;
  aspect-ratio: auto;
}
.card-cover :deep(img),
.detail-cover :deep(img) {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.card-copy {
  padding: 14px 2px 0;
}
.card-copy strong {
  font-size: 16px;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.original-title {
  overflow-wrap: anywhere;
  color: var(--muted);
  font-size: 12px;
}
.card-copy .original-title {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.card-copy p {
  font-size: 12px;
  margin-top: 4px;
}
.book-count {
  position: absolute;
  bottom: 8px;
  right: 8px;
  background: var(--card);
  color: var(--ink);
  border-radius: 6px;
  padding: 2px 8px;
  font-size: 11px;
}
.empty-cover {
  height: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 14px;
  color: var(--muted);
}
.filter-panel {
  margin-top: -6px;
}
summary {
  cursor: pointer;
}
.edit-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
  margin: 16px 0;
}
select,
textarea {
  width: 100%;
  background: var(--card);
  color: var(--ink);
  border: 1px solid var(--line);
  border-radius: 9px;
  padding: 10px;
  font: inherit;
  min-width: 0;
}
.pagination {
  display: flex;
  justify-content: center;
  align-items: center;
  gap: 20px;
  margin: 36px 0;
}
.book-list {
  display: flex;
  flex-direction: column;
  gap: 18px;
}
.book-list .card-cover {
  width: 90px;
  flex-shrink: 0;
}
.book-list .card-copy {
  padding-top: 8px;
}
.work-hero {
  display: grid;
  grid-template-columns: minmax(120px, 220px) minmax(0, 1fr);
  gap: 28px;
  margin: 28px 0;
}
.detail-cover {
  aspect-ratio: 2/3;
  background: var(--tint);
  border-radius: 14px;
  overflow: hidden;
  align-self: start;
}
.work-description {
  white-space: pre-wrap;
  margin: 20px 0;
  overflow-wrap: anywhere;
}
.tag-row {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 12px 0;
}
.tag-row span {
  font-size: 12px;
  background: var(--tint);
  color: var(--accent);
  border-radius: 6px;
  padding: 3px 9px;
}
.volume-heading {
  display: flex;
  justify-content: space-between;
  flex-wrap: wrap;
  margin: 32px 0 14px;
}
h2 {
  font-size: 20px;
  font-weight: 750;
}
.volume-row {
  display: flex;
  gap: 14px;
  padding: 18px;
  background: var(--card);
  border: 1px solid var(--line);
  border-radius: 12px;
  margin: 10px 0;
}
.volume-row .volume-read-button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  align-self: center;
  flex: 0 0 auto;
  gap: 8px;
  min-width: 104px;
  min-height: 44px;
  padding: 10px 20px;
  font-size: 14px;
  line-height: 1.4;
  white-space: nowrap;
}
.volume-read-button svg {
  display: block;
  flex-shrink: 0;
}
.volume-read-button:focus-visible {
  outline: 2px solid var(--brand);
  outline-offset: 3px;
}
.volume-info {
  min-width: 0;
  flex: 1;
}
.volume-row input[type="checkbox"],
.check-label input {
  width: 18px;
  flex-shrink: 0;
}
.source-line {
  padding: 10px 0;
  border-top: 1px solid var(--line);
  overflow-wrap: anywhere;
}
.source-line b {
  color: var(--pink);
  font-size: 12px;
}
.volume-info summary {
  color: var(--accent);
  font-size: 13px;
  margin-top: 8px;
}
.volume-actions {
  display: flex;
  align-items: center;
  gap: 5px;
}
.work-editor label {
  margin-bottom: 12px;
}
.work-editor .shelf-toolbar {
  margin-top: 0;
}
.check-label {
  display: flex;
  gap: 10px;
  align-items: center;
}
.shelf-alert {
  padding: 12px;
  background: var(--tint);
  color: var(--pink);
  border-radius: 9px;
}
.empty-shelf {
  text-align: center;
}
.empty-shelf svg {
  margin: 0 auto 16px;
}
.organize button {
  margin-top: 12px;
}
.organize {
  margin-bottom: 28px;
}
@media (max-width: 600px) {
  .volume-row {
    flex-wrap: wrap;
    padding: 16px;
    gap: 14px;
  }
  .volume-row .volume-read-button {
    flex-basis: 100%;
    width: 100%;
    min-height: 46px;
  }
}
@media (max-width: 760px) {
  .book-list .book-card {
    gap: 12px;
  }
  .book-card .card-copy strong {
    font-size: 14px;
  }
  .work-hero {
    grid-template-columns: 120px minmax(0, 1fr);
    gap: 16px;
  }
  .work-hero h1 {
    font-size: 23px;
  }
  .edit-grid {
    grid-template-columns: 1fr;
  }
  .size-control {
    display: none;
  }
  .volume-actions {
    flex-direction: column;
  }
  .work-description {
    margin: 12px 0;
  }
}
</style>
