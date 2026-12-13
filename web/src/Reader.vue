<script setup lang="ts">
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  watch,
} from "vue";
import {
  ArrowLeft,
  ChevronLeft,
  ChevronRight,
  Maximize,
  Minimize,
  Settings2,
  List,
  RotateCcw,
  Check,
  Play,
  Pause,
} from "lucide-vue-next";
import { ApiError, request, useAdmin } from "./store";
import BookText from "./BookText.vue";
const props = defineProps<{
  bookId: string;
  sourceId?: string;
  bookmarkId?: string;
}>();
const bookmarkNote = ref(""),
  bookmarkNotice = ref(""),
  personalBusy = ref(false);
async function addBookmark() {
  if (!manifest.value || personalBusy.value) return;
  personalBusy.value = true;
  bookmarkNotice.value = "";
  try {
    await request("personal/bookmarks", "POST", {
      book: props.bookId,
      ...snapshot(),
      note: bookmarkNote.value,
    });
    bookmarkNote.value = "";
    bookmarkNotice.value = "书签已保存，可在个人中心查看";
  } catch (e) {
    handle(e);
  } finally {
    personalBusy.value = false;
  }
}
async function saveDefaults() {
  if (personalBusy.value) return;
  personalBusy.value = true;
  try {
    const d = await request<{ preferences: { revision: number } }>("personal");
    await request("personal/preferences", "PUT", {
      mode: mode.value,
      direction: direction.value,
      fit: fit.value,
      zoom: zoom.value,
      revision: d.preferences.revision,
    });
    bookmarkNotice.value = "已设为默认阅读偏好";
  } catch (e) {
    handle(e);
  } finally {
    personalBusy.value = false;
  }
}
const emit = defineEmits<{ close: [seriesId: string] }>();
type Source = {
  id: string;
  path: string;
  format: string;
  total: number;
  media_version: number;
  missing: boolean;
  issue: string;
};
type Progress = {
  source: string;
  media_version: number;
  page: number;
  offset: number;
  locator: string;
  completed: boolean;
  mode: string;
  direction: string;
  fit: string;
  revision: number;
};
type Neighbor = { id: string; number: string; kind: string };
type Manifest = {
  page_ticket?: string;
  id: string;
  title: string;
  number: string;
  kind: string;
  series_id: string;
  edition: string;
  source: Source;
  sources: Source[];
  progress: Progress;
  zoom?: number;
  chapters?: string[];
  previous?: Neighbor;
  next?: Neighbor;
};
const manifest = ref<Manifest>(),
  page = ref(1),
  offset = ref(0),
  mode = ref("single"),
  direction = ref("rtl"),
  fit = ref("width"),
  completed = ref(false),
  jump = ref(1),
  zoom = ref(100);
const busy = ref(true),
  error = ref(""),
  saveState = ref(""),
  conflict = ref(false),
  settings = ref(false),
  toc = ref(false),
  chrome = ref(true),
  fullscreen = ref(false),
  autoSeconds = ref(12),
  playing = ref(false),
  singleCover = ref(true);
const reader = ref<HTMLElement>(),
  viewport = ref<HTMLElement>(),
  blocks = ref<{ text?: string; image?: number }[]>([]),
  chapterBusy = ref(false),
  chapterError = ref("");
const imageErrors = ref<Record<number, boolean>>({}),
  loaded = ref<Record<number, boolean>>({}),
  ratios = ref<Record<number, number>>({}),
  retryKey = ref(0);
let revision = 0,
  initialized = false,
  disposed = false,
  debounce: ReturnType<typeof setTimeout> | undefined,
  autoTimer: ReturnType<typeof setInterval> | undefined,
  chapterGeneration = 0,
  raf = 0;
let pending: Omit<Progress, "revision" | "locator"> | null = null,
  flight: Promise<void> | null = null,
  lastSent = "";
