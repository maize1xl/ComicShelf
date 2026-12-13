<script setup lang="ts">
import { computed, onMounted, ref, watch, nextTick } from "vue";
import { request, useAdmin, ApiError } from "./store";
type List = { id: string; name: string; revision: number; items: string[] };
type Preferences = {
  mode: string;
  direction: string;
  fit: string;
  zoom: number;
  revision: number;
};
type Overview = {
  stats: Record<string, number>;
  preferences: Preferences;
  lists: List[];
  activity: { day: string; books: number }[];
};
type Item = {
  id?: string;
  book_id?: string;
  series_id: string;
  title: string;
  original_title: string;
  number?: string;
  kind?: string;
  state?: string;
  page?: number;
  history_page?: number;
  total?: number;
  source?: string;
  revision?: number;
  readable?: boolean;
  note?: string;
  day?: string;
  last_read_at?: string;
  series_books?: number;
  series_completed?: number;
};
const admin = useAdmin(),
  overview = ref<Overview>(),
  items = ref<Item[]>([]),
  tab = ref("reading"),
  q = ref(""),
  date = ref(""),
  page = ref(1),
  total = ref(0),
  listID = ref(""),
  listName = ref(""),
  newName = ref(""),
  error = ref(""),
  notice = ref(""),
  busy = ref(false);
import SeriesFollow from "./SeriesFollow.vue";
const followEnabled = ref(false),
  followRefresh = ref(0);
