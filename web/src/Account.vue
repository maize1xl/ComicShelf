<script setup lang="ts">
import { onMounted, ref } from "vue";
import { request, useAdmin, ApiError } from "./store";
import Tokens from "./Tokens.vue";
import {
  UserRound,
  ShieldCheck,
  MonitorSmartphone,
  KeyRound,
  Camera,
  Link2,
  Laptop,
  ChevronDown,
} from "lucide-vue-next";
const sections = [
  { id: "profile", label: "个人资料", icon: UserRound },
  { id: "security", label: "账号安全", icon: ShieldCheck },
  { id: "sessions", label: "登录设备", icon: MonitorSmartphone },
  { id: "tokens", label: "访问令牌", icon: KeyRound },
] as const;
type Section = (typeof sections)[number]["id"];
const active = ref<Section>("profile");
const fileInput = ref<HTMLInputElement>();
function selectSection(id: Section) {
  if (id === active.value || busy.value || avatarLoading.value) return;
  current.value = password.value = confirm.value = bindPassword.value = "";
  error.value = notice.value = "";
  active.value = id;
}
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
const avatarPreview = ref(""),
  avatarImage = ref(""),
  avatarLoading = ref(false),
  avatarGeneration = ref(0);
async function chooseAvatar(event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  const generation = ++avatarGeneration.value;
  avatarPreview.value = avatarImage.value = "";
  error.value = notice.value = "";
  if (
    file.size > 2 * 1024 * 1024 ||
    !["image/jpeg", "image/png", "image/webp"].includes(file.type)
  ) {
    error.value = "请选择2MiB以内的JPEG、PNG或WebP图片";
    return;
  }
  avatarLoading.value = true;
  try {
    const url = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result));
      reader.onerror = () => reject(new Error("图片读取失败"));
      reader.readAsDataURL(file);
    });
    const image = new Image();
    image.src = url;
    await image.decode();
    if (
      image.width > 4096 ||
      image.height > 4096 ||
      image.width * image.height > 4000000
    )
      throw new Error("头像不能超过4096像素或400万总像素");
    if (generation !== avatarGeneration.value) return;
    avatarPreview.value = url;
    avatarImage.value = url.slice(url.indexOf(",") + 1);
  } catch (e) {
    if (generation === avatarGeneration.value)
      error.value = e instanceof Error ? e.message : "无法预览该图片";
  } finally {
    if (generation === avatarGeneration.value) avatarLoading.value = false;
  }
}
async function saveAvatar(remove = false) {
  const result = await request<{ avatar_version: string }>(
    "account/avatar",
    "PUT",
    remove ? { remove: true } : { image: avatarImage.value },
  );
  admin.avatarVersion = result.avatar_version;
  avatarPreview.value = avatarImage.value = "";
  notice.value = remove ? "已恢复默认头像" : "头像已保存";
}
const time = (s: string) =>
  new Date(s).toLocaleString("zh-CN", { timeZone: "Asia/Shanghai" });