let observer: IntersectionObserver | undefined;
const visible = new Set<HTMLElement>();
const isEPUB = computed(() => manifest.value?.source.format === "EPUB");
const total = computed(() => manifest.value?.source.total || 1);
const continuous = computed(() => mode.value === "continuous" && !isEPUB.value);
const nextPreview = ref("");
watch(() => page.value >= total.value - 2 ? manifest.value?.next?.id : undefined, (id, _, cleanup) => {
  nextPreview.value = "";
  const net = (navigator as Navigator & { connection?: { saveData?: boolean; effectiveType?: string } }).connection;
  if (!id || net?.saveData || net?.effectiveType?.includes("2g")) return;
  let active = true;
  const timer = window.setTimeout(async () => {
    if (document.hidden) return;
    try {
      const book = await request<Manifest>(`books/${id}/reader`);
      const s = book.source;
      if (!active || !s || s.missing || s.issue || s.format === "EPUB") return;
      const n = Math.max(1, Math.min(s.total, book.progress?.page || 1));
      nextPreview.value = imageURL(book, n, 0);
    } catch { /* Optional preview must never interrupt reading. */ }
  }, 700);
  cleanup(() => { active = false; clearTimeout(timer); });
});
const pageNumbers = computed(() =>
  Array.from({ length: total.value }, (_, i) => i + 1),
);
const spread = computed(() =>
  mode.value === "double" &&
  !isEPUB.value &&
  !(singleCover.value && page.value === 1) &&
  page.value < total.value
    ? [page.value, page.value + 1]
    : [page.value],
);
const allLoaded = computed(() =>
  isEPUB.value
    ? !chapterBusy.value && !chapterError.value
    : spread.value.every((n) => loaded.value[n]),
);
function imageURL(book: Manifest, n: number, retry: number) {
  const s = book.source;
  const url = `/api/v1/sources/${s.id}/pages/${n}?cs_static=page&v=${s.media_version}&retry=${retry}`;
  const ticket = book.page_ticket;
  if (!ticket || new URLSearchParams(location.search).get('cdn') === 'off') return url;
  return `${url}&cs_ticket=${encodeURIComponent(ticket)}`;
}
function pageURL(n: number) {
  return imageURL(manifest.value!, n, retryKey.value);
}
function pageFailed(n: number, event: Event) {
  const img = event.target as HTMLImageElement;
  const url = new URL(img.src);
  if (url.searchParams.has('cs_ticket')) {
    url.searchParams.delete('cs_ticket');
    img.src = url.href;
    return;
  }
  imageErrors.value[n] = true;
}
function epubURL(n: number) {
  const s = manifest.value!.source;
  return `/api/v1/sources/${s.id}/parts/${page.value}/images/${n}?cs_static=epub-image&v=${s.media_version}&retry=${retryKey.value}`;
}
function handle(e: unknown) {
  if (e instanceof ApiError && e.status === 401) {
    useAdmin().$reset();
    useAdmin().page = "login";
  }
  error.value = e instanceof Error ? e.message : "连接失败，请重试";
}
function snapshot() {
  const s = manifest.value!.source;
  return {
    source: s.id,
    media_version: s.media_version,
    page: page.value,
    offset: offset.value,
    completed: completed.value,
    mode: mode.value,
    direction: direction.value,
    fit: fit.value,
  };
}
function queue() {
  if (!initialized || conflict.value) return;
  pending = snapshot();
  saveState.value = "待保存";
  clearTimeout(debounce);
  debounce = setTimeout(() => void flush(), 650);
}
function flush(): Promise<void> {
  clearTimeout(debounce);
  if (flight) return flight;
  if (!pending || conflict.value) return Promise.resolve();
  flight = (async () => {
    while (pending && !conflict.value) {
      const value = pending;
      pending = null;
      const sig = JSON.stringify(value);
      if (sig === lastSent) {
        saveState.value = "已保存";
        continue;
      }
      try {
        const res = await fetch(`/api/v1/books/${props.bookId}/progress`, {
          method: "PUT",
          headers: { "Content-Type": "application/json", "X-ComicShelf": "1" },
          body: JSON.stringify({ ...value, revision }),
          keepalive: true,
          signal: AbortSignal.timeout(15000),
        });
        if (!res.ok) {
          const body = await res.json();
          throw new ApiError(res.status, body.error);
        }
        revision = (await res.json()).revision;
        lastSent = sig;
        saveState.value = "已保存";
      } catch (e) {
        if (e instanceof ApiError && e.status === 409) {
          conflict.value = true;
          pending = null;
          saveState.value = e.message;
          playing.value = false;
        } else {
          pending = pending || value;
          saveState.value = "进度保存失败，可重试";
          if (e instanceof ApiError && e.status === 401) handle(e);
        }
        break;
      }
    }
  })().finally(() => {
    flight = null;
  });
  return flight;
}
async function load() {
  busy.value = true;
  error.value = "";
  initialized = false;
  chapterGeneration++;
  try {
    const d = await request<Manifest>(
      `books/${props.bookId}/reader` +
        (props.sourceId
          ? "?source=" +
            encodeURIComponent(props.sourceId) +
            (props.bookmarkId
              ? "&bookmark=" + encodeURIComponent(props.bookmarkId)
              : "")
          : ""),
    );
    if (disposed) return;
    manifest.value = d;
    revision = d.progress.revision;
    const p = d.progress;
    const same =
      p.source === d.source.id && p.media_version === d.source.media_version;
    page.value = same ? Math.min(p.page, d.source.total) : 1;
    offset.value = same ? p.offset : 0;
    completed.value = same && p.completed;
    mode.value = p.mode || "single";
    direction.value = p.direction || "rtl";
    fit.value = p.fit || "width";
    zoom.value = d.zoom || 100;
    jump.value = page.value;
    conflict.value = false;
    pending = null;
    lastSent = "";
    saveState.value = p.revision ? "已恢复进度" : "尚未开始";
    busy.value = false;
    await nextTick();
    await prepareView(true);
    initialized = true;
    queue();
  } catch (e) {
    handle(e);
  } finally {
    busy.value = false;
  }
}
async function chapter() {
  if (!manifest.value) return;
  const n = ++chapterGeneration;
  chapterBusy.value = true;
  chapterError.value = "";
  blocks.value = [];
  try {
    const doc = await request<{ blocks: { text?: string; image?: number }[] }>(
      `sources/${manifest.value.source.id}/parts/${page.value}`,
    );
    if (n !== chapterGeneration || disposed) return;
    blocks.value = doc.blocks || [];
    chapterBusy.value = false;
    await nextTick();
    restoreOffset();
  } catch (e) {
    if (n === chapterGeneration) {
      chapterError.value = e instanceof Error ? e.message : "章节读取失败";
      if (e instanceof ApiError && e.status === 401) handle(e);
    }
  } finally {
    if (n === chapterGeneration) chapterBusy.value = false;
  }
}
function restoreOffset() {
  if (!viewport.value) return;
  if (continuous.value) {
    const node = viewport.value.querySelector<HTMLElement>(
      `[data-page="${page.value}"]`,
    );
    if (node)
      viewport.value.scrollTop =
        node.offsetTop + offset.value * node.clientHeight;
  } else if (isEPUB.value) {
    viewport.value.scrollTop =
      offset.value *
      Math.max(0, viewport.value.scrollHeight - viewport.value.clientHeight);
  }
}
function observe() {
  observer?.disconnect();
  visible.clear();
  if (!continuous.value || !viewport.value) return;
  observer = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        if (entry.isIntersecting) visible.add(entry.target as HTMLElement);
        else visible.delete(entry.target as HTMLElement);
      }
      trackScroll();
    },
    { root: viewport.value, threshold: 0 },
  );
  viewport.value
    .querySelectorAll("[data-page]")
    .forEach((n) => observer!.observe(n));
}
async function prepareView(restore = false) {
  await nextTick();
  if (isEPUB.value) await chapter();
  else {
    observe();
    if (restore) restoreOffset();
    else if (viewport.value) viewport.value.scrollTop = 0;
  }
}
async function go(n: number) {
  if (!manifest.value || !Number.isFinite(n)) return;
  const target = Math.max(1, Math.min(total.value, Math.trunc(n)));
  page.value = target;
  jump.value = target;
  offset.value = 0;
  completed.value = false;
  if (continuous.value) {
    await nextTick();
    restoreOffset();
  } else await prepareView();
  queue();
}
async function step(delta: number) {
  playing.value = false;
  const count =
    mode.value === "double" && !isEPUB.value ? spread.value.length : 1;
  if (delta > 0) {
    if (page.value + count > total.value) {
      chrome.value = true;
      return;
    }
    await go(page.value + count);
  } else {
    let countBack = mode.value === "double" && !isEPUB.value ? 2 : 1;
    if (singleCover.value && page.value === 2) countBack = 1;
    await go(page.value - countBack);
  }
}
async function navigate(id: string, source = "") {
  playing.value = false;
  await flush();
  if (conflict.value || pending) {
    chrome.value = true;
    return;
  }
  location.hash = "read/" + id + (source ? "?source=" + source : "");
}
async function close() {
  playing.value = false;
  await flush();
  if (conflict.value || pending) {
    chrome.value = true;
    return;
  }
  if (document.fullscreenElement) await document.exitFullscreen();
  emit("close", manifest.value?.series_id || "");
}
function trackScroll() {
  if (raf || !initialized) return;
  raf = requestAnimationFrame(() => {
    raf = 0;
    const v = viewport.value;
    if (!v) return;
    if (continuous.value) {
      const top = v.getBoundingClientRect().top;
      const entries = [...visible]
        .map((el) => ({ el, rect: el.getBoundingClientRect() }))
        .filter((x) => x.rect.bottom > top + 1)
        .sort((a, b) => a.rect.top - b.rect.top);
      const chosen =
        entries.find(
          (x) => x.rect.bottom > top + Math.min(v.clientHeight * 0.2, 150),
        ) || entries[0];
      if (chosen) {
        page.value = Number(chosen.el.dataset.page);
        jump.value = page.value;
        offset.value = Math.min(
          1,
          Math.max(0, (top - chosen.rect.top) / chosen.rect.height),
        );
        if (page.value < total.value) completed.value = false;
        queue();
      }
    } else if (isEPUB.value && !chapterBusy.value) {
      offset.value = v.scrollTop / Math.max(1, v.scrollHeight - v.clientHeight);
      queue();
    }
  });
}
async function imageLoaded(n: number, event: Event) {
  const img = event.target as HTMLImageElement;
  loaded.value[n] = true;
  imageErrors.value[n] = false;
  const current = viewport.value?.querySelector<HTMLElement>(
    `[data-page="${page.value}"]`,
  );
  const before = current?.offsetTop || 0;
  ratios.value[n] = img.naturalWidth / img.naturalHeight;
  await nextTick();
  if (continuous.value && n < page.value && current && viewport.value)
    viewport.value.scrollTop += current.offsetTop - before;
}
function retry() {
  imageErrors.value = {};
  loaded.value = {};
  retryKey.value++;
  if (isEPUB.value) chapter();
}
async function toggleFullscreen() {
  try {
    if (document.fullscreenElement) await document.exitFullscreen();
    else await reader.value?.requestFullscreen();
  } catch {
    error.value = "当前浏览器不支持全屏";
  }
}
function onFullscreen() {
  fullscreen.value = !!document.fullscreenElement;
}
function keydown(e: KeyboardEvent) {
  const target = e.target as HTMLElement;
  if (
    target.closest("input,select,textarea,button") ||
    e.ctrlKey ||
    e.metaKey ||
    e.altKey
  )
    return;
  if (e.key === "Escape") {
    chrome.value = true;
    settings.value = toc.value = false;
    return;
  }
  if (e.key === "f" || e.key === "F") {
    e.preventDefault();
    toggleFullscreen();
  } else if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
    e.preventDefault();
    const forward = (e.key === "ArrowRight") === (direction.value === "ltr");
    step(forward ? 1 : -1);
  } else if (
    e.key === "PageDown" ||
    (e.key === " " && !continuous.value && !isEPUB.value)
  ) {
    e.preventDefault();
    step(1);
  } else if (e.key === "PageUp") {
    e.preventDefault();
    step(-1);
  } else if (e.key === "Home") {
    e.preventDefault();
    go(1);
  } else if (e.key === "End") {
    e.preventDefault();
    go(total.value);
  }
}
let touch: { x: number; y: number } | undefined;
function touchStart(e: TouchEvent) {
  if (e.touches.length !== 1) {
    touch = undefined;
    return;
  }
  const t = e.touches[0]!;
  touch = { x: t.clientX, y: t.clientY };
}
function touchEnd(e: TouchEvent) {
  if (!touch || continuous.value || isEPUB.value || zoom.value > 100) return;
  const t = e.changedTouches[0];
  if (!t) return;
  const dx = t.clientX - touch.x,
    dy = t.clientY - touch.y;
  touch = undefined;
  if (Math.abs(dx) > 70 && Math.abs(dx) > Math.abs(dy) * 1.5) {
    step(dx < 0 === (direction.value === "ltr") ? 1 : -1);
  }
}
function leavePage() {
  queue();
  void flush();
}
function hidden() {
  if (document.hidden) {
    playing.value = false;
    leavePage();
  }
}
watch([mode, fit], async () => {
  if (!initialized) return;
  offset.value = 0;
  await prepareView(true);
  queue();
});
watch(direction, queue);
watch(playing, (v) => {
  clearInterval(autoTimer);
  if (v)
    autoTimer = setInterval(
      () => {
        if (!allLoaded.value || document.hidden) return;
        if (page.value + spread.value.length > total.value) {
          playing.value = false;
          return;
        }
        void go(page.value + spread.value.length);
      },
      (Number.isFinite(autoSeconds.value)
        ? Math.min(300, Math.max(3, autoSeconds.value))
        : 12) * 1000,
    );
});
watch(autoSeconds, () => {
  playing.value = false;
});
onMounted(() => {
  load();
  window.addEventListener("keydown", keydown);
  window.addEventListener("pagehide", leavePage);
  document.addEventListener("visibilitychange", hidden);
  document.addEventListener("fullscreenchange", onFullscreen);
});
onBeforeUnmount(() => {
  queue();
  void flush();
  disposed = true;
  chapterGeneration++;
  observer?.disconnect();
  clearTimeout(debounce);
  clearInterval(autoTimer);
  cancelAnimationFrame(raf);
  window.removeEventListener("keydown", keydown);
  window.removeEventListener("pagehide", leavePage);
  document.removeEventListener("visibilitychange", hidden);
  document.removeEventListener("fullscreenchange", onFullscreen);
});
</script>
<template>
  <div
    ref="reader"
    class="reader"
    :class="{ 'chrome-hidden': !chrome }"
    role="region"
    aria-label="漫画阅读器"
  >
    <div class="reader-top" v-show="chrome">
      <button @click="close" aria-label="返回作品">
        <ArrowLeft :size="20" />
      </button>
      <div class="reader-title">
        <strong>{{ manifest?.title || "在线阅读器" }}</strong
        ><small v-if="manifest"
          >{{
            manifest.number
              ? `第 ${manifest.number} ${manifest.kind}`
              : manifest.kind
          }}
          · {{ manifest.source.format }} ·
          {{ manifest.edition || "默认版本" }}</small
        >
      </div>
      <button
        @click="
          toc = !toc;
          settings = false;
        "
        aria-label="目录与来源"
      >
        <List :size="20" />
      </button>
      <button
        @click="
          settings = !settings;
          toc = false;
        "
        aria-label="阅读设置"
      >
        <Settings2 :size="20" />
      </button>
      <button @click="toggleFullscreen" aria-label="切换全屏">
        <Minimize v-if="fullscreen" :size="20" /><Maximize v-else :size="20" />
      </button>
    </div>
    <div v-if="busy" class="reader-message">正在载入卷册…</div>
    <div v-else-if="!manifest" class="reader-message">
      <p role="alert">{{ error }}</p>
      <button @click="load">重试</button
      ><button @click="emit('close', '')">返回书架</button>
    </div>
    <template v-else>
      <div v-if="error" class="reader-notice" role="alert">
        {{ error }}<button @click="error = ''">关闭</button>
      </div>
      <div v-if="conflict" class="reader-notice" role="alert">
        {{ saveState }}<button @click="load">载入最新进度</button
        ><button
          @click="
            initialized = false;
            pending = null;
            conflict = false;
            emit('close', manifest.series_id);
          "
        >
          放弃本次未保存进度并返回
        </button>
      </div>
      <div v-if="settings" class="reader-panel">
        <h2>阅读设置</h2>
        <BookText v-if="manifest && !isEPUB" :key="manifest.source.id" :id="manifest.source.id" :version="manifest.source.media_version" :page="page" @jump="go" />
        <button :disabled="personalBusy" @click="saveDefaults">
          将当前设置作为默认
        </button>
        <p v-if="bookmarkNotice" role="status">{{ bookmarkNotice }}</p>
        <label
          >阅读模式<select v-model="mode" aria-label="阅读模式">
            <option value="single">单页</option>
            <option value="double" :disabled="isEPUB">双页</option>
            <option value="continuous" :disabled="isEPUB">连续条漫</option>
          </select></label
        >
        <label
          >阅读方向<select v-model="direction" aria-label="阅读方向">
            <option value="rtl">从右向左</option>
            <option value="ltr">从左向右</option>
          </select></label
        >
        <label
          >画面适配<select v-model="fit" aria-label="画面适配">
            <option value="contain">适应窗口</option>
            <option value="width">适应宽度</option>
            <option value="original">实际尺寸（可滚动）</option>
          </select></label
        >
        <label v-if="!continuous && !isEPUB"
          >缩放 {{ zoom }}%<input
            type="range"
            min="50"
            max="200"
            step="10"
            v-model.number="zoom"
        /></label>
        <label v-if="mode === 'double'" class="reader-check"
          ><input type="checkbox" v-model="singleCover" />封面单独显示</label
        >
        <label v-if="!continuous && !isEPUB"
          >自动翻页间隔（秒）<input
            type="number"
            v-model.number="autoSeconds"
            min="3"
            max="300"
        /></label>
        <p>
          方向键翻页 · Home / End 跳转 · F
          全屏。手机可横向滑动翻页，点击画面切换工具栏。进度与模式自动保存。
        </p>
      </div>
      <div v-if="toc" class="reader-panel">
        <h2>目录与来源</h2>
        <label
          >书签备注<input
            v-model="bookmarkNote"
            maxlength="500"
            placeholder="记下这一页的感想（可选）"
        /></label>
        <button
          :disabled="
            personalBusy || chapterBusy || !!chapterError || !allLoaded
          "
          @click="addBookmark"
        >
          为当前位置添加书签
        </button>
        <p v-if="bookmarkNotice" role="status">{{ bookmarkNotice }}</p>
        <label
          >文件来源<select
            :value="manifest.source.id"
            @change="
              navigate(manifest.id, ($event.target as HTMLSelectElement).value)
            "
          >
            <option
              v-for="s in manifest.sources"
              :key="s.id"
              :value="s.id"
              :disabled="s.missing || !!s.issue || !s.total"
            >
              {{ s.format }} · {{ s.total }}
              {{ s.format === "EPUB" ? "章节" : "页" }} · {{ s.path }}
            </option>
          </select></label
        >
        <label v-if="isEPUB"
          >章节<select
            :value="page"
            @change="
              go(Number(($event.target as HTMLSelectElement).value));
              toc = false;
            "
          >
            <option
              v-for="(entry, i) in manifest.chapters"
              :value="i + 1"
              :key="i"
            >
              {{ i + 1 }} · {{ entry }}
            </option>
          </select></label
        >
        <div class="volume-nav">
          <button
            :disabled="!manifest.previous"
            @click="navigate(manifest.previous!.id)"
          >
            上一册</button
          ><button
            :disabled="!manifest.next"
            @click="navigate(manifest.next!.id)"
          >
            下一册
          </button>
        </div>
        <p>切换来源后从该来源第一页开始；同版本卷册按书架顺序切换。</p>
      </div>
      <div
        ref="viewport"
        class="reader-viewport"
        :class="[fit, { continuous: continuous, epub: isEPUB }]"
        @scroll.passive="trackScroll"
        @touchstart.passive="touchStart"
        @touchend.passive="touchEnd"
        @dblclick="chrome = !chrome"
      >
        <div v-if="isEPUB" class="epub-content">
          <p v-if="chapterBusy">正在读取章节…</p>
          <div v-else-if="chapterError" role="alert">
            {{ chapterError }}<button @click="chapter">重试章节</button>
          </div>
          <template v-else
            ><template v-for="(b, i) in blocks" :key="`${page}-${i}`"
              ><p v-if="b.text" class="epub-text">{{ b.text }}</p>
              <div v-else-if="b.image" class="epub-figure">
                <img
                  :src="epubURL(b.image)"
                  :alt="`章节插图 ${b.image}`"
                  loading="lazy"
                  @error="imageErrors[b.image] = true"
                /><button v-if="imageErrors[b.image]" @click="retry">
                  图片暂不可用，重试
                </button>
              </div></template
            ></template
          >
        </div>
        <div v-else-if="continuous" class="continuous-pages">
          <div
            v-for="n in pageNumbers"
            :key="n"
            class="continuous-sheet"
            :data-page="n"
            :style="{ aspectRatio: ratios[n] || 2 / 3 }"
          >
            <img
              v-if="Math.abs(n - page) <= 2 && !imageErrors[n]"
              :src="pageURL(n)"
              :alt="`第 ${n} 页`"
              decoding="async"
              @load="imageLoaded(n, $event)"
              @error="pageFailed(n, $event)"
            />
            <div v-else class="sheet-placeholder">
              <span>第 {{ n }} 页</span
              ><button v-if="imageErrors[n]" @click="retry">
                图片读取失败，重试
              </button>
            </div>
          </div>
        </div>
        <div
          v-else
          class="reader-spread"
          :class="{
            'right-to-left': direction === 'rtl',
            double: spread.length === 2,
          }"
          :style="{ '--zoom': zoom / 100 }"
        >
          <div
            v-for="n in spread"
            :key="`${manifest.source.id}-${n}`"
            class="reader-sheet"
            @click="chrome = !chrome"
          >
            <img
              v-if="!imageErrors[n]"
              :src="pageURL(n)"
              :alt="`第 ${n} 页`"
              decoding="async"
              @load="imageLoaded(n, $event)"
              @error="pageFailed(n, $event)"
            />
            <div v-if="!loaded[n] || imageErrors[n]" class="image-status">
              <span>{{
                imageErrors[n] ? "图片暂不可用" : "正在加载第 " + n + " 页…"
              }}</span
              ><button v-if="imageErrors[n]" @click.stop="retry">
                <RotateCcw :size="16" />重试
              </button>
            </div>
          </div>
        </div>
      </div>
      <img
        v-if="!isEPUB && !continuous && page + spread.length <= total"
        :src="pageURL(page + spread.length)"
        class="reader-preload"
        alt=""
        aria-hidden="true"
      />
      <img v-if="nextPreview" :src="nextPreview" fetchpriority="low" class="reader-preload" alt="" aria-hidden="true" />
      <div class="reader-bottom" v-show="chrome">
        <div class="reader-position">
          <button :disabled="page === 1" @click="step(-1)" aria-label="上一页">
            <ChevronLeft :size="20" /></button
          ><label
            ><input
              type="number"
              v-model.number="jump"
              min="1"
              :max="total"
              aria-label="跳转页码"
              @keydown.enter="go(jump)"
              @change="go(jump)"
            />
            / {{ total }} {{ isEPUB ? "章" : "页" }}</label
          ><button
            :disabled="page + spread.length > total"
            @click="step(1)"
            aria-label="下一页"
          >
            <ChevronRight :size="20" />
          </button>
          <button
            v-if="!continuous && !isEPUB"
            @click="playing = !playing"
            :aria-label="playing ? '停止自动翻页' : '自动翻页'"
          >
            <Pause v-if="playing" :size="18" /><Play v-else :size="18" />
          </button>
        </div>
        <input
          class="progress-range"
          type="range"
          min="1"
          :max="total"
          :value="page"
          aria-label="阅读进度"
          @change="go(Number(($event.target as HTMLInputElement).value))"
        />
        <div class="reader-save">
          <small :role="conflict ? 'alert' : 'status'">{{ saveState }}</small
          ><button v-if="saveState.includes('失败')" @click="flush">
            重试保存</button
          ><button
            v-if="page + spread.length > total && !completed"
            :disabled="!allLoaded"
            @click="
              page = total;
              jump = total;
              completed = true;
              queue();
              flush();
            "
          >
            <Check :size="16" />标为已读</button
          ><button
            v-if="page + spread.length > total && manifest.next"
            @click="navigate(manifest.next.id)"
          >
            下一册
          </button>
        </div>
      </div>
    </template>
    <button
      v-if="!chrome"
      class="show-controls"
      @click="chrome = true"
      aria-label="显示阅读工具栏"
    >
      显示工具栏
    </button>
  </div>
