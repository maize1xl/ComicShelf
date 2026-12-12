<script setup lang="ts">
import { onMounted, ref } from "vue";
import { request } from "./store";
const entries = ref<
    {
      id: number;
      actor: string;
      action: string;
      target: string;
      created_at: string;
    }[]
  >([]),
  error = ref("");
const actions: Record<string, string> = {
  "login.local": "本地登录",
  "login.oidc": "单点登录",
  "user.create": "创建用户",
  "user.update_and_revoke": "修改用户并注销会话",
  "account.password": "修改本人密码",
  "session.revoke": "注销会话",
  "identity.bind": "绑定外部身份",
  "identity.unlink": "解除身份绑定",
  "oidc.configure": "修改单点登录配置",
  "user.oidc_create": "单点登录创建用户",
};
async function load() {
  try {
    entries.value = await request("security/events");
    error.value = "";
  } catch (e) {
    error.value = e instanceof Error ? e.message : "加载失败";
  }
}
onMounted(load);
</script>
<template>
  <div>
    <h1>安全审计</h1>
    <p>最近100条账号、授权与认证操作。记录不包含密码、令牌或客户端密钥。</p>
    <button @click="load">刷新记录</button>
    <p v-if="error" role="alert">{{ error }}</p>
    <article v-for="e in entries" :key="e.id" class="audit-row">
      <strong>{{ actions[e.action] || e.action }}</strong>
      <p>
        {{ e.actor }} ·
        {{
          new Date(e.created_at).toLocaleString("zh-CN", {
            timeZone: "Asia/Shanghai",
          })
        }}（北京时间）
      </p>
      <small>目标：{{ e.target }}</small>
    </article>
  </div>
</template>
<style scoped>
.audit-row {
  padding: 16px 0;
  border-bottom: 1px solid var(--line);
  overflow-wrap: anywhere;
}
</style>
