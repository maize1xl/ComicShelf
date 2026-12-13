<script setup lang="ts">
import { ref, computed, onMounted, nextTick } from "vue";
import { request, ApiError, useAdmin } from "./store";
import SourceCover from "./SourceCover.vue";
import { ChevronDown, PencilLine, LibraryBig } from "lucide-vue-next";
type Meta = {
  title: string;
  author: string;
  publisher: string;
  edition: string;
  kind: string;
  number: string;
  origin: string;
  review: string;
  language: string;
  group: string;
  status: string;
  declared: string;
};
type Book = {
  id: string;
  path: string;
  format: string;
  pages: number;
  parts: number;
  missing: boolean;
  issue: string;
  duplicate: boolean;
  meta: Meta;
  locked: boolean;
  encoding: string;
  version: number;
};
type Series = {
  title: string;
  books: Book[];
  pages: number;
  gaps: string[] | null;
  review: boolean;
};
const props = defineProps<{ root: string; revision: string | null }>();
const emit = defineEmits<{ rescan: [] }>();
const admin = useAdmin();
const works = ref<Series[]>([]),
  pending = ref<Book[]>([]),
  query = ref(""),
  tab = ref("全部"),
  error = ref(""),
  notice = ref(""),
  busy = ref(false),
  editing = ref<Book>(),
  dialog = ref<HTMLDialogElement>();
