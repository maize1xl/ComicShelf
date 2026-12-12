<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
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
const tabs = [
  ["reading", "继续阅读"],
  ["unread", "未读卷册"],
  ["completed", "已读卷册"],
  ["favorites", "我的收藏"],
  ["list", "个人书单"],
  ["bookmarks", "我的书签"],
  ["history", "阅读历史"],
  ["preferences", "阅读偏好"],
] as const;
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
  if (tab.value === "preferences" || (tab.value === "list" && !listID.value)) {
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
    <aside>
      <small class="chapter">COMICSHELF / MY SPACE</small>
      <h2>我的阅读时光</h2>
      <p>故事读到哪里，都为你记着。</p>
      <nav>
        <button
          v-for="[id, label] in tabs"
          :key="id"
          :class="{ selected: tab === id }"
          :disabled="busy"
          @click="choose(id)"
        >
          {{ label }}
        </button>
      </nav>
    </aside>
    <section class="personal-main">
      <div class="personal-heading">
        <div>
          <small class="chapter">YOUR NEXT CHAPTER</small>
          <h1>个人阅读中心</h1>
        </div>
        <button :disabled="busy" @click="run(refresh)">刷新</button>
      </div>
      <div class="personal-stats">
        <article v-for="[key, label] in stats" :key="key">
          <strong>{{ overview?.stats[key] ?? 0 }}</strong
          ><span>{{ label }}</span>
        </article>
      </div>
      <p v-if="error" role="alert">
        {{ error }}
        <button :disabled="busy" @click="run(refresh)">重新加载</button>
      </p>
      <p v-if="notice" role="status">{{ notice }}</p>
      <template v-if="overview">
        <form
          v-if="tab === 'preferences'"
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
              ><button :disabled="busy">创建书单</button>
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
              ><button :disabled="busy">保存名称</button
              ><button
                type="button"
                :disabled="busy"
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
            class="personal-filter"
            @submit.prevent="
              page = 1;
              run(loadItems);
            "
          >
            <label
              >搜索作品<input
                v-model="q"
                maxlength="100"
                placeholder="中文名、原名或别名" /></label
            ><label v-if="tab === 'history'"
              >阅读日期<input type="date" v-model="date" /></label
            ><button :disabled="busy">搜索</button>
          </form>
          <h2>
            {{ tabs.find((t) => t[0] === tab)?.[1] }}
            <small>{{ total }}项</small>
          </h2>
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
              <button class="personal-title" @click="openWork(i.series_id)">
                {{ i.title }}</button
              ><small v-if="i.original_title !== i.title">{{
                i.original_title
              }}</small>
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
                    {{ tab === "bookmarks" ? "跳转书签" : "继续阅读" }}</button
                  ><button v-else @click="openWork(i.series_id)">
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
                  <button :disabled="busy" @click="run(() => bookmark(i))">
                    保存备注</button
                  ><button
                    :disabled="busy"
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
          <section v-if="tab === 'history'" class="personal-activity">
            <h2>近30天阅读活动</h2>
            <p>每个日期统计当天读过的不同卷册；不推算阅读时长。</p>
            <div class="activity-days">
              <span v-for="d in overview.activity" :key="d.day"
                >{{ d.day }} <strong>{{ d.books }}册</strong></span
              >
              <p v-if="!overview.activity.length">暂无阅读活动</p>
            </div>
          </section>
        </template>
      </template>
    </section>
  </main>
</template>
<style scoped>
.personal-shell {
  display: grid;
  grid-template-columns: 220px minmax(0, 1fr);
  gap: 32px;
}
.personal-shell nav {
  display: flex;
  flex-direction: column !important;
  gap: 8px;
  flex-wrap: wrap;
}
.personal-shell aside {
  grid-area: 1/1;
  padding: 16px;
}
.personal-main {
  grid-area: 1/2/3/3;
  min-width: 0;
  margin-top: 0;
  padding: 24px;
}
.personal-shell::after {
  grid-area: 2/1;
}
.personal-filter,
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
  max-width: 580px;
}
.personal-preferences label {
  margin: 20px 0;
}
.activity-days {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
}
.activity-days span {
  border: 1px solid var(--line);
  border-radius: 12px;
  padding: 12px;
}
.personal-activity {
  margin-top: 32px;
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
  .personal-shell {
    display: grid;
    grid-template-columns: 1fr;
  }
  .personal-shell aside {
    grid-area: 1/1;
  }
  .personal-shell::after {
    grid-area: 2/1;
    height: 220px;
    aspect-ratio: auto;
  }
  .personal-main {
    grid-area: 3/1;
    padding: 16px;
  }
  .personal-shell nav {
    flex-direction: row !important;
    flex-wrap: wrap;
  }
  .personal-heading h1 {
    font-size: 26px;
  }
  .personal-stats article {
    padding: 12px;
  }
}
</style>