const tabs = [
  ["reading", "继续阅读"],
  ["completed", "已读卷册"],
  ["favorites", "我的收藏"],
  ["follows", "我的追更"],
  ["list", "个人书单"],
  ["bookmarks", "我的书签"],
  ["history", "阅读历史"],
  ["preferences", "阅读偏好"],
] as const;
const selectedRecords = ref<string[]>([]);
const deletePending = ref<Item[]>([]);
const deletable = computed(() =>
  ["reading", "completed", "history"].includes(tab.value),
);
const recordKey = (item: Item) => `${item.book_id}/${item.day || ""}`;
watch([tab, page, items], () => {
  selectedRecords.value = [];
  deletePending.value = [];
});
function selectPage(event: Event) {
  selectedRecords.value = (event.target as HTMLInputElement).checked
    ? items.value.map(recordKey)
    : [];
}
const deleteConfirmation = ref<HTMLElement>();
async function confirmDelete(records: Item[]) {
  deletePending.value = records;
  await nextTick();
  deleteConfirmation.value?.focus();
  deleteConfirmation.value?.scrollIntoView({
    block: "nearest",
    behavior: "smooth",
  });
}
async function deleteRecords() {
  const result = await request<{ deleted: number }>(
    "personal/records/delete",
    "POST",
    {
      kind: tab.value,
      items: deletePending.value.map((i) => ({
        book_id: i.book_id,
        revision: i.revision,
        day: i.day,
        last_read_at: i.last_read_at,
      })),
    },
  );
  deletePending.value = [];
  selectedRecords.value = [];
  await refresh();
  notice.value = `已删除 ${result.deleted} 条${tab.value === "history" ? "阅读历史" : "阅读进度"}，漫画文件未改变`;
}
const activityDays = computed(() => {
  const today = new Intl.DateTimeFormat("en-CA", {
    timeZone: "Asia/Shanghai",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(new Date());
  const end = new Date(today + "T00:00:00Z");
  const counts = new Map(
    (overview.value?.activity || []).map((d) => [d.day, d.books]),
  );
  return Array.from({ length: 30 }, (_, index) => {
    const value = new Date(end);
    value.setUTCDate(value.getUTCDate() - 29 + index);
    const day = value.toISOString().slice(0, 10);
    const books = counts.get(day) || 0;
    return {
      day,
      label: `${value.getUTCMonth() + 1}/${value.getUTCDate()}`,
      books,
      level: books === 0 ? 0 : books <= 2 ? 1 : books <= 5 ? 2 : 3,
      today: day === today,
    };
  });
});
const activeDays = computed(
  () => activityDays.value.filter((d) => d.books > 0).length,
);
async function filterDay(day: string) {
  if (busy.value) return;
  date.value = day;
  page.value = 1;
  await run(loadItems);
}
const activeList = computed(() =>
  overview.value?.lists.find((l) => l.id === listID.value),
);
const stats = [
  ["reading", "在读卷册"],
  ["completed", "已读卷册"],
  ["favorites", "收藏作品"],
  ["bookmarks", "书签"],
  ["active_days", "活跃天数"],
  ["recent_books", "近30天读过的卷册"],
] as const;
function handle(e: unknown) {
  error.value = e instanceof Error ? e.message : "操作失败，请重试";
  if (e instanceof ApiError && e.status === 401) {
    admin.$reset();
    admin.page = "login";
  }
}
async function run(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  notice.value = "";
  try {
    await fn();
  } catch (e) {
    handle(e);
  } finally {
    busy.value = false;
  }
}
async function loadOverview() {
  overview.value = await request<Overview>("personal");
  if (!overview.value.lists.some((l) => l.id === listID.value))
    listID.value = overview.value.lists[0]?.id || "";
  listName.value = activeList.value?.name || "";
}
async function loadItems() {
  if (
    tab.value === "follows" ||
    tab.value === "preferences" ||
    (tab.value === "list" && !listID.value)
  ) {
    items.value = [];
    total.value = 0;
    return;
  }
  const r = await request<{ items: Item[]; total: number }>(
    "personal/items?" +
      new URLSearchParams({
        kind: tab.value,
        q: q.value,
        date: date.value,
        page: String(page.value),
        list: listID.value,
      }),
  );
  items.value = r.items || [];
  total.value = r.total;
}
async function refresh() {
  followEnabled.value = await request<{ pt_enabled: boolean }>(
    "search/capabilities",
  )
    .then((v) => v.pt_enabled)
    .catch(() => false);
  if (!followEnabled.value && tab.value === "follows") tab.value = "reading";
  followRefresh.value++;
  await loadOverview();
  await loadItems();
  if (!items.value.length && page.value > 1) {
    page.value--;
    await loadItems();
  }
}
function choose(t: string) {
  if (busy.value) return;
  tab.value = t;
  page.value = 1;
  date.value = "";
  q.value = "";
  run(loadItems);
}
function goShelf() {
  location.hash = "";
  admin.page = "shelf";
}
function openWork(id: string) {
  location.hash = "work/" + id;
  admin.page = "shelf";
}
function read(i: Item) {
  location.hash =
    "read/" +
    i.book_id +
    "?source=" +
    i.source +
    (tab.value === "bookmarks" ? "&bookmark=" + i.id : "");
  admin.page = "shelf";
}
async function state(i: Item, s: string) {
  await request("personal/books/" + i.book_id + "/state", "PUT", {
    state: s,
    revision: i.revision,
  });
  await refresh();
}
async function removeFavorite(i: Item) {
  await request("personal/favorites/" + i.series_id, "PUT", {
    favorite: false,
  });
  await refresh();
}
async function createList() {
  await request("personal/lists", "POST", { name: newName.value });
  newName.value = "";
  await loadOverview();
  listID.value = overview.value!.lists[0]?.id || "";
  listName.value = activeList.value?.name || "";
  page.value = 1;
  await loadItems();
}
async function saveList(ids?: string[], remove = false) {
  const l = activeList.value;
  if (!l) return;
  await request("personal/lists/" + l.id, "PUT", {
    name: listName.value,
    items: ids || l.items,
    revision: l.revision,
    delete: remove,
  });
  await refresh();
}
async function move(i: Item, step: number) {
  const ids = [...activeList.value!.items],
    n = ids.indexOf(i.series_id),
    to = n + step;
  if (to < 0 || to >= ids.length) return;
  [ids[n], ids[to]] = [ids[to]!, ids[n]!];
  await saveList(ids);
}
async function bookmark(i: Item, remove = false) {
  await request("personal/bookmarks/" + i.id, "PUT", {
    note: i.note,
    delete: remove,
  });
  await refresh();
  notice.value = remove ? "书签已移除" : "书签备注已保存";
}
async function savePreferences() {
  overview.value!.preferences = await request<Preferences>(
    "personal/preferences",
    "PUT",
    overview.value!.preferences,
  );
  notice.value = "默认阅读偏好已保存";
}
onMounted(() => run(refresh));
</script>
<template>
  <main class="panel personal-shell">
    <section class="personal-main">
      <div class="personal-heading">
        <div>
          <small class="chapter">MY READING SPACE</small>
          <h1>个人阅读中心</h1>
          <p class="personal-subtitle">接着读，也回顾每一天的阅读足迹。</p>
        </div>
        <button :disabled="busy" @click="run(refresh)">刷新</button>
      </div>
      <div
        v-if="!['history', 'preferences'].includes(tab)"
        class="personal-stats"
      >
        <article v-for="[key, label] in stats" :key="key">
          <strong>{{ overview?.stats[key] ?? 0 }}</strong><span>{{
            label
          }}</span>
        </article>
      </div>
      <nav class="personal-tabs" aria-label="个人中心分类">
        <button
          v-for="[id, label] in tabs.filter(
            ([key]) => key !== 'follows' || followEnabled,
          )"
          :key="id"
          :class="{ selected: tab === id }"
          :aria-current="tab === id ? 'page' : undefined"
          :disabled="busy"
          @click="choose(id)"
        >
          {{ label }}
        </button>
      </nav>
      <section v-if="tab === 'history' && overview" class="personal-activity">
        <div class="activity-heading">
          <div>
            <h2>近 30 天阅读活动</h2>
            <p>点击日期查看当天记录 · 北京时间</p>
          </div>
          <div class="activity-summary">
            <span
              >活跃 <strong>{{ activeDays }}</strong> 天</span
            ><span
              >读过
              <strong>{{ overview.stats.recent_books || 0 }}</strong> 册</span
            >
          </div>
        </div>
        <div class="activity-days" role="group" aria-label="最近30天阅读日期">
          <button
            v-for="d in activityDays"
            :key="d.day"
            :class="[
              'activity-day',
              'activity-level-' + d.level,
              { 'is-selected': date === d.day, 'is-today': d.today },
            ]"
            :disabled="busy"
            :aria-pressed="date === d.day"
            :aria-label="`${d.day}${d.today ? ' 今天' : ''}，读过${d.books}册，筛选当天历史`"
            :title="`${d.day} · ${d.books}册`"
            @click="filterDay(d.day)"
          >
            <span>{{ d.label }}</span><strong>{{ d.books || "—" }}</strong
            ><small>{{ d.today ? "今天" : "册" }}</small>
          </button>
        </div>
        <div class="activity-footer">
          <span class="activity-legend"
            >阅读量 <i class="activity-level-0"></i
            ><i class="activity-level-1"></i><i class="activity-level-2"></i
            ><i class="activity-level-3"></i> 少 → 多</span
          ><button :disabled="busy || !date" @click="filterDay('')">
            查看全部历史
          </button>
        </div>
      </section>
      <p v-if="error" role="alert">
        {{ error }}
        <button :disabled="busy" @click="run(refresh)">重新加载</button>
      </p>
      <p v-if="notice" role="status">{{ notice }}</p>
      <template v-if="overview">
        <SeriesFollow
          v-if="tab === 'follows'"
          :key="followRefresh"
          @open="openWork"
        />
        <form
          v-else-if="tab === 'preferences'"
          class="personal-preferences"
          @submit.prevent="run(savePreferences)"
        >
          <h2>默认阅读偏好</h2>
          <p>
            新开始的卷册采用默认模式、方向与适配；已有进度保留该卷册的阅读设置。缩放使用这里的默认值。
          </p>
          <label
            >默认阅读模式<select
              aria-label="默认阅读模式"
              v-model="overview.preferences.mode"
            >
              <option value="single">单页</option>
              <option value="double">双页</option>
              <option value="continuous">连续条漫</option>
            </select></label
          >
          <label
            >默认阅读方向<select
              aria-label="默认阅读方向"
              v-model="overview.preferences.direction"
            >
              <option value="rtl">从右向左</option>
              <option value="ltr">从左向右</option>
            </select></label
          >
          <label
            >默认画面适配<select
              aria-label="默认画面适配"
              v-model="overview.preferences.fit"
            >
              <option value="width">适应宽度</option>
              <option value="contain">适应窗口</option>
              <option value="original">实际尺寸</option>
            </select></label
          >
          <label
            >默认缩放 {{ overview.preferences.zoom }}%<input
              type="range"
              min="50"
              max="200"
              step="10"
              v-model.number="overview.preferences.zoom" /></label
          ><button class="primary" :disabled="busy">保存阅读偏好</button>
        </form>
        <template v-else>
          <div v-if="tab === 'list'" class="list-editor">
            <form @submit.prevent="run(createList)">
              <label
                >新书单名称<input
                  v-model="newName"
                  maxlength="80"
                  required
                  placeholder="例如：周末想看的漫画" /></label
              ><button class="primary" :disabled="busy">创建书单</button>
            </form>
            <label v-if="overview.lists.length"
              >选择书单<select
                aria-label="选择书单"
                v-model="listID"
                :disabled="busy"
                @change="
                  page = 1;
                  listName = activeList?.name || '';
                  run(loadItems);
                "
              >
                <option v-for="l in overview.lists" :value="l.id" :key="l.id">
                  {{ l.name }}（{{ l.items.length }}部）
                </option>
              </select></label
            >
            <form v-if="activeList" @submit.prevent="run(() => saveList())">
              <label
                >书单名称<input
                  v-model="listName"
                  maxlength="80"
                  required /></label
              ><button class="primary" :disabled="busy">保存名称</button
              ><button
                type="button"
                :disabled="busy"
                class="danger"
                @click="run(() => saveList(undefined, true))"
              >
                删除此书单
              </button>
            </form>
            <p>
              在作品详情中加入书单；下方可调整顺序或移除作品。每单最多200部。
            </p>
          </div>
          <form
            role="search"
            aria-label="个人中心作品搜索"
            class="personal-filter"
            @submit.prevent="
              page = 1;
              run(loadItems);
            "
          >
            <label
              >搜索作品<input
                type="search"
                v-model="q"
                maxlength="100"
                placeholder="中文名、原名或别名" /></label
            ><label v-if="tab === 'history'"
              >阅读日期<input type="date" v-model="date" /></label
            ><button class="primary" :disabled="busy">搜索</button>
          </form>
          <h2>
            {{ tabs.find((t) => t[0] === tab)?.[1] }}
            <small
              >{{ total }} 项<span v-if="tab === 'history' && date">
                · {{ date }}</span
              ></small
            >
          </h2>
          <div v-if="deletable && items.length" class="record-toolbar">
            <label
              ><input
                type="checkbox"
                :checked="selectedRecords.length === items.length"
                :indeterminate="
                  selectedRecords.length > 0 &&
                  selectedRecords.length < items.length
                "
                :disabled="busy"
                @change="selectPage"
              />全选本页</label
            >
            <span>已选 {{ selectedRecords.length }} 条</span>
            <button
              class="record-delete"
              :disabled="busy || !selectedRecords.length"
              @click="
                confirmDelete(
                  items.filter((i) => selectedRecords.includes(recordKey(i))),
                )
              "
            >
              删除所选
            </button>
          </div>
          <section
            v-if="deletePending.length"
            ref="deleteConfirmation"
            tabindex="-1"
            class="record-confirm"
            aria-label="确认删除阅读记录"
          >
            <strong
              >确认删除这 {{ deletePending.length }} 条{{
                tab === "history" ? "阅读历史" : "阅读进度"
              }}？</strong
            >
            <p>
              {{
                tab === "history"
                  ? "只删除所选卷册在对应日期的历史，不影响当前阅读进度。"
                  : "将清除所选卷册的阅读位置和已读状态，卷册回到未读；历史、收藏和书签仍保留。"
              }}漫画文件不会删除。此操作无法撤销。
            </p>
            <ul>
              <li v-for="i in deletePending" :key="recordKey(i)">
                {{ i.title }} · {{ i.kind }} {{ i.number
                }}{{ i.day ? " · " + i.day : "" }}
              </li>
            </ul>
            <div class="record-confirm-actions">
              <button
                class="record-delete"
                :disabled="busy"
                @click="run(deleteRecords)"
              >
                确认删除 {{ deletePending.length }} 条</button
              ><button :disabled="busy" @click="deletePending = []">
                取消
              </button>
            </div>
          </section>
          <p v-if="busy" role="status">正在加载…</p>
          <div v-else-if="!items.length" class="personal-empty">
            <strong>{{
              tab === "reading" ? "下一段故事，从书架开始" : "这里还没有记录"
            }}</strong>
            <p>
              {{
                tab === "history"
                  ? "阅读历史从 v0.5.0 开始记录，日期按北京时间归并。"
                  : "阅读、收藏或添加书签后，会在这里为你整理好。"
              }}
            </p>
            <button @click="goShelf">去漫画书架</button>
          </div>
          <div v-else class="personal-cards">
            <article
              v-for="i in items"
              :key="
                i.id || (i.book_id ? i.book_id + (i.day || '') : i.series_id)
              "
              class="personal-card"
            >
              <div v-if="deletable" class="record-card-controls">
                <label
                  ><input
                    type="checkbox"
                    v-model="selectedRecords"
                    :value="recordKey(i)"
                    :disabled="busy"
                    :aria-label="
                      '选择 ' +
                      i.title +
                      ' ' +
                      (i.number || '') +
                      ' ' +
                      (i.day || '')
                    "
                  />选择记录</label
                ><button
                  class="record-delete"
                  :disabled="busy"
                  @click="confirmDelete([i])"
                >
                  删除
                </button>
              </div>
              <button class="personal-title" @click="openWork(i.series_id)">
                {{ i.title }}</button><small
                v-if="i.original_title !== i.title"
                >{{ i.original_title }}</small
              >
              <p v-if="i.book_id">
                {{ i.kind }} {{ i.number }}
                <span v-if="i.page"
                  >· 第 {{ tab === "history" ? i.history_page : i.page }}
                  {{ i.total ? " / " + i.total : "" }} 页 / 章节</span
                >
              </p>
              <template v-if="i.state"
                ><progress
                  :aria-label="i.title + ' 阅读进度'"
                  :value="
                    i.state === 'completed'
                      ? 100
                      : i.state === 'unread'
                        ? 0
                        : Math.min(
                            99,
                            Math.round(((i.page || 1) / (i.total || 1)) * 100),
                          )
                  "
                  max="100"
                ></progress
                ><small
                  >作品已读 {{ i.series_completed }} /
                  {{ i.series_books }} 册</small
                ></template
              >
              <small v-if="i.day">{{ i.day }} · 北京时间</small>
              <p v-if="i.readable === false">
                来源不可用或已变化，请在作品详情检查。
              </p>
              <div class="personal-card-footer">
                <div class="personal-actions">
                  <button
                    v-if="i.book_id"
                    :disabled="!i.readable || busy"
                    class="primary"
                    @click="read(i)"
                  >
                    {{
                      tab === "bookmarks" ? "跳转书签" : "继续阅读"
                    }}</button><button v-else @click="openWork(i.series_id)">
                    查看作品
                  </button>
                  <button
                    v-if="tab === 'favorites'"
                    :disabled="busy"
                    @click="run(() => removeFavorite(i))"
                  >
                    取消收藏
                  </button>
                  <template v-if="tab === 'list'"
                    ><button
                      :disabled="
                        busy || activeList?.items.indexOf(i.series_id) === 0
                      "
                      @click="run(() => move(i, -1))"
                    >
                      上移</button
                    ><button
                      :disabled="
                        busy ||
                        activeList?.items.indexOf(i.series_id) ===
                          (activeList?.items.length || 0) - 1
                      "
                      @click="run(() => move(i, 1))"
                    >
                      下移</button
                    ><button
                      :disabled="busy"
                      class="danger"
                      @click="
                        run(() =>
                          saveList(
                            activeList!.items.filter(
                              (id) => id !== i.series_id,
                            ),
                          ),
                        )
                      "
                    >
                      移出书单
                    </button></template
                  >
                </div>
                <label
                  class="reading-state"
                  v-if="['reading', 'unread', 'completed'].includes(tab)"
                  >阅读状态<select
                    aria-label="阅读状态"
                    :value="i.state"
                    :disabled="busy || !i.readable"
                    @change="
                      run(() =>
                        state(i, ($event.target as HTMLSelectElement).value),
                      )
                    "
                  >
                    <option value="unread">未读（重置到开头）</option>
                    <option value="reading">在读（从开头开始）</option>
                    <option value="completed">已读</option>
                  </select></label
                >
              </div>
              <template v-if="tab === 'bookmarks'"
                ><label
                  >书签备注<input v-model="i.note" maxlength="500"
                /></label>
                <div class="personal-actions">
                  <button
                    class="primary"
                    :disabled="busy"
                    @click="run(() => bookmark(i))"
                  >
                    保存备注</button
                  ><button
                    :disabled="busy"
                    class="danger"
                    @click="run(() => bookmark(i, true))"
                  >
                    删除书签
                  </button>
                </div></template
              >
            </article>
          </div>
          <div class="personal-pagination">
            <button
              :disabled="busy || page === 1"
              @click="
                page--;
                run(loadItems);
              "
            >
              上一页</button
            ><span>第 {{ page }} 页</span
            ><button
              :disabled="busy || page * 24 >= total"
              @click="
                page++;
                run(loadItems);
              "
            >
              下一页
            </button>
          </div>
        </template>
      </template>
    </section>
  </main>