const fields = [
  ["title", "作品名"],
  ["author", "作者"],
  ["number", "编号或范围"],
  ["edition", "版本"],
  ["publisher", "出版社"],
  ["language", "语言"],
  ["group", "汉化组"],
  ["status", "连载状态"],
] as const;
const filtered = computed(() =>
  works.value.filter(
    (s) =>
      (tab.value === "全部" ||
        (tab.value === "待复核" && s.review) ||
        (tab.value === "缺卷" && s.gaps?.length) ||
        (tab.value === "重复" && s.books.some((b) => b.duplicate))) &&
      s.books.some(matches),
  ),
);
function matches(b: Book) {
  return [b.path, b.format, ...Object.values(b.meta)]
    .join(" ")
    .toLowerCase()
    .includes(query.value.trim().toLowerCase());
}
const rows = computed(() => [
  ...(tab.value === "全部" || tab.value === "待复核"
    ? pending.value.filter(matches).map((b) => ({
        title: b.path.split("/").pop() || b.path,
        books: [b],
        pages: b.pages,
        gaps: null,
        review: true,
        pending: true,
      }))
    : []),
  ...filtered.value.map((s) => ({ ...s, pending: false })),
]);
function label(b: Book) {
  let m = b.meta;
  return m.kind === "单册"
    ? "单册"
    : m.kind === "特别篇"
      ? m.number || m.kind
      : `第 ${m.number || "?"} ${m.kind}`;
}
function report(e: unknown) {
  if (e instanceof ApiError && e.status === 401) {
    admin.$reset();
    admin.page = "login";
  }
  error.value = e instanceof Error ? e.message : "请求失败";
}
async function load() {
  busy.value = true;
  error.value = "";
  try {
    const data = await request<{ series: Series[]; pending: Book[] }>(
      `libraries/${props.root}/catalog`,
    );
    works.value = data.series || [];
    pending.value = data.pending || [];
  } catch (e) {
    report(e);
  } finally {
    busy.value = false;
  }
}
onMounted(load);
async function open(b: Book) {
  editing.value = { ...b, meta: { ...b.meta } };
  error.value = "";
  notice.value = "";
  await nextTick();
  dialog.value?.showModal();
}
async function save(reset = false) {
  const b = editing.value;
  if (!b || busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    const out = await request<{ rescan: boolean }>(
      `sources/${b.id}/metadata`,
      "PUT",
      { version: b.version, encoding: b.encoding, meta: b.meta, reset },
    );
    dialog.value?.close();
    editing.value = undefined;
    notice.value = reset ? "已恢复自动识别" : "修正已保存，重扫时保留";
    if (out.rescan) emit("rescan");
    else await load();
  } catch (e) {
    report(e);
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <div class="mt-5">
    <div class="flex items-center gap-2 mb-3">
      <LibraryBig :size="18" /><strong>{{ works.length }} 部作品</strong
      ><small>另有 {{ pending.length }} 个未归类来源</small>
    </div>
    <input
      v-model="query"
      aria-label="筛选作品"
      placeholder="搜索作品、作者、版本或文件名"
    />
    <div class="flex flex-wrap gap-2 my-4">
      <button
        v-for="name in ['全部', '待复核', '缺卷', '重复']"
        :key="name"
        :class="{ selected: tab === name }"
        :aria-pressed="tab === name"
        @click="tab = name"
      >
        {{ name }}
      </button>
    </div>
    <p role="status">{{ busy ? "正在载入…" : notice }}</p>
    <p v-if="!editing && error" role="alert">{{ error }}</p>
    <p v-if="!busy && !rows.length">暂无符合条件的作品</p>
    <details v-for="s in rows" :key="s.books[0]!.id">
      <summary>
        <SourceCover
          :id="s.books[0]!.id"
          :format="s.books[0]!.format"
          :pages="
            s.books[0]!.format === 'EPUB'
              ? s.books[0]!.parts
              : s.books[0]!.pages
          "
          :missing="s.books[0]!.missing"
          :revision="revision"
        />
        <div class="min-w-0 break-words">
          <strong>{{ s.title }}</strong>
          <p>
            {{
              [
                s.books[0]!.meta.author?.trim(),
                s.books[0]!.meta.publisher,
                s.books[0]!.meta.status,
              ]
                .filter(Boolean)
                .join(" · ")
            }}
          </p>
          <small
            >{{ s.books.length }} 个来源 ·
            {{
              s.pages ? s.pages.toLocaleString() + " 页" : "按书脊阅读"
            }}</small
          >
          <p class="warn" v-if="s.review">
            {{
              s.pending
                ? s.books[0]!.issue || "来源缺失"
                : s.gaps?.join(" · ") || "待复核"
            }}
          </p>
        </div>
        <ChevronDown :size="18" />
      </summary>
      <div v-for="b in s.books" :key="b.id" class="unit">
        <div class="min-w-0 break-all">
          <strong>{{ label(b) }}</strong> · {{ b.format }} ·
          {{ b.format === "EPUB" ? b.parts + " 节" : b.pages + " 页" }}
          <p>
            {{
              [
                b.meta.edition,
                b.meta.language,
                b.meta.group,
                b.meta.origin,
                b.meta.declared ? "目录标注 " + b.meta.declared : "",
              ]
                .filter(Boolean)
                .join(" · ")
            }}
          </p>
          <p class="warn">
            {{
              [
                b.issue,
                b.meta.review,
                b.duplicate ? "同卷多来源，已全部保留" : "",
              ]
                .filter(Boolean)
                .join(" · ")
            }}
          </p>
          <small>{{ b.path }}</small>
        </div>
        <button
          v-if="!b.missing"
          @click="open(b)"
          :aria-label="'修正 ' + b.path"
        >
          <PencilLine :size="16" />修正
        </button>
      </div>
    </details>
    <Teleport to="body"
      ><dialog ref="dialog" @close="editing = undefined">
        <form v-if="editing" @submit.prevent="save()">
          <h2 class="text-xl font-bold">修正来源识别信息</h2>
          <p class="break-all">{{ editing.path }}</p>
          <p>
            仅更新数据库，重扫保留。已入书架的作品资料与归属保持不变，请在书架详情中编辑与整理。
          </p>
          <div class="grid sm:grid-cols-2 gap-3 mt-4">
            <label v-for="[key, text] in fields" :key="key"
              >{{ text
              }}<input
                v-model="editing.meta[key]"
                :required="key === 'title'"
                maxlength="300"
            /></label>
            <label
              >类型<select v-model="editing.meta.kind">
                <option
                  v-for="kind in ['单册', '卷', '话', '特别篇']"
                  :key="kind"
                >
                  {{ kind }}
                </option>
              </select></label
            >
            <label v-if="editing.format === 'ZIP'"
              >包内编码<select v-model="editing.encoding">
                <option value="">自动</option>
                <option value="big5">Big5</option>
                <option value="gb18030">GB18030</option>
                <option value="sjis">Shift-JIS</option>
              </select></label
            >
          </div>
          <p v-if="editing.format === 'ZIP'">更改编码后将重新扫描本目录。</p>
          <p role="alert" v-if="error">{{ error }}</p>
          <div class="flex flex-wrap gap-3 mt-5">
            <button
              type="button"
              v-if="editing.locked"
              @click="save(true)"
              :disabled="busy"
            >
              恢复自动识别</button
            ><button class="ml-auto" type="button" @click="dialog?.close()">
              取消</button
            ><button class="primary" :disabled="busy">保存并锁定</button>
          </div>
        </form>
      </dialog></Teleport
    >
  </div>
</template>
<style scoped>
summary {
  display: grid;
  grid-template-columns: clamp(52px, 12%, 82px) minmax(0, 1fr) auto;
  align-items: center;
  gap: 16px;
  cursor: pointer;
  padding: 16px 0;
}
summary::-webkit-details-marker {
  display: none;
}
details {
  border-top: 1px solid var(--line);
}
details[open] summary > svg {
  transform: rotate(180deg);
}
.unit {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  background: var(--tint);
  padding: 14px;
  border-radius: 12px;
  margin: 6px 0;
}
.unit button {
  display: flex;
  align-items: center;
  gap: 5px;
  flex-shrink: 0;
}
.warn {
  color: var(--accent);
  font-weight: 600;
}
dialog {
  width: min(94vw, 620px);
  margin: auto;
  background: var(--card);
  color: var(--ink);
  border-radius: 20px;
  max-height: 90dvh;
  overflow: auto;
}
dialog::backdrop {
  background: #16133688;
}
dialog form {
  margin: 0;
  box-shadow: none;
}
select {
  display: block;
  color: var(--ink);
  background: var(--bg);
  padding: 10px;
  border: 1px solid var(--line);
  width: 100%;
  border-radius: 10px;
  margin-top: 6px;
}
</style>
