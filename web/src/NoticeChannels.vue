<script setup lang="ts">
import { computed, ref } from "vue";
import { BellRing } from "lucide-vue-next";
import { request, useAdmin } from "./store";
const admin = useAdmin();
const options = computed(() => [
  ["library.new", "新作品入库"],
  ["library.update", "作品更新"],
  ...(admin.canManage ? [["scan.issue", "扫描异常"]] : []),
  ...(admin.ptEnabled ? [["follow", "追更新资源"], ["pt.download", "下载完成"], ["pt.import", "下载入库结果"]] : []),
]);
const names = {
  wechat: "微信 · Server酱 Turbo",
  telegram: "Telegram Bot",
  wecom: "企业微信应用",
  wecom_bot: "企业微信群机器人",
  bark: "Bark",
  webhook: "通用 Webhook",
};
const fields = {
  wechat: [["key", "SendKey", "SCT 开头的密钥"]],
  telegram: [
    ["key", "Bot Token", "填写机器人令牌"],
    ["chat", "Chat ID", "数字 ID 或 @频道名"],
  ],
  wecom: [
    ["corp", "企业 ID", "CorpID"],
    ["agent", "应用 ID", "数字 AgentId"],
    ["key", "应用密钥", "应用 Secret"],
    ["chat", "接收成员", "单个成员的 UserID"],
  ],
  wecom_bot: [["key", "群机器人 Webhook 或 Key", "粘贴完整地址或 key 参数"]],
  bark: [
    ["key", "设备密钥", "Bark Device Key"],
    ["endpoint", "自建服务器（可选）", "留空使用 https://api.day.app"],
  ],
  webhook: [
    ["endpoint", "Webhook 地址", "公网 HTTPS 地址"],
    ["key", "Bearer 令牌（可选）", "无需填写 Bearer 前缀"],
  ],
} as const;
const hints = {
  wecom:
    "填写自建应用信息，确认接收成员在应用可见范围内，并按需配置服务器可信 IP。不支持群发。",
  wecom_bot:
    "从企业微信群的消息推送设置复制机器人地址。测试和正式消息都会发到该群。",
  bark: "从 Bark App 复制设备密钥。自建服务填写公网 HTTPS 基础地址，系统会追加 /push。",
  webhook:
    "向公网 HTTPS 地址发送 JSON，包含 source、event、title 和 message。收到 2xx 视为成功。",
};
type Channel = keyof typeof names;
type Config = {
  channel: Channel;
  enabled: boolean;
  events: string[];
  last_at?: string;
  last_status?: string;
};
const path = "notices/channels",
  channel = ref<Channel>("wechat"),
  saved = ref<Config[]>([]),
  enabled = ref(false),
  events = ref<string[]>([]),
  credentials = ref<Record<string, string>>({}),
  editing = computed(() =>
    Object.values(credentials.value).some((v) => v.trim()),
  ),
  busy = ref(false),
  loaded = ref(false),
  message = ref(""),
  error = ref("");
