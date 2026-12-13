<script setup lang="ts">
import { onMounted, ref } from "vue";
import { request } from "./store";
type Site = {
  id: string;
  name: string;
  origin: string;
  enabled: boolean;
  search_kind: string;
  has_search_url: boolean;
  revision: number;
  feeds: number;
  last_error: string;
  last_checked_at: string | null;
  root_id: string;
  remote_path: string;
};
type Feed = {
  id: string;
  name: string;
  site_id: string | null;
  revision: number;
};
const roots = ref<{ id: string; name: string }[]>([]);
const sites = ref<Site[]>([]),
  feeds = ref<Feed[]>([]),
  busy = ref(false),
  error = ref(""),
  notice = ref("");
const blank = () => ({
  id: "",
  name: "",
  origin: "",
  enabled: false,
  search_kind: "none",
  search_url: "",
  revision: 0,
  root_id: "",
  remote_path: "",
});
const form = ref(blank());
async function load() {
  [sites.value, feeds.value, roots.value] = await Promise.all([
    request<Site[]>("pt/sites"),
    request<Feed[]>("pt/feeds"),
    request<typeof roots.value>("libraries"),
  ]);
}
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
function choose(site?: Site) {
  form.value = site ? { ...site, search_url: "" } : blank();
}
async function test(site: Site) {
  try {
    await request(`pt/sites/${site.id}/test`, "POST", {});
    notice.value = "站点连接正常";
  } finally {
    await load();
  }
}
async function save() {
  await request(
    "pt/sites" + (form.value.id ? "/" + form.value.id : ""),
    form.value.id ? "PUT" : "POST",
    form.value,
  );
  choose();
  await load();
  notice.value = "站点配置已保存";
}
async function bind(feed: Feed, event: Event) {
  const site_id = (event.target as HTMLSelectElement).value;
  await run(async () => {
    await request("pt/feeds/" + feed.id + "/site", "PUT", {
      site_id,
      revision: feed.revision,
    });
    await load();
    notice.value = "订阅归属已更新";
  });
  (event.target as HTMLSelectElement).value =
    feeds.value.find((f) => f.id === feed.id)?.site_id || "";
}
onMounted(() => run(load));
</script>
<template>
  <section class="sites">
    <header>
      <div>
        <h2>站点管理</h2>
        <p>
          一个站点可关联多个订阅。停用站点后停止搜索、订阅刷新和新增下载；外部做种不受影响。
        </p>
      </div>
      <button :disabled="busy" @click="run(load)">刷新</button>
    </header>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <div class="site-layout">
      <div>
        <p v-if="!sites.length">还没有站点。已有独立订阅可继续使用。</p>
        <article v-for="site in sites" :key="site.id">
          <h3>
            {{ site.name }}
            <small>{{ site.enabled ? "已启用" : "已停用" }}</small>
          </h3>
          <p class="origin">{{ site.origin }}</p>
          <p>
            {{ site.feeds }} 个订阅 ·
            {{
              site.search_kind === "torznab" ? "支持实时搜索" : "仅订阅历史搜索"
            }}
          </p>
          <p v-if="site.last_error" role="alert">{{ site.last_error }}</p>
          <div class="action-row">
            <button :disabled="busy" @click="choose(site)">编辑站点</button>
            <button
              :disabled="busy || !site.enabled"
              @click="run(() => test(site))"
            >
              测试连接
            </button>
          </div>
          <p v-if="site.last_checked_at">
            上次检查：{{ new Date(site.last_checked_at).toLocaleString() }}
          </p>
        </article>
      </div>
      <form @submit.prevent="run(save)">
        <h3>{{ form.id ? "编辑站点" : "添加站点" }}</h3>
        <label
          >站点名称<input v-model="form.name" required maxlength="100"
        /></label>
        <label
          >站点根地址<input
            v-model="form.origin"
            type="url"
            required
            placeholder="https://example.com"
        /></label>
        <label
          >搜索能力<select v-model="form.search_kind">
            <option value="none">仅使用订阅历史</option>
            <option value="torznab">Torznab 实时搜索</option>
          </select></label
        >
        <label v-if="form.search_kind === 'torznab'"
          >同站搜索接口<input
            v-model="form.search_url"
            type="password"
            autocomplete="new-password"
            :required="!form.id"
            :placeholder="
              form.id ? '留空保留已保存接口' : '完整接口地址，可包含 API key'
            "
        /></label>
        <label
          >实时搜索下载入库到<select v-model="form.root_id">
            <option value="">仅下载，暂不自动入库</option>
            <option v-for="root in roots" :key="root.id" :value="root.id">
              {{ root.name }}
            </option>
          </select></label
        >
        <label
          >下载器端对应目录<input
            v-model="form.remote_path"
            placeholder="路径一致可留空；不同则填写下载器端目录"
            maxlength="2048"
        /></label>
        <label class="toggle"
          ><input v-model="form.enabled" type="checkbox" />启用站点（仍受 PT
          总开关控制）</label
        >
        <div class="action-row">
          <button class="primary" :disabled="busy" type="submit">
            保存站点</button
          ><button v-if="form.id" type="button" @click="choose()">
            取消编辑
          </button>
        </div>
      </form>
    </div>
    <h3>订阅归属</h3>
    <p>只允许绑定同站地址，未绑定的订阅保持独立运行。</p>
    <div v-for="feed in feeds" :key="feed.id" class="binding">
      <span>{{ feed.name }}</span><select
        :value="feed.site_id || ''"
        :disabled="busy"
        :aria-label="feed.name + '所属站点'"
        @change="bind(feed, $event)"
      >
        <option value="">独立订阅</option>
        <option v-for="site in sites" :key="site.id" :value="site.id">
          {{ site.name }}
        </option>
      </select>
    </div>
  </section>
</template>
<style scoped>
.sites {
  display: grid;
  gap: 1rem;
}
.sites header {
  display: flex;
  gap: 1rem;
  justify-content: space-between;
  align-items: start;
}
.site-layout {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 1.3rem;
}
.sites article,
.sites form {
  padding: 1rem;
  border: 1px solid var(--line);
  border-radius: 14px;
  margin-bottom: 1rem;
}
.sites form,
.sites label {
  display: grid;
  gap: 0.6rem;
}
.sites form {
  align-content: start;
  gap: 1rem;
}
.sites input,
.sites select {
  width: 100%;
  min-width: 0;
}
.sites .toggle {
  display: flex;
  align-items: center;
}
.sites .toggle input {
  width: auto;
}
.origin {
  overflow-wrap: anywhere;
}
.binding {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
}
.binding select {
  max-width: 20rem;
}
small {
  font-size: 0.75rem;
  font-weight: normal;
}
@media (max-width: 720px) {
  .site-layout {
    grid-template-columns: 1fr;
  }
  .binding {
    align-items: stretch;
    flex-direction: column;
  }
  .binding select {
    max-width: none;
  }
}
</style>
