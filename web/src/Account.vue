<script setup lang="ts">
import { onMounted, ref } from "vue";
import { request, useAdmin, ApiError } from "./store";
import Tokens from "./Tokens.vue";
type Account = {
  display_name: string;
  has_password: boolean;
  oidc_enabled: boolean;
  sessions: {
    id: string;
    current: boolean;
    created_at: string;
    expires_at: string;
    user_agent: string;
    auth_method: string;
  }[];
  identities: { id: string; issuer: string; subject: string }[];
};
const admin = useAdmin(),
  data = ref<Account>(),
  busy = ref(false),
  error = ref(""),
  notice = ref(""),
  current = ref(""),
  password = ref(""),
  confirm = ref(""),
  bindPassword = ref("");
async function run(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = notice.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = e instanceof Error ? e.message : "操作失败";
    if (e instanceof ApiError && e.status === 401) {
      admin.$reset();
      admin.page = "login";
    }
  } finally {
    busy.value = false;
  }
}
async function load() {
  data.value = await request<Account>("account");
}
async function profile() {
  await request("account/profile", "PUT", {
    display_name: data.value!.display_name,
  });
  admin.displayName = data.value!.display_name;
  notice.value = "显示名称已保存";
}
async function change() {
  if (password.value !== confirm.value) {
    error.value = "两次新密码不一致";
    return;
  }
  await request("account/password", "PUT", {
    current_password: current.value,
    password: password.value,
  });
  current.value = password.value = confirm.value = "";
  sessionStorage.setItem("cs_local", "1");
  await admin.load();
}
async function revoke(id: string, current: boolean) {
  await request("account/sessions/" + id + "/revoke", "POST", {});
  if (current) {
    sessionStorage.setItem("cs_local", "1");
    await admin.load();
  } else await load();
}
async function bind() {
  const v = await request<{ url: string }>("account/oidc/start", "POST", {
    password: bindPassword.value,
  });
  bindPassword.value = "";
  location.assign(v.url);
}
async function unlink(id: string) {
  await request("account/identities/" + id + "/unlink", "POST", {
    password: bindPassword.value,
  });
  bindPassword.value = "";
  await load();
  notice.value = "绑定已解除，相关单点登录会话已注销";
}
const time = (s: string) =>
  new Date(s).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai" });
onMounted(() => run(load));
</script>
<template>
  <main class="panel account-shell">
    <aside>
      <small class="chapter">COMICSHELF / ACCOUNT</small>
      <h2>我的账号</h2>
      <p>{{ admin.name }}</p>
      <p>管理自己的资料与登录设备。</p>
    </aside>
    <div class="account-main">
      <h1>账号与登录</h1>
      <p v-if="error" role="alert">
        {{ error }} <button @click="run(load)">刷新</button>
      </p>
      <p v-if="notice" role="status">{{ notice }}</p>
      <template v-if="data">
        <form @submit.prevent="run(profile)">
          <h2>个人资料</h2>
          <label
            >显示名称<input v-model="data.display_name" maxlength="80" /></label
          ><button :disabled="busy">保存资料</button>
        </form>
        <form v-if="data.has_password" @submit.prevent="run(change)">
          <h2>修改密码</h2>
          <p>
            修改后所有设备需重新登录，访问令牌也会撤销。密码至少6个字符，最多72字节。
          </p>
          <label
            >当前密码<input
              type="password"
              v-model="current"
              autocomplete="current-password"
              required /></label
          ><label
            >新密码<input
              type="password"
              v-model="password"
              autocomplete="new-password"
              minlength="6"
              required /></label
          ><label
            >确认新密码<input
              type="password"
              v-model="confirm"
              autocomplete="new-password"
              minlength="6"
              required /></label
          ><button :disabled="busy">修改并重新登录</button>
        </form>
        <section>
          <h2>单点登录身份</h2>
          <p v-if="!data.identities.length">
            尚未绑定外部身份。绑定后可使用统一账号登录，保留原有阅读数据。
          </p>
          <label
            v-if="
              data.has_password && (data.oidc_enabled || data.identities.length)
            "
            >验证本地密码<input
              type="password"
              v-model="bindPassword"
              autocomplete="current-password" /></label
          ><button
            v-if="
              data.has_password && data.oidc_enabled && !data.identities.length
            "
            :disabled="busy || !bindPassword"
            @click="run(bind)"
          >
            绑定单点登录身份
          </button>
          <article v-for="i in data.identities" :key="i.id">
            <strong>{{ i.issuer }}</strong>
            <p>身份编号：{{ i.subject }}</p>
            <button
              v-if="data.has_password"
              :disabled="busy || !bindPassword"
              @click="run(() => unlink(i.id))"
            >
              解除绑定
            </button>
          </article>
          <p v-if="!data.has_password">
            此账号使用外部身份登录；如需设置本地密码，请联系系统管理员。
          </p>
        </section>
        <section>
          <h2>有效登录会话</h2>
          <article v-for="s in data.sessions" :key="s.id">
            <strong
              >{{ s.current ? "当前设备" : "其他设备" }} ·
              {{ s.auth_method === "oidc" ? "单点登录" : "本地登录" }}</strong
            >
            <p>{{ s.user_agent || "浏览器信息未记录" }}</p>
            <small
              >{{ time(s.created_at) }} 登记 ·
              {{ time(s.expires_at) }} 到期（北京时间）</small
            ><button
              :disabled="busy"
              @click="run(() => revoke(s.id, s.current))"
            >
              {{ s.current ? "退出当前设备" : "注销此会话" }}
            </button>
          </article>
        </section>
        <Tokens />
      </template>
    </div>
  </main>
</template>
<style scoped>
.account-shell {
  display: grid;
}
.account-main {
  min-width: 0;
}
.account-shell aside {
  min-width: 0;
  overflow-wrap: anywhere;
}
label {
  margin: 12px 0;
}
article {
  padding: 16px 0;
  border-top: 1px solid var(--line);
  overflow-wrap: anywhere;
}
article button {
  display: block;
  margin-top: 12px;
}
@media (max-width: 720px) {
  .account-shell {
    grid-template-columns: 1fr;
  }
  .account-shell aside {
    grid-area: 1/1;
  }
  .account-shell::after {
    grid-area: 2/1;
  }
  .account-shell > .account-main {
    grid-area: 3/1;
  }
}
</style>
