<script setup lang="ts">
import { Pencil, UserPlus } from "lucide-vue-next";
import { onMounted, ref } from "vue";
import { request, useAdmin, ApiError } from "./store";
type User = {
  id: string;
  username: string;
  display_name: string;
  role: string;
  enabled: boolean;
  revision: number;
  roots: string[];
  has_password: boolean;
  identities: number;
};
const users = ref<User[]>([]),
  roots = ref<{ id: string; name: string; path: string }[]>([]),
  busy = ref(false),
  error = ref(""),
  notice = ref(""),
  editing = ref(false);
const draft = ref({
  id: "",
  username: "",
  display_name: "",
  password: "",
  role: "reader",
  enabled: true,
  revision: 0,
  roots: [] as string[],
});
const roles: Record<string, string> = {
  admin: "系统管理员",
  librarian: "资源管理员",
  reader: "普通读者",
};
async function run(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  notice.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = e instanceof Error ? e.message : "操作失败";
    if (e instanceof ApiError && e.status === 401) {
      useAdmin().$reset();
      useAdmin().page = "login";
    }
  } finally {
    busy.value = false;
  }
}
async function load() {
  [users.value, roots.value] = await Promise.all([
    request<User[]>("users"),
    request<typeof roots.value>("libraries"),
  ]);
}
function edit(u?: User) {
  draft.value = u
    ? { ...u, roots: [...u.roots], password: "" }
    : {
        id: "",
        username: "",
        display_name: "",
        password: "",
        role: "reader",
        enabled: true,
        revision: 0,
        roots: [],
      };
  editing.value = true;
}
async function save() {
  if (draft.value.id)
    await request("users/" + draft.value.id, "PUT", draft.value);
  else await request("users", "POST", draft.value);
  editing.value = false;
  notice.value = "用户设置已保存；更新账号的已有会话已注销";
  if (draft.value.id === useAdmin().id) {
    await useAdmin().load();
    return;
  }
  await load();
}
onMounted(() => run(load));
</script>
<template>
  <div>
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h1>用户与资源库授权</h1>
      <button class="primary" :disabled="busy" @click="edit()">
        <UserPlus :size="16" aria-hidden="true" />创建用户
      </button>
    </div>
    <p>
      管理员可访问全部资源库；其他角色仅能访问勾选的库。修改账号会注销该账号的所有会话。
    </p>
    <p role="alert" v-if="error">
      {{ error }} <button @click="run(load)">刷新</button>
    </p>
    <p role="status">{{ notice }}</p>
    <form v-if="editing" @submit.prevent="run(save)">
      <h2>{{ draft.id ? "编辑用户" : "创建用户" }}</h2>
      <label
        >账号<input
          v-model="draft.username"
          :disabled="!!draft.id"
          maxlength="48"
          required /></label
      ><label
        >显示名称<input v-model="draft.display_name" maxlength="80" /></label
      ><label
        >{{ draft.id ? "重置密码（留空保留）" : "初始密码"
        }}<input
          v-model="draft.password"
          type="password"
          autocomplete="new-password"
          :required="!draft.id"
          minlength="6"
          maxlength="72" /></label
      ><label
        >角色<select aria-label="用户角色" v-model="draft.role">
          <option v-for="(label, id) in roles" :key="id" :value="id">
            {{ label }}
          </option>
        </select></label
      ><label class="user-check"
        ><input type="checkbox" v-model="draft.enabled" />启用账号</label
      >
      <fieldset v-if="draft.role !== 'admin'">
        <legend>可访问资源库</legend>
        <label v-for="r in roots" :key="r.id" class="user-check"
          ><input type="checkbox" :value="r.id" v-model="draft.roots" />{{
            r.name
          }}
          <small>{{ r.path }}</small></label
        >
        <p v-if="!roots.length">尚未添加资源库，新账号暂时看不到漫画。</p>
      </fieldset>
      <div class="action-row mt-4">
        <button class="primary" :disabled="busy">保存用户</button
        ><button type="button" @click="editing = false">取消</button>
      </div>
    </form>
    <div class="user-list">
      <article v-for="u in users" :key="u.id">
        <div>
          <strong>{{ u.display_name || u.username }}</strong>
          <p>
            {{ u.username }} · {{ roles[u.role] }} ·
            {{ u.enabled ? "已启用" : "已停用" }}
          </p>
          <small
            >{{
              u.role === "admin"
                ? "全部资源库"
                : u.roots.length + "个授权资源库"
            }}
            · {{ u.has_password ? "本地密码可用" : "仅外部身份" }} ·
            {{ u.identities }}个外部身份</small
          >
        </div>
        <button :disabled="busy" @click="edit(u)">
          <Pencil :size="16" aria-hidden="true" />编辑
        </button>
      </article>
    </div>
  </div>
</template>
<style scoped>
label {
  margin-top: 12px;
}
.user-check {
  display: flex;
  gap: 10px;
  align-items: center;
  flex-wrap: wrap;
}
.user-check input {
  width: auto;
}
.user-check small {
  overflow-wrap: anywhere;
}
.user-list article {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
  border-bottom: 1px solid var(--line);
  padding: 20px 0;
}
.user-list article > div {
  min-width: 0;
  overflow-wrap: anywhere;
}
form {
  margin-bottom: 24px;
}
fieldset {
  margin-top: 16px;
}
</style>
