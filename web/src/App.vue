<script setup lang="ts">
import { ref, watch, computed, onMounted, onBeforeUnmount } from "vue";
function followHash() {
  if (!admin.saved) return;
  if (location.hash === "#page/schedules" && admin.canManage) {
    window.history.replaceState(null, "", "#page/libraries");
  }
  const page = location.hash.startsWith("#page/")
    ? location.hash.slice(6)
    : location.hash === "#account"
      ? "account"
      : location.hash === "#personal"
        ? "personal"
        : "shelf";
  const allowed = [
    "shelf",
    "search",
    "notices",
    ...(admin.ptEnabled ? ["downloads"] : []),
    "personal",
    "account",
    ...(admin.canManage ? ["management", "libraries", "tasks"] : []),
    ...(admin.isAdmin
      ? [
          "settings", "ai", "classification",
          "history",
          "integrations","readers",
          ...(admin.ptEnabled ? ["pt"] : []),
          "users",
          "sso",
          "security",
          "cache",
          "operations",
        ]
      : []),
  ];
  admin.page = allowed.includes(page) ? page : "shelf";
  if (admin.page === "history") void run(history);
}
onMounted(() => window.addEventListener("hashchange", followHash));
onBeforeUnmount(() => window.removeEventListener("hashchange", followHash));
import Libraries from "./Libraries.vue";
import Shelf from "./Shelf.vue";
import GlobalSearch from "./GlobalSearch.vue";
import Personal from "./Personal.vue";
import Account from "./Account.vue";
import Management from "./Management.vue";
import Readers from "./Readers.vue";
import Integrations from "./Integrations.vue";
import PT from "./PT.vue";
import AISettings from "./AISettings.vue";
import DownloadCenter from "./DownloadCenter.vue";
import ClassificationRules from "./ClassificationRules.vue";
import Users from "./Users.vue";
import SSO from "./SSO.vue";
import SecurityEvents from "./SecurityEvents.vue";
function ssoLogin() {
  sessionStorage.removeItem("cs_local");
  location.assign(
    "/api/v1/auth/oidc/start?return=" + encodeURIComponent("/" + location.hash),
  );
}
function navigatePage(page: string) {
  location.hash =
    page === "shelf"
      ? ""
      : ["personal", "account"].includes(page)
        ? page
        : "page/" + page;
  admin.page = page;
  if (page === "history") void run(history);
  window.scrollTo({ top: 0 });
}
function toggleTheme() {
  const dark =
    document.documentElement.dataset.theme === "dark" ||
    (document.documentElement.dataset.theme === "system" &&
      matchMedia("(prefers-color-scheme: dark)").matches);
  if (draft.value) draft.value.theme = dark ? "light" : "dark";
}
import AppShell from "./AppShell.vue";
import BackgroundSettings from "./BackgroundSettings.vue";
import CDNSettings from "./CDNSettings.vue";
import defaultBackground from "./character.webp";
import { SwitchRoot, SwitchThumb } from "reka-ui";
import {
  LibraryBig,
  LogOut,
  Monitor,
  Moon,
  Sun,
  ShieldCheck,
  History,
  SlidersHorizontal,
} from "lucide-vue-next";
import { useAdmin, request, ApiError, type Settings } from "./store";
const selectedLibrary = ref("");
const admin = useAdmin(),
  busy = ref(false),
  error = ref(""),
  notice = ref(""),
  username = ref(""),
  password = ref(""),
  key = ref("");
const draft = ref<Settings>(),
  entries = ref<
    {
      revision: number;
      username: string;
      site_name: string;
      changed_at: string;
    }[]
  >([]);