onMounted(() => run(load));
</script>
<template>
  <main class="panel account-shell">
    <div class="account-main">
      <nav class="account-nav" aria-label="账号设置" v-if="data">
        <button
          v-for="item in sections"
          :key="item.id"
          :aria-pressed="active === item.id"
          :disabled="busy || avatarLoading"
          @click="selectSection(item.id)"
        >
          <component :is="item.icon" :size="17" aria-hidden="true" />{{
            item.label
          }}
        </button>
      </nav>
      <p v-if="!data && busy" role="status">正在加载账号资料…</p>
      <p v-if="error" role="alert">
        {{ error }} <button @click="run(load)">刷新</button>
      </p>
      <p v-if="notice" role="status">{{ notice }}</p>
      <template v-if="data">
        <section
          v-show="active === 'profile'"
          class="profile-card"
          aria-label="个人资料"
        >
          <div class="avatar-editor">
            <button
              class="avatar-preview"
              aria-label="选择新头像"
              :disabled="busy || avatarLoading"
              @click="fileInput?.click()"
            >
              <img
                v-if="avatarPreview || admin.avatarVersion"
                :src="
                  avatarPreview ||
                  '/api/v1/account/avatar?cs_static=avatar&v=' + admin.avatarVersion
                "
                alt="头像预览"
              /><span v-else>{{
                (admin.displayName || admin.name).slice(0, 1).toUpperCase()
              }}</span>
            </button>
            <div class="avatar-controls">
              <div class="identity">
                <h2>{{ admin.displayName || admin.name }}</h2>
                <span>{{
                  admin.isAdmin
                    ? "系统管理员"
                    : admin.canManage
                      ? "资源管理员"
                      : "读者"
                }}</span>
              </div>
              <p>登录账号 · {{ admin.name }}</p>
            </div>
            <input
              hidden
              ref="fileInput"
              type="file"
              accept="image/jpeg,image/png,image/webp"
              aria-label="选择头像图片"
              :disabled="busy || avatarLoading"
              @change="chooseAvatar"
            />
            <div class="avatar-tools">
              <button
                class="avatar-file"
                :disabled="busy || avatarLoading"
                @click="fileInput?.click()"
              >
                <Camera :size="16" />{{
                  admin.avatarVersion ? "更换头像" : "上传头像"
                }}
              </button>
              <small>JPEG、PNG、WebP · 最大 2 MiB · 居中裁剪</small>
            </div>
          </div>
          <div
            v-if="avatarPreview || avatarLoading || admin.avatarVersion"
            class="avatar-options"
          >
            <div class="avatar-actions">
              <button
                v-if="avatarPreview"
                class="primary"
                :disabled="busy || avatarLoading"
                @click="run(() => saveAvatar())"
              >
                保存头像</button
              ><button
                v-if="avatarPreview"
                :disabled="busy"
                @click="
                  avatarPreview = '';
                  avatarImage = '';
                "
              >
                取消选择</button
              ><button
                v-if="admin.avatarVersion"
                :disabled="busy || avatarLoading"
                @click="run(() => saveAvatar(true))"
              >
                恢复默认头像
              </button>
            </div>
            <small v-if="avatarPreview"
              >这是待保存预览，点击保存头像后生效。</small
            ><small v-if="avatarLoading">正在读取图片…</small>
          </div>
          <form class="profile-edit" @submit.prevent="run(profile)">
            <label
              >显示名称<input
                v-model="data.display_name"
                maxlength="80"
                :placeholder="admin.name"
                :disabled="busy"
            /></label>
            <button
              class="primary"
              :disabled="busy || data.display_name === admin.displayName"
            >
              保存资料
            </button>
          </form>
        </section>
        <template v-if="active === 'security'">
          <form
            v-if="data.has_password"
            class="password-edit"
            @submit.prevent="run(change)"
          >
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
            ><button class="primary" :disabled="busy">修改并重新登录</button>
          </form>
          <section class="identity-panel">
            <h2><Link2 :size="18" />单点登录</h2>
            <p v-if="!data.identities.length">
              尚未绑定外部身份。绑定后可使用统一账号登录，保留原有阅读数据。
            </p>
            <label
              v-if="
                data.has_password &&
                (data.oidc_enabled || data.identities.length)
              "
              >验证本地密码<input
                type="password"
                v-model="bindPassword"
                autocomplete="current-password" /></label
            ><button
              v-if="
                data.has_password &&
                data.oidc_enabled &&
                !data.identities.length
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
                class="danger"
                @click="run(() => unlink(i.id))"
              >
                解除绑定
              </button>
            </article>
            <p v-if="!data.has_password">
              此账号使用外部身份登录；如需设置本地密码，请联系系统管理员。
            </p>
          </section>
        </template>
        <section v-if="active === 'sessions'" class="devices">
          <h2>
            登录设备 <small>{{ data.sessions.length }} 个有效会话</small>
          </h2>
          <article v-for="s in data.sessions" :key="s.id">
            <div>
              <strong
                ><Laptop :size="17" />{{
                  s.current ? "当前设备" : "其他设备"
                }}
                ·
                {{ s.auth_method === "oidc" ? "单点登录" : "本地登录" }}</strong
              >
              <small
                >{{ time(s.created_at) }} 登录 ·
                {{ time(s.expires_at) }} 到期（北京时间）</small
              >
              <details v-if="s.user_agent">
                <summary>浏览器信息 <ChevronDown :size="14" /></summary>
                <p>{{ s.user_agent }}</p>
              </details>
            </div>
            <button
              :disabled="busy"
              class="danger"
              @click="run(() => revoke(s.id, s.current))"
            >
              {{ s.current ? "退出当前设备" : "注销此会话" }}
            </button>
          </article>
        </section>
        <KeepAlive><Tokens v-if="active === 'tokens'" /></KeepAlive>
      </template>
    </div>
  </main>
