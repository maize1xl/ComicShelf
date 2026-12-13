<script setup lang="ts">
import { onMounted, ref } from "vue";
import { request, useAdmin, ApiError } from "./store";
type Token = {
  id: string;
  name: string;
  prefix: string;
  scopes: string[];
  roots: string[];
  created_at: string;
  expires_at: string;
  revoked_at: string | null;
  last_used_at: string | null;
};
const admin = useAdmin(),
  tokens = ref<Token[]>([]),
  roots = ref<{ id: string; name: string }[]>([]),
  name = ref(""),
  days = ref(30),
  scopes = ref(["library:read", "reader:read"]),
  selected = ref<string[]>([]),
  secret = ref(""),
  error = ref(""),
  busy = ref(false),
  notice = ref("");
const labels: Record<string, string> = {
  "library:read": "浏览与搜索作品 / OPDS目录",
  "download:read": "OPDS下载原文件（单独授权）",
  "reader:read": "阅读清单与漫画页",
  "personal:read": "查看本人阅读记录",
  "personal:write": "修改本人收藏、书单与进度",
  "tasks:read": "查看授权库任务",
  "scan:write": "创建、取消与重试扫描",
};
async function load() {
  [tokens.value, roots.value] = await Promise.all([
    request<Token[]>("account/tokens"),
    request<typeof roots.value>("libraries"),
  ]);
}
async function run(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  notice.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = e instanceof Error ? e.message : "操作失败";
    if (e instanceof ApiError && e.status === 401) await admin.load();
  } finally {
    busy.value = false;
  }
}
const creating = ref(false);
async function create() {
  secret.value = "";
  const v = await request<{ token: string }>("account/tokens", "POST", {
    name: name.value,
    days: days.value,
    scopes: scopes.value,
    roots: selected.value,
  });
  secret.value = v.token;
  creating.value = false;
  name.value = "";
  await load();
}
async function revoke(id: string) {
  await request("account/tokens/" + id + "/revoke", "POST", {});
  secret.value = "";
  await load();
  notice.value = "令牌已撤销，后续API与MCP请求将被拒绝";
}
async function copy() {
  await navigator.clipboard.writeText(secret.value);
  notice.value = "已复制，请保存在客户端的安全配置中";
}
const time = (s: string | null) =>
  s
    ? new Date(s).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai" })
    : "尚未使用";
onMounted(() => run(load));
</script>
<template>
  <section id="access-tokens" class="token-panel">
    <div class="token-heading">
      <h2>访问令牌</h2>
      <button
        class="primary"
        :disabled="busy || !!secret"
        aria-controls="token-create"
        :aria-expanded="creating"
        @click="creating = !creating"
      >
        {{ creating ? "收起表单" : "新建令牌" }}
      </button>
    </div>
    <p>
      用于开放API与MCP。令牌只能访问选中的资源库，权限不会超过你的账号。完整令牌只在创建时展示一次，最多30个有效令牌。
    </p>
    <p>
      修改或重置密码、停用账号会撤销令牌。管理员需先启用对应模块，写操作还需启用外部写入。
    </p>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <div v-if="secret" class="token-secret">
      <strong>请现在保存，离开页面后不能再次查看</strong
      ><label
        >新访问令牌<input
          aria-label="新访问令牌"
          :value="secret"
          readonly
          autocomplete="off"
          spellcheck="false"
      /></label>
      <div class="token-actions">
        <button @click="run(copy)">复制令牌</button
        ><button @click="secret = ''">我已保存，隐藏令牌</button>
      </div>
    </div>
    <form v-show="creating" id="token-create" @submit.prevent="run(create)">
      <label
        >令牌名称<input
          aria-label="令牌名称"
          v-model="name"
          maxlength="80"
          required
          placeholder="例如 家庭阅读客户端" /></label
      ><label
        >有效天数<input
          aria-label="令牌有效天数"
          type="number"
          min="1"
          max="365"
          v-model.number="days"
          required
      /></label>
      <fieldset>
        <legend>操作范围</legend>
        <label
          v-for="(title, id) in labels"
          v-show="admin.canManage || !['tasks:read', 'scan:write'].includes(id)"
          :key="id"
          class="token-check"
          ><input type="checkbox" :value="id" v-model="scopes" />{{
            title
          }}</label
        >
      </fieldset>
      <fieldset>
        <legend>允许访问的资源库</legend>
        <label v-for="r in roots" :key="r.id" class="token-check"
          ><input type="checkbox" :value="r.id" v-model="selected" />{{
            r.name
          }}</label
        >
        <p>
          未勾选资源库时，令牌无法查看任何漫画。账号撤权立即生效；新加入的库不会自动授予此令牌。
        </p>
      </fieldset>
      <button class="primary" :disabled="busy || !scopes.length">
        创建访问令牌
      </button>
    </form>
    <article v-for="t in tokens" :key="t.id" class="token-entry">
      <strong>{{ t.name }}</strong>
      <p>
        {{ t.prefix }}… ·
        {{
          t.revoked_at
            ? "已撤销"
            : new Date(t.expires_at).getTime() <= Date.now()
              ? "已过期"
              : "有效"
        }}
      </p>
      <p>
        {{ t.scopes.map((s) => labels[s] || s).join("、") }} ·
        {{ t.roots.length }} 个库
      </p>
      <small
        >到期 {{ time(t.expires_at) }} · 最近使用
        {{ time(t.last_used_at) }}（北京时间）</small
      ><button
        class="danger"
        v-if="!t.revoked_at"
        :disabled="busy"
        @click="run(() => revoke(t.id))"
      >
        撤销令牌
      </button>
    </article>
    <p v-if="!tokens.length">还没有创建访问令牌。</p>
  </section>
</template>
<style scoped>
.token-panel {
  min-width: 0;
}
.token-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}
.token-panel h2 {
  font-size: 1.2rem;
  font-weight: 700;
}
.token-panel label {
  margin: 12px 0;
}
.token-check {
  display: flex;
  align-items: center;
  gap: 10px;
  overflow-wrap: anywhere;
}
.token-check input {
  width: auto;
  flex-shrink: 0;
}
.token-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 12px;
}
.token-secret {
  padding: 16px;
  border: 2px solid var(--accent);
  border-radius: 12px;
  margin: 20px 0;
}
.token-entry {
  overflow-wrap: anywhere;
  padding: 20px 0;
}
.token-entry button {
  display: block;
  margin-top: 12px;
}
.token-panel form {
  padding: 16px;
  margin: 20px 0;
  box-shadow: none;
}
.token-panel fieldset {
  margin: 18px 0;
}
</style>