const setup = computed(() => admin.page === "setup");
const imageFields = [
  ["cover_width", "封面宽度上限 (px)", 120, 960],
  ["cover_quality", "封面质量 (%)", 40, 100],
  ["page_width", "阅读图宽度上限 (px)", 640, 4096],
  ["page_quality", "阅读图质量 (%)", 40, 100],
  ["workers", "同时处理图片数", 1, 4],
  ["memory_mb", "内存缓存 (MiB)", 0, 1024],
  ["disk_gb", "磁盘缓存 (GiB)", 0, 100],
] as const;
const themes = [
  ["system", "跟随系统", Monitor],
  ["light", "浅色", Sun],
  ["dark", "深色", Moon],
] as const;
watch(
  () => admin.saved,
  (s) => {
    draft.value = s ? { ...s } : undefined;
    document.title = s?.site_name || "ComicShelf";
  },
);
watch(
  () => draft.value?.theme,
  (t) => (document.documentElement.dataset.theme = t || "system"),
  { immediate: true },
);
async function run(action: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = notice.value = "";
  try {
    await action();
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      admin.$reset();
      admin.page = "login";
      entries.value = [];
    }
    error.value =
      e instanceof ApiError ? e.message : "连接失败，请检查服务后重试";
  } finally {
    busy.value = false;
  }
}
async function auth() {
  await request(admin.page, "POST", {
    username: username.value,
    password: password.value,
    key: key.value,
  });
  key.value = password.value = "";
  await admin.load();
}
async function togglePT(enabled: boolean) {
  if (!admin.isAdmin) return;
  const config = await request<{ enabled: boolean; revision: number }>("pt/settings");
  if (config.enabled !== enabled) {
    await request("pt/settings", "PUT", { ...config, enabled });
  }
  admin.ptEnabled = enabled;
}
async function save() {
  admin.saved = await request<Settings>("settings", "PUT", draft.value);
  notice.value = "已保存到数据库";
}
async function history() {
  entries.value = await request("history");
  admin.page = "history";
}
async function logout() {
  sessionStorage.setItem("cs_local", "1");
  await request("logout", "POST");
  admin.$reset();
  admin.page = "login";
  entries.value = [];
  await admin.load();
}
watch(
  () => admin.page,
  (page) => {
    if (
      admin.saved &&
      !["shelf", "personal", "account"].includes(page) &&
      location.hash !== "#page/" + page
    )
      location.hash = "page/" + page;
  },
);
run(() => admin.load()).then(() => {
  followHash();
  if (location.hash === "#login-error")
    error.value =
      "单点登录未完成：身份未绑定、账号未启用或认证校验失败。可使用本地账号登录后检查配置。";
});
</script>
<template>
  <div :class="{ 'app-layout': admin.saved }">
    <div
      v-if="admin.saved"
      class="app-background"
      :class="{ 'custom-background': admin.background.custom }"
      aria-hidden="true"
      :style="{
        backgroundImage: `url('${admin.background.custom ? '/api/v1/appearance/background/image?cs_static=background&v=' + admin.background.revision : defaultBackground}')`,
        opacity:
          (admin.backgroundPreviewOpacity ?? admin.background.opacity) / 100,
      }"
    ></div>
    <AppShell
      v-if="admin.saved"
      @navigate="navigatePage"
      @logout="run(logout)"
      @theme="toggleTheme"
    />
    <header
      v-if="!admin.saved"
      class="flex flex-wrap gap-3 items-center justify-between"
    >
      <div class="flex items-center gap-3 min-w-0">
        <span class="logo"><LibraryBig /></span
        ><strong class="truncate">ComicShelf</strong>
      </div>
      <nav v-if="admin.saved" class="flex gap-2 flex-wrap">
        <button @click="navigatePage('shelf')">漫画书架</button
        ><button @click="navigatePage('personal')">个人中心</button>
        <button @click="navigatePage('account')">我的账号</button>
      </nav>
      <button
        v-if="admin.saved"
        @click="run(logout)"
        class="flex items-center gap-2 shrink-0"
      >
        <span class="max-w-32 truncate">{{ admin.name }}</span
        ><LogOut :size="16" />退出</button
      ><small v-else>v0.15.0</small>
    </header>
    <div
      id="main-content"
      :class="{ 'app-content': admin.saved }"
      tabindex="-1"
    >
      <main v-if="!admin.saved" class="auth">
        <section v-if="admin.page === 'loading'">
          {{ busy ? "正在连接…" : error }}
          <button v-if="!busy" @click="run(() => admin.load())">重试</button>
        </section>
        <form v-else @submit.prevent="run(auth)">
          <div class="chapter">
            COMICSHELF　/　{{ setup ? "PROLOGUE" : "WELCOME BACK" }}
          </div>
          <h1>{{ setup ? "创建首位管理员" : "登录 ComicShelf" }}</h1>
          <p>
            {{
              setup
                ? "使用部署时设置的初始化密钥完成首次配置。"
                : "欢迎回来，喜欢的故事都在书架等你。"
            }}
          </p>
          <label v-if="setup"
            >初始化密钥<input
              type="password"
              v-model="key"
              required
              autocomplete="off"
          /></label>
          <label
            >账号<input
              v-model="username"
              autocomplete="username"
              required
              maxlength="48"
          /></label>
          <label
            >密码<input
              type="password"
              v-model="password"
              :autocomplete="setup ? 'new-password' : 'current-password'"
              required
              minlength="6"
          /></label>
          <p v-if="setup">至少 6 个字符，最多 72 字节。</p>
          <p role="alert">{{ error }}</p>
          <button class="primary w-full" :disabled="busy">
            {{ busy ? "处理中…" : setup ? "创建并进入管理中心" : "登录" }}
          </button>
          <button
            v-if="!setup && admin.oidcEnabled"
            type="button"
            class="w-full"
            @click="ssoLogin"
          >
            使用单点登录
          </button>
        </form>
      </main>
      <Account v-else-if="admin.page === 'account'" />
      <Personal v-else-if="admin.page === 'personal'" />
      <Shelf v-else-if="admin.page === 'shelf'" />
      <GlobalSearch v-else-if="admin.page === 'search'" />
      <AISettings v-else-if="admin.page === 'ai' && admin.isAdmin" />
      <DownloadCenter v-else-if="admin.page === 'notices'" inbox />
      <DownloadCenter v-else-if="admin.page === 'downloads' && admin.ptEnabled" />
      <ClassificationRules v-else-if="admin.page === 'classification' && admin.isAdmin" />
      <main
        v-else-if="draft && admin.canManage"
        class="panel"
        :class="{
          'operations-panel': ['management', 'integrations', 'pt'].includes(
            admin.page,
          ),
        }"
      >
        <div class="min-w-0">
          <Management
            v-if="
              ['management', 'tasks', 'cache', 'operations'].includes(
                admin.page,
              )
            "
            :initial-tab="admin.page === 'management' ? 'overview' : admin.page"
            @navigate="navigatePage"
            @open-library="
              (id) => {
                selectedLibrary = id;
                admin.page = 'libraries';
              }
            "
          />
          <Users v-else-if="admin.page === 'users' && admin.isAdmin" />
          <Readers v-else-if="admin.page === 'readers' && admin.isAdmin" />
 <Integrations
            v-else-if="admin.page === 'integrations' && admin.isAdmin"
          />
          <PT v-else-if="admin.page === 'pt' && admin.isAdmin && admin.ptEnabled" />
          <SSO v-else-if="admin.page === 'sso' && admin.isAdmin" />
          <SecurityEvents
            v-else-if="admin.page === 'security' && admin.isAdmin"
          />
          <Libraries
            v-else-if="admin.page === 'libraries'"
            :initial-root="selectedLibrary"
          />
          <template v-else-if="admin.page === 'settings'"
            ><h1>系统设置</h1>
            <p>设置管理中心的站点名称和外观。</p>
            <BackgroundSettings />
            <CDNSettings v-if="admin.isAdmin" />
            <div v-if="admin.isAdmin" class="my-6 flex items-center justify-between gap-4">
              <div>
                PT 与订阅
                <p>切换后立即生效。关闭时隐藏相关入口，保留配置和历史，不影响外部做种。</p>
              </div>
              <SwitchRoot
                class="switch shrink-0"
                aria-label="启用 PT 与订阅"
                :disabled="busy"
                :model-value="admin.ptEnabled"
                @update:model-value="(value) => run(() => togglePT(value))"
              ><SwitchThumb class="thumb" /></SwitchRoot>
            </div>
            <form @submit.prevent="run(save)">
              <label
                >站点名称<input
                  v-model="draft.site_name"
                  maxlength="60"
                  required
              /></label>
              <fieldset>
                <legend>显示主题</legend>
                <div class="grid grid-cols-3 gap-3">
                  <button
                    v-for="[id, title, icon] in themes"
                    type="button"
                    :aria-pressed="draft.theme === id"
                    :class="{ selected: draft.theme === id }"
                    @click="draft.theme = id"
                  >
                    <component :is="icon" />{{ title }}
                  </button>
                </div>
              </fieldset>
              <div class="flex items-center justify-between gap-4">
                <div>
                  显示系统状态
                  <p>在设置页下方显示版本和源文件保护状态。</p>
                </div>
                <SwitchRoot
                  class="switch"
                  aria-label="显示系统状态"
                  v-model="draft.show_status"
                  ><SwitchThumb class="thumb"
                /></SwitchRoot>
              </div>
              <fieldset class="mt-6">
                <legend>图片与缓存</legend>
                <p>
                  按需生成 WebP，保留原图比例。缓存容量设为 0 可停用该层缓存。
                </p>
                <div class="grid grid-cols-1 sm:grid-cols-2 gap-4 my-4">
                  <label
                    v-for="[field, title, min, max] in imageFields"
                    :key="field"
                  >
                    {{ title }} <small>{{ min }}–{{ max }}</small>
                    <input
                      type="number"
                      v-model.number="draft[field]"
                      :min="min"
                      :max="max"
                      required
                    />
                  </label>
                </div>
                <div class="flex items-center justify-between gap-4">
                  <div>
                    自动清理磁盘缓存
                    <p>空间不足时淘汰旧缓存。关闭后，缓存满时暂停写入。</p>
                  </div>
                  <SwitchRoot
                    class="switch"
                    aria-label="自动清理磁盘缓存"
                    v-model="draft.auto_clean"
                    ><SwitchThumb class="thumb"
                  /></SwitchRoot>
                </div>
              </fieldset>
              <div class="flex flex-wrap gap-4 items-center justify-end mt-8">
                <small role="status">{{ notice }}</small
                ><button
                  type="button"
                  :disabled="busy"
                  @click="run(() => admin.load())"
                >
                  重新加载</button
                ><button class="primary" :disabled="busy">保存设置</button>
              </div>
            </form>
            <p v-if="draft.show_status" class="flex gap-2 items-center mt-4">
              <ShieldCheck :size="17" />源文件只读 · v0.15.0 · 配置版本
              {{ admin.saved.revision }}
            </p></template
          >
          <template v-else
            ><h1>变更记录</h1>
            <p>最近 30 次配置保存记录</p>
            <section>
              <article
                v-for="e in entries"
                :key="e.revision"
                class="py-3 break-all"
              >
                #{{ e.revision }}　{{ e.site_name }}
                <p>
                  {{ e.username }} ·
                  {{
                    new Date(e.changed_at).toLocaleString("zh-CN", {
                      timeZone: "Asia/Shanghai",
                    })
                  }}（北京时间）
                </p>
              </article>
            </section></template
          >
          <p role="alert">{{ error }}</p>
        </div>
      </main>
    </div>
  </div>
</template>
<style scoped>
@media (max-width: 850px) {
  .operations-panel {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: auto auto auto;
    row-gap: 20px;
  }
  .operations-panel > aside {
    grid-area: 1/1;
    margin-bottom: 0;
  }
  .operations-panel::after {
    grid-area: 2/1;
    height: 220px;
    margin-top: 0;
  }
  .operations-panel > div {
    grid-area: 3/1;
  }
}
</style>