</template>
<style scoped>
.app-content .account-shell {
  max-width: 1080px;
  margin: 0 auto;
  container-type: inline-size;
}
.account-main {
  min-width: 0;
}
.account-nav {
  display: flex;
  gap: 6px;
  padding: 5px;
  border: 1px solid var(--line);
  background: var(--card);
  border-radius: 13px;
}
.account-nav button,
.identity,
.account-main h2,
.devices strong,
.devices summary,
.avatar-file {
  display: flex;
  align-items: center;
  gap: 8px;
}
.account-nav button {
  justify-content: center;
  padding: 10px 18px;
  color: var(--muted);
  font-weight: 600;
  font-size: 14px;
  white-space: nowrap;
}
.account-nav button:hover {
  background: var(--bg);
  color: var(--ink);
}
.account-nav button[aria-pressed="true"] {
  color: var(--brand);
  background: color-mix(in srgb, var(--brand) 12%, var(--card));
}
.account-main > :is(section, form) {
  margin: 14px 0 0;
  padding: clamp(16px, 3cqw, 28px);
}
.account-main h2 {
  margin: 0;
  font-size: 18px;
  font-weight: 650;
  overflow-wrap: anywhere;
}
.account-main small,
.account-main p {
  color: var(--muted);
  font-size: 13px;
  line-height: 1.6;
  font-weight: 400;
  margin: 5px 0 0;
}
.account-main > p[role] {
  background: var(--card);
  border-radius: 8px;
  padding: 10px 14px;
  margin-top: 12px;
  color: var(--brand);
}
.account-main > p[role="alert"] {
  color: light-dark(#b62442, #ff9aa9);
}
.account-main label {
  font-size: 14px;
  min-width: 0;
}
.account-main input {
  margin: 6px 0 0;
}
.avatar-editor {
  display: flex;
  align-items: center;
  gap: 18px;
  flex-wrap: wrap;
}
.avatar-editor input[hidden] {
  display: none;
}
.identity {
  flex-wrap: wrap;
}
.identity span {
  font-size: 12px;
  color: var(--brand);
  padding: 3px 9px;
  border-radius: 20px;
  background: var(--tint);
}
.avatar-controls {
  flex: 1;
  overflow-wrap: anywhere;
}
.avatar-tools {
  display: grid;
  justify-items: end;
  gap: 3px;
}
.avatar-options {
  margin-top: 12px;
}
.account-main .profile-edit {
  display: flex;
  gap: 14px;
  align-items: end;
  flex-wrap: wrap;
  border: 0;
  border-top: 1px solid var(--line);
  border-radius: 0;
  box-shadow: none;
  background: none;
  padding: 20px 0 0;
  margin: 20px 0 0;
}
.profile-edit label {
  flex: 1 1 200px;
  max-width: 480px;
}
.account-main .primary {
  min-height: 44px;
}
.password-edit {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 14px;
}
.password-edit :is(h2, p, button) {
  grid-column: 1/-1;
  justify-self: start;
}
.identity-panel label {
  display: block;
  max-width: 440px;
  margin: 14px 0;
}
.account-main article {
  padding: 16px 0 0;
  margin-top: 16px;
  border-top: 1px solid var(--line);
  overflow-wrap: anywhere;
}
.devices article {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
.devices article > div {
  flex: 1 1 300px;
  min-width: 0;
}
.devices summary {
  cursor: pointer;
  color: var(--brand);
  font-size: 13px;
  margin-top: 6px;
}
.devices details[open] svg {
  transform: rotate(180deg);
}
.account-main article button,
.identity-panel > button {
  border: 1px solid var(--line);
  padding: 8px 14px;
}
@container (max-width: 640px) {
  .account-nav {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 4px;
  }
  .account-nav button {
    padding: 10px 2px;
    gap: 5px;
  }
  .avatar-editor {
    gap: 12px;
  }
  .avatar-tools {
    width: 100%;
    justify-items: start;
  }
  .password-edit {
    grid-template-columns: 1fr;
  }
  .profile-edit label {
    max-width: none;
  }
  .account-main .primary {
    min-height: 46px;
  }
}
.avatar-preview {
  width: 88px;
  height: 88px;
  flex-shrink: 0;
  border-radius: 50%;
  overflow: hidden;
  display: grid;
  place-items: center;
  background: var(--tint);
  color: var(--accent);
  font-size: 32px;
}
.avatar-preview img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.avatar-controls {
  min-width: 0;
}
.avatar-file {
  padding: 8px 14px;
  border: 1px solid var(--line);
  color: var(--brand);
  background: var(--card);
}
.avatar-file:hover {
  background: var(--tint);
}
#app .avatar-editor .avatar-preview {
  border-radius: 50%;
  padding: 0;
  border: 2px solid var(--card);
  box-shadow: 0 0 0 1px var(--line);
}
.avatar-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.avatar-actions button {
  padding: 8px 14px;
  border: 1px solid var(--line);
}
@container (max-width: 420px) {
  .avatar-preview {
    width: 64px;
    height: 64px;
    font-size: 24px;
  }
  .profile-edit button {
    width: 100%;
  }
}
</style>