</template>
<style scoped>
.reader-preload {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
  pointer-events: none;
}
.reader {
  position: fixed;
  inset: 0;
  z-index: 100;
  background: light-dark(#eeedf3, #14141f);
  color: var(--ink);
  display: flex;
  flex-direction: column;
  height: 100dvh;
}
.reader-top,
.reader-bottom {
  flex-shrink: 0;
  background: var(--card);
  border-color: var(--line);
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px max(12px, env(safe-area-inset-left));
  z-index: 3;
}
.reader-top {
  border-bottom: 1px solid var(--line);
}
.reader-top button,
.reader-bottom button {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  padding: 8px;
}
.reader-title {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  line-height: 1.4;
}
.reader-title strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.reader-title small {
  font-size: 12px;
}
.reader-viewport {
  flex: 1;
  min-height: 0;
  overflow: auto;
  position: relative;
  overscroll-behavior: contain;
  overflow-anchor: none;
}
.reader-spread {
  display: flex;
  align-items: flex-start;
  justify-content: center;
  min-height: 100%;
  gap: 2px;
  width: calc(100% * var(--zoom));
  margin: 0 auto;
}
.reader-spread.right-to-left {
  flex-direction: row-reverse;
}
.reader-sheet {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  min-width: 0;
  min-height: 180px;
}
.contain .reader-spread {
  align-items: center;
  height: 100%;
}
.contain .reader-sheet {
  height: 100%;
  width: 100%;
  max-width: 100%;
}
.contain .reader-sheet img {
  width: 100%;
  height: 100%;
  max-height: calc((100dvh - 150px) * var(--zoom));
  max-width: 100%;
  object-fit: contain;
}
.chrome-hidden .contain .reader-sheet img {
  max-height: calc(100dvh * var(--zoom));
}
.double .reader-sheet {
  width: 50%;
}
.width .reader-spread {
  width: min(calc(100% * var(--zoom)), calc(1280px * var(--zoom)));
}
.width .reader-spread.double {
  width: min(calc(100% * var(--zoom)), calc(1800px * var(--zoom)));
}
.width .reader-sheet {
  width: 100%;
}
.width .double .reader-sheet {
  width: 50%;
}
.width .reader-sheet img {
  width: 100%;
  height: auto;
}
.original .reader-spread {
  width: max-content;
  min-width: 100%;
}
.original .reader-sheet img {
  max-width: none;
  width: auto;
  height: auto;
}
.image-status {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 16px;
  min-width: 140px;
  pointer-events: none;
}
.image-status button {
  pointer-events: auto;
  background: var(--card);
}
.continuous-pages {
  max-width: 1280px;
  margin: auto;
  position: relative;
}
.continuous-sheet {
  position: relative;
  width: 100%;
  background: var(--bg);
  min-height: 60px;
}
.continuous-sheet img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  display: block;
}
.sheet-placeholder {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 14px;
  color: var(--muted);
}
.reader-bottom {
  border-top: 1px solid var(--line);
  flex-wrap: wrap;
  padding-bottom: max(10px, env(safe-area-inset-bottom));
}
.reader-position {
  display: flex;
  align-items: center;
  gap: 8px;
}
.reader-position label {
  display: flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
  font-size: 13px;
}
.reader-position input {
  width: 70px;
  padding: 6px;
  margin: 0;
}
.progress-range {
  flex: 1;
  min-width: 100px;
  width: auto;
  padding: 0;
  accent-color: var(--accent);
}
.reader-save {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 12px;
}
.reader-save small {
  max-width: 220px;
  font-size: 12px;
}
.reader-panel {
  position: absolute;
  right: 12px;
  top: 68px;
  z-index: 6;
  background: var(--card);
  border: 1px solid var(--line);
  border-radius: 14px;
  padding: 22px;
  width: min(380px, calc(100% - 24px));
  max-height: calc(100dvh - 160px);
  overflow: auto;
  box-shadow: 0 12px 35px #0003;
}
.reader-panel h2 {
  font-weight: 750;
  font-size: 19px;
}
.reader-panel label {
  margin: 12px 0;
  font-size: 13px;
}
.reader-panel select {
  display: block;
  width: 100%;
  background: var(--bg);
  color: var(--ink);
  padding: 8px;
  border-radius: 7px;
  border: 1px solid var(--line);
  margin-top: 5px;
}
.reader-panel p {
  font-size: 12px;
}
.reader-check {
  display: flex;
  align-items: center;
  gap: 10px;
}
.reader-check input {
  width: 18px;
}
.volume-nav {
  display: flex;
  gap: 16px;
  margin: 16px 0;
}
.reader-message {
  margin: auto;
  text-align: center;
  padding: 24px;
}
.reader-notice {
  padding: 10px 16px;
  background: var(--tint);
  color: var(--pink);
  font-size: 13px;
  flex-shrink: 0;
  z-index: 7;
}
.reader-notice button {
  margin-left: 12px;
}
.epub-content {
  max-width: 850px;
  background: var(--card);
  margin: 24px auto;
  padding: clamp(20px, 5vw, 60px);
  font-size: 18px;
  line-height: 1.9;
  min-height: 70%;
}
.epub-text {
  white-space: pre-wrap;
  color: var(--ink);
  font-size: inherit;
  line-height: inherit;
  margin: 0 0 18px;
  overflow-wrap: anywhere;
}
.epub-figure img {
  max-width: 100%;
  height: auto;
  margin: 18px auto;
}
.show-controls {
  position: absolute;
  top: 12px;
  right: 12px;
  background: var(--card);
  color: var(--ink);
  border: 1px solid var(--line);
  border-radius: 8px;
  z-index: 10;
  font-size: 12px;
}
.reader button:disabled {
  opacity: 0.4;
}
.reader button:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}
@media (max-width: 600px) {
  .reader-top {
    gap: 5px;
    padding: 8px;
  }
  .reader-title strong {
    font-size: 14px;
  }
  .reader-title small {
    font-size: 10px;
  }
  .reader-bottom {
    gap: 5px;
    padding: 6px 8px max(6px, env(safe-area-inset-bottom));
  }
  .reader-save {
    width: 100%;
    justify-content: center;
    min-height: 20px;
  }
  .reader-position {
    gap: 2px;
  }
  .reader-position input {
    width: 54px;
  }
  .progress-range {
    min-width: 60px;
  }
  .reader-panel {
    top: 60px;
  }
  .epub-content {
    margin: 0;
    font-size: 17px;
  }
  .contain .reader-sheet img {
    max-height: calc((100dvh - 150px) * var(--zoom));
  }
}
</style>