const row = computed(() =>
  saved.value.find((x) => x.channel === channel.value),
);
function select(id: Channel) {
  channel.value = id;
  credentials.value = {};
  message.value = error.value = "";
  const row = saved.value.find((x) => x.channel === id);
  enabled.value = !!row?.enabled;
  events.value = row ? [...row.events] : options.value.map((o) => o[0]);
}
async function load() {
  saved.value = await request<Config[]>(path);
  select(channel.value);
  loaded.value = true;
}
async function run(action: "load" | "save" | "test" | "delete") {
  if (busy.value) return;
  const url = path + "/" + channel.value;
  if (
    action === "delete" &&
    !window.confirm("确定解绑此渠道并清除已保存的凭据及待发通知？")
  )
    return;
  busy.value = true;
  error.value = message.value = "";
  try {
    if (action === "save")
      await request(url, "PUT", {
        enabled: enabled.value,
        events: events.value,
        ...Object.fromEntries(
          Object.entries(credentials.value).map(([k, v]) => [k, v.trim()]),
        ),
      });
    if (action === "test") await request(url + "/test", "POST", {});
    if (action === "delete") await request(url, "DELETE");
    await load();
    message.value = {
      load: "",
      save: "通知设置已保存",
      test: "渠道已接受测试，请在接收端核对",
      delete: "已解绑",
    }[action];
  } catch (e) {
    error.value = e instanceof Error ? e.message : "请求未完成";
  } finally {
    busy.value = false;
  }
}
function toggle(e: Event) {
  if ((e.target as HTMLDetailsElement).open) void run("load");
  else credentials.value = {};
}
</script>
<template>
  <details class="channels" @toggle="toggle">
    <summary>
      <BellRing :size="17" /> 消息推送设置 ·
      {{
        loaded
          ? `${saved.filter((x) => x.enabled).length} / ${Object.keys(names).length} 已开启`
          : "微信、Telegram 等 6 个渠道"
      }}
    </summary>
    <p>
      只发送事件摘要，不含漫画名、路径或站点信息。测试会向已保存的接收方发送一条消息。
    </p>
    <div class="action-row">
      <button
        v-for="(label, id) in names"
        :key="id"
        :disabled="busy"
        :aria-pressed="channel === id"
        @click="select(id)"
      >
        {{ label }} ·
        {{ saved.find((x) => x.channel === id)?.enabled ? "已开启" : "未开启" }}
      </button>
    </div>
    <template v-if="loaded" :key="channel">
      <p v-if="channel === 'wechat'">
        在
        <a href="https://sct.ftqq.com/sendkey" target="_blank" rel="noreferrer"
          >Server酱</a
        >
        绑定微信并获取 SCT 开头的 SendKey。推送受第三方服务额度限制。
      </p>
      <p v-else-if="channel === 'telegram'">
        通过 @BotFather 创建机器人，先向机器人发送
        /start。群聊请先添加机器人并授予发言权限。服务器需能连接 Telegram。
      </p>
      <p v-else>{{ hints[channel] }}</p>
      <p v-if="row">
        凭据已保存。全部留空可沿用原配置，修改时请重新填写全部必填项。
      </p>
      <div class="fields">
        <label v-for="[field, label, hint] in fields[channel]" :key="field"
          >{{ label
          }}<input
            v-model="credentials[field]"
            :type="
              field === 'key' || field === 'endpoint' ? 'password' : 'text'
            "
            autocomplete="new-password"
            :disabled="busy"
            :placeholder="hint"
        /></label>
      </div>
      <div class="action-row">
        <label class="choice"
          ><input
            type="checkbox"
            v-model="enabled"
            :disabled="busy"
          />启用推送</label
        ><label v-for="[value, label] in options" :key="value" class="choice"
          ><input
            v-model="events"
            type="checkbox"
            :value="value"
            :disabled="busy"
          />{{ label }}</label
        >
      </div>
      <p v-if="row?.last_at">
        最近一次 · {{ new Date(row.last_at).toLocaleString() }} ·
        {{ row.last_status }}
      </p>
      <div class="action-row">
        <button
          class="primary"
          :disabled="busy || !events.length"
          @click="run('save')"
        >
          保存设置</button
        ><button :disabled="busy || !row || editing" @click="run('test')">
          发送测试</button
        ><button :disabled="busy" @click="run('load')">刷新状态</button
        ><button
          class="danger"
          v-if="row"
          :disabled="busy"
          @click="run('delete')"
        >
          解绑
        </button>
      </div>
    </template>
    <p v-if="error" role="alert">
      {{ error }} <button v-if="!loaded" @click="run('load')">重试</button>
    </p>
    <p v-if="message" role="status">{{ message }}</p>
  </details>
</template>
<style scoped>
.channels {
  border: 1px solid var(--line);
  border-radius: 12px;
  padding: 14px;
  margin-block: 16px;
  overflow-wrap: anywhere;
}
.channels summary {
  cursor: pointer;
  color: var(--action-accent);
  font-weight: 600;
}
.channels svg {
  display: inline;
  vertical-align: middle;
}
.channels p,
.channels .action-row,
.fields {
  margin-top: 14px;
}
.channels p {
  color: var(--muted);
  font-size: 14px;
}
.channels a {
  text-decoration: underline;
  color: var(--action-accent);
}
.fields {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 260px), 1fr));
  gap: 12px;
}
.fields label {
  min-width: 0;
}
.channels .choice {
  display: inline-flex;
  gap: 7px;
  align-items: center;
  font-size: 14px;
  min-height: 40px;
  margin: 0;
}
.channels .choice input {
  width: 17px;
  height: 17px;
  min-height: 0;
  margin: 0;
  accent-color: var(--action-fill);
}
</style>