</template>
<style scoped>
.personal-shell {
  display: block;
}
.personal-main {
  min-width: 0;
  margin: 0;
  padding: 0;
}
.personal-subtitle {
  color: var(--muted);
  margin: 8px 0 0;
}
.personal-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  padding: 6px;
  margin: 24px 0;
  border: 1px solid var(--line);
  border-radius: 12px;
  background: var(--card);
  scrollbar-width: thin;
}
.personal-tabs button::after {
  content: none;
}
.personal-tabs button {
  flex: 1 0 68px;
  justify-content: center;
  font-size: 14px;
  min-height: 44px;
  padding: 8px 4px;
  border-radius: 8px;
  white-space: nowrap;
  color: var(--muted);
}
.personal-tabs button.selected {
  background: var(--tint);
  color: var(--brand);
  font-weight: 700;
}
.personal-tabs button:hover {
  background: var(--tint);
}
.personal-heading > button {
  border: 1px solid var(--line);
  background: var(--card);
  min-height: 44px;
  padding: 10px 18px;
}
.personal-shell::after {
  display: none;
}
.list-editor form,
.personal-preferences {
  padding: 16px;
  box-shadow: none;
}
.personal-main section {
  box-shadow: none;
}
.personal-heading {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  align-items: center;
}
.personal-stats {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  margin: 24px 0;
}
.personal-stats article {
  display: flex;
  flex-direction: column;
  padding: 16px;
  border: 1px solid var(--line);
  border-radius: 16px;
  background: var(--card);
}
.personal-stats strong {
  font-size: 28px;
  color: var(--accent);
}
.personal-stats span {
  font-size: 13px;
}
.personal-cards {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
}
.personal-card {
  border: 1px solid var(--line);
  border-radius: 18px;
  padding: 20px;
  background: var(--card);
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.personal-title {
  padding: 0;
  background: transparent;
  text-align: left;
  font-weight: 700;
  font-size: 18px;
}
.personal-card small {
  display: block;
}
.personal-card progress {
  appearance: none;
  display: block;
  width: 100%;
  height: 6px;
  border: 0;
  border-radius: 999px;
  overflow: hidden;
  background: var(--line);
  accent-color: var(--brand);
  margin: 4px 0;
}
.personal-card progress::-webkit-progress-bar {
  background: var(--line);
  border-radius: 999px;
}
.personal-card progress::-webkit-progress-value {
  background: var(--brand);
  border-radius: 999px;
}
.personal-card progress::-moz-progress-bar {
  background: var(--brand);
  border-radius: 999px;
}
.personal-card > p {
  margin: 0;
}
.personal-card > small {
  color: var(--muted);
}
.personal-card-footer {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  justify-content: space-between;
  gap: 16px;
  margin-top: auto;
  padding-top: 16px;
  border-top: 1px solid var(--line);
}
.personal-card-footer .personal-actions {
  margin: 0;
  gap: 8px;
}
.personal-card-footer .personal-actions button {
  min-height: 44px;
  padding: 10px 20px;
  font-size: 14px;
}
.personal-card-footer .reading-state {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin: 0;
  min-width: 180px;
  max-width: 100%;
  font-size: 12px;
  color: var(--muted);
}
.personal-card-footer .reading-state select {
  width: 100%;
  min-height: 44px;
  margin: 0;
  font-size: 14px;
  color: var(--ink);
}
.personal-card button:focus-visible,
.personal-card select:focus-visible {
  outline: 2px solid var(--brand);
  outline-offset: 3px;
}
.personal-actions,
.personal-pagination {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  margin-top: 16px;
  align-items: center;
}
.personal-pagination {
  justify-content: center;
  margin: 24px 0;
}
.personal-filter,
.list-editor form {
  display: flex;
  gap: 12px;
  align-items: end;
  flex-wrap: wrap;
  margin: 16px 0;
}
.personal-filter label,
.list-editor form label {
  flex: 1;
  min-width: 150px;
}
.personal-empty {
  padding: 44px 16px;
  text-align: center;
  border: 1px dashed var(--line);
  border-radius: 18px;
}
.personal-preferences {
  width: 100%;
  max-width: 720px;
  padding: 24px;
}
.personal-preferences > label {
  display: grid;
  grid-template-columns: 160px minmax(0, 1fr);
  align-items: center;
  gap: 20px;
  margin: 20px 0;
  font-size: 14px;
  font-weight: 600;
}
.personal-preferences select {
  width: 100%;
  min-height: 44px;
  margin: 0;
  color: var(--ink);
  font-size: 14px;
}
.personal-preferences input[type="range"] {
  width: 100%;
  margin: 0;
  accent-color: var(--brand);
}
.personal-preferences > button.primary {
  display: inline-flex;
  justify-content: center;
  min-height: 44px;
  padding: 10px 22px;
}
.record-toolbar,
.record-card-controls,
.record-confirm-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}
.record-toolbar {
  padding: 12px 16px;
  border: 1px solid var(--line);
  background: var(--card);
  border-radius: 10px;
  margin: 16px 0;
}
.record-toolbar > button,
.record-card-controls > button {
  margin-left: auto;
}
.record-card-controls {
  border-bottom: 1px solid var(--line);
  padding-bottom: 10px;
  margin-bottom: 4px;
}
.record-toolbar label,
.record-card-controls label {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  margin: 0;
  min-height: 44px;
  font-size: 13px;
}
.record-toolbar input[type="checkbox"],
.record-card-controls input[type="checkbox"] {
  width: 18px;
  height: 18px;
  margin: 0;
  accent-color: var(--brand);
}
.record-confirm {
  padding: 20px;
  border: 1px solid var(--line);
  background: var(--card);
  border-radius: 12px;
  margin: 16px 0;
}
.record-confirm ul {
  max-height: 180px;
  overflow-y: auto;
  padding-left: 20px;
  margin: 12px 0;
}
.record-confirm-actions button {
  min-height: 44px;
  padding: 10px 16px;
  border: 1px solid var(--line);
}
@media (max-width: 600px) {
  .personal-preferences {
    padding: 16px;
  }
  .personal-preferences > label {
    grid-template-columns: minmax(0, 1fr);
    gap: 8px;
    margin: 18px 0;
  }
  .personal-preferences select {
    font-size: 16px;
    min-height: 46px;
  }
  .personal-preferences > button.primary {
    width: 100%;
    min-height: 46px;
  }
  .record-toolbar {
    gap: 8px;
    padding: 10px 12px;
  }
  .record-confirm {
    padding: 16px;
  }
  .record-confirm-actions button {
    flex: 1;
  }
}
.personal-activity {
  margin: 0 0 24px;
  padding: 24px;
  border: 1px solid var(--line);
  border-radius: 16px;
  background: var(--card);
}
.activity-heading,
.activity-summary,
.activity-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
}
.activity-heading h2 {
  font-size: 18px;
  margin: 0;
}
.activity-heading p {
  font-size: 13px;
  color: var(--muted);
  margin: 6px 0 0;
}
.activity-summary {
  font-size: 13px;
  color: var(--muted);
  gap: 18px;
}
.activity-summary strong {
  font-size: 22px;
  color: var(--ink);
}
.activity-days {
  display: grid;
  grid-template-columns: repeat(10, minmax(0, 1fr));
  gap: 8px;
  margin: 20px 0 16px;
}
.activity-day {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 4px;
  min-width: 0;
  min-height: 76px;
  padding: 8px 2px;
  border: 1px solid var(--line);
  border-radius: 8px;
}
.activity-day span {
  font-size: 11px;
  white-space: nowrap;
}
.activity-day strong {
  font-size: 17px;
}
.activity-day small {
  font-size: 10px;
}
.activity-level-0 {
  background: var(--bg);
  color: var(--muted);
}
.activity-level-1 {
  background: light-dark(#eef0ff, #292d4d);
  color: light-dark(#515ca6, #c0c7ff);
}
.activity-level-2 {
  background: light-dark(#cbd2ff, #464d87);
  color: light-dark(#303b80, #eef0ff);
}
.activity-level-3 {
  background: light-dark(#5b65d8, #727ee8);
  color: #fff;
}
.activity-day.is-selected {
  outline: 2px solid var(--brand);
  outline-offset: 2px;
}
.activity-day:focus-visible {
  outline: 2px solid var(--brand);
  outline-offset: 2px;
}
.activity-day.is-today span {
  font-weight: 800;
  text-decoration: underline;
  text-underline-offset: 3px;
}
.activity-legend {
  display: inline-flex;
  gap: 5px;
  align-items: center;
  font-size: 12px;
  color: var(--muted);
}
.activity-legend i {
  width: 12px;
  height: 12px;
  border-radius: 3px;
  border: 1px solid var(--line);
}
.activity-footer button {
  min-height: 44px;
  padding: 8px 14px;
  border: 1px solid var(--line);
  background: var(--card);
}
@media (min-width: 1200px) {
  .personal-stats {
    grid-template-columns: repeat(6, minmax(0, 1fr));
  }
}
@media (min-width: 1600px) {
  .activity-days {
    grid-template-columns: repeat(15, minmax(0, 1fr));
  }
}
@media (max-width: 600px) {
  .personal-activity {
    padding: 16px;
  }
  .activity-days {
    grid-template-columns: repeat(6, minmax(0, 1fr));
    gap: 6px;
  }
  .activity-day {
    min-height: 64px;
  }
  .personal-tabs {
    margin: 18px 0;
  }
}
.personal-card label {
  margin-top: 16px;
}
@media (max-width: 900px) {
  .personal-shell {
    grid-template-columns: 180px minmax(0, 1fr);
    gap: 20px;
  }
  .personal-cards {
    grid-template-columns: 1fr;
  }
  .personal-stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
@media (max-width: 600px) {
  .personal-card {
    padding: 16px;
    border-radius: 14px;
  }
  .personal-card-footer {
    flex-direction: column;
    align-items: stretch;
    gap: 12px;
  }
  .personal-card-footer .personal-actions {
    width: 100%;
  }
  .personal-card-footer .personal-actions button {
    flex: 1;
  }
  .personal-card-footer .reading-state {
    width: 100%;
    min-width: 0;
  }
  .personal-card-footer .reading-state select {
    font-size: 16px;
  }
  .personal-heading h1 {
    font-size: 26px;
  }
  .personal-stats article {
    padding: 12px;
  }
}
</style>
