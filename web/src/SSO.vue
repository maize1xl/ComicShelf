<script setup lang="ts">
import { onMounted, ref } from "vue";
import { request } from "./store";
type Config = {
  enabled: boolean;
  auto_login: boolean;
  auto_create: boolean;
  issuer: string;
  client_id: string;
  redirect_uri: string;
  revision: number;
  has_secret: boolean;
};
const config = ref<Config>(),
  secret = ref(""),
  clear = ref(false),
  busy = ref(false),
  error = ref(""),
  notice = ref("");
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
async function load() {
  config.value = await request<Config>("sso");
  if (!config.value.redirect_uri)
    config.value.redirect_uri = location.origin + "/api/v1/auth/oidc/callback";
  secret.value = "";
  clear.value = false;
}
async function save() {
  config.value = await request<Config>("sso", "PUT", {
    ...config.value,
    ...(secret.value
      ? { client_secret: secret.value }
      : clear.value
        ? { client_secret: "" }
        : {}),
  });
  secret.value = "";
  clear.value = false;
  notice.value = "单点登录配置已保存";
}
onMounted(() => run(load));
</script>
<template>
  <div>
    <h1>单点登录 · OIDC</h1>
    <p>
      配置一个标准身份提供商。未配置时使用本地登录，现有管理员账号继续保留。
    </p>
    <p role="alert" v-if="error">{{ error }}</p>
    <form v-if="config" @submit.prevent="run(save)">
      <label class="sso-check"
        ><input type="checkbox" v-model="config.enabled" />启用单点登录</label
      ><label
        >Issuer 地址<input
          type="url"
          v-model="config.issuer"
          placeholder="https://identity.example.com/realms/home"
          :required="config.enabled"
          maxlength="1000" /></label
      ><label
        >客户端 ID<input
          v-model="config.client_id"
          :required="config.enabled"
          maxlength="300" /></label
      ><label
        >客户端密钥<input
          type="password"
          v-model="secret"
          autocomplete="new-password"
          :placeholder="
            config.has_secret ? '已设置，留空保持原密钥' : '公共客户端可留空'
          "
          maxlength="4000" /></label
      ><label v-if="config.has_secret" class="sso-check"
        ><input
          type="checkbox"
          v-model="clear"
        />清除已保存的密钥（仅用于公共客户端）</label
      ><label
        >回调地址<input
          type="url"
          v-model="config.redirect_uri"
          :required="config.enabled"
          maxlength="1000"
      /></label>
      <p>
        将此回调地址原样登记到身份提供商。正式环境使用 HTTPS，本机联调允许
        localhost / 127.0.0.1。
      </p>
      <label class="sso-check"
        ><input
          type="checkbox"
          v-model="config.auto_login"
        />未登录时自动跳转身份提供商</label
      ><label class="sso-check"
        ><input
          type="checkbox"
          v-model="config.auto_create"
        />允许首次单点登录自动创建普通读者</label
      >
      <p>
        自动创建的用户默认无资源库权限，需管理员授权。关闭自动创建时，已有用户先在“我的账号”中绑定身份。不按邮箱自动合并账号。
      </p>
      <div class="flex gap-3">
        <button class="primary" :disabled="busy">保存配置</button
        ><button type="button" :disabled="busy" @click="run(load)">
          重新加载
        </button>
      </div>
      <p role="status">{{ notice }}</p>
    </form>
    <p>
      本地应急登录入口：<a href="/?local=1">打开本地登录</a
      >。停用单点登录不会删除外部身份绑定或个人阅读数据。
    </p>
  </div>
</template>
<style scoped>
label {
  margin-top: 16px;
}
.sso-check {
  display: flex;
  gap: 10px;
  align-items: center;
}
.sso-check input {
  width: auto;
}
a {
  color: var(--accent);
  text-decoration: underline;
}
</style>
