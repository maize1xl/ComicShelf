<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { request } from "./store";
defineProps<{ ptEnabled: boolean }>();
type Config = {
  enabled: boolean;
  configured: boolean;
  endpoint: string;
  interval_minutes: number;
  sites: string[];
  revision: number;
  last_run: string | null;
  last_error: string;
};
type Site = {
  id: string;
  name: string;
  origin: string;
  enabled: boolean;
  has_cookie: boolean;
  last_error: string;
};
const cfg = ref<Config>(),
  sites = ref<Site[]>([]),
  user = ref(""),
  password = ref(""),
  clear = ref(false),
  busy = ref(false),
  saved = ref(""),
  error = ref(""),
  notice = ref("");
const dirty = computed(
  () =>
    saved.value !== JSON.stringify(cfg.value) ||
    !!user.value ||
    !!password.value ||
    clear.value,
);
async function load() {
  [cfg.value, sites.value] = await Promise.all([
    request<Config>("pt/cookie-config"),
    request<Site[]>("pt/sites"),
  ]);
  saved.value = JSON.stringify(cfg.value);
  user.value = password.value = "";
  clear.value = false;
}
async function run(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  notice.value = error.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = e instanceof Error ? e.message : "请求失败";
  } finally {
    busy.value = false;
  }
}
async function save() {
  await request("pt/cookie-config", "PUT", {
    ...cfg.value,
    user: user.value,
    password: password.value,
    clear: clear.value,
  });
  await load();
  notice.value = "配置已保存";
}
async function sync(test: boolean) {
  const result = await request<{ matched_sites: number }>(
    "pt/cookie-config/" + (test ? "test" : "sync"),
    "POST",
    {},
  );
  await load();
  notice.value =
    (test ? "测试通过，未写入站点数据" : "同步完成") +
    "，匹配 " +
    result.matched_sites +
    " 个站点";
}
onMounted(() => run(load));
</script>
<template>
  <section class="cloud">
    <h2>CookieCloud 登录态同步</h2>
    <p>
      仅用于勾选的 HTTPS 站点。请在浏览器扩展中仅同步所需 PT
      域名。系统不导入浏览器本地存储，也不会自动添加站点。
    </p>
    <p v-if="!ptEnabled">PT 总开关已关闭，暂停所有连接与同步。</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <form v-if="cfg" @submit.prevent="run(save)">
      <fieldset :disabled="busy">
        <label class="line"
          ><input
            v-model="cfg.enabled"
            type="checkbox"
            :disabled="clear"
          />启用定时同步</label
        >
        <div class="grid-cloud">
          <label
            >服务地址<input
              v-model.trim="cfg.endpoint"
              placeholder="https://你的服务地址"
              type="url"
              :required="cfg.enabled && !clear" /></label
          ><label
            >同步间隔（分钟）<input
              v-model.number="cfg.interval_minutes"
              type="number"
              required
              min="15"
              max="10080" /></label
          ><label
            >用户 Key<input
              v-model.trim="user"
              type="password"
              autocomplete="new-password"
              :disabled="clear"
              :placeholder="
                cfg.configured ? '已保存，留空保留' : '请输入用户 Key'
              " /></label
          ><label
            >端对端加密密码<input
              v-model="password"
              type="password"
              autocomplete="new-password"
              :disabled="clear"
              :placeholder="
                cfg.configured ? '已保存，留空保留' : '请输入同步密码'
              "
          /></label>
        </div>
        <label v-if="cfg.configured" class="line"
          ><input
            type="checkbox"
            v-model="clear"
          />保存时关闭同步并清除本地凭据与站点 Cookie</label
        >
        <h3>允许同步的站点</h3>
        <p>
          仅匹配完全相同的主机名。取消勾选并保存会清除该站点的同步数据。已同步不代表登录一定有效，请通过站点连接测试核对。
        </p>
        <p v-if="!sites.length">请先到站点管理添加站点。</p>
        <label v-for="s in sites" :key="s.id" class="line"
          ><input
            v-model="cfg.sites"
            type="checkbox"
            :value="s.id"
            :disabled="
              !s.origin.startsWith('https://') && !cfg.sites.includes(s.id)
            "
          /><span>{{ s.name }} · {{ s.origin }}</span
          ><small>{{
            !s.enabled
              ? "已停用"
              : !s.origin.startsWith("https://")
                ? "需要 HTTPS"
                : s.has_cookie
                  ? "已有同步数据"
                  : "未同步"
          }}</small></label
        >
        <p v-if="cfg.last_run">
          最近同步 {{ new Date(cfg.last_run).toLocaleString() }}
          {{ cfg.last_error }}
        </p>
        <div class="buttons">
          <button class="primary" :disabled="!dirty">保存配置</button
          ><button
            v-for="mode in ['test', 'sync']"
            :key="mode"
            type="button"
            :disabled="dirty || !ptEnabled || !cfg.enabled"
            @click="run(() => sync(mode === 'test'))"
          >
            {{ mode === "test" ? "测试连接" : "立即同步" }}
          </button>
        </div>
      </fieldset>
    </form>
  </section>
</template>
<style scoped>
.cloud {
  max-width: 940px;
}
.cloud fieldset {
  border: none;
  padding: 0;
  min-width: 0;
}
.cloud p {
  color: var(--muted);
  line-height: 1.7;
  margin: 0.75rem 0;
}
.cloud .grid-cloud {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1rem;
}
.cloud label {
  display: grid;
  gap: 0.5rem;
}
.cloud input {
  min-width: 0;
  width: 100%;
}
.cloud .line,
.buttons {
  display: flex;
  gap: 0.7rem;
  align-items: center;
  flex-wrap: wrap;
  margin: 1rem 0;
  overflow-wrap: anywhere;
}
.cloud .line input {
  width: auto;
}
.cloud h3 {
  margin-top: 1.5rem;
  font-weight: 600;
}
.cloud [role="alert"] {
  color: #bf4747;
}
.cloud [role="status"] {
  color: var(--accent);
}
@media (max-width: 640px) {
  .cloud .grid-cloud {
    grid-template-columns: 1fr;
  }
}
</style>
