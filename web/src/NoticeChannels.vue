<script setup lang="ts">
import { computed, ref } from "vue";
import { BellRing } from "lucide-vue-next";
import { request } from "./store";
const options = [
  ["follow", "追更新资源"],
  ["pt.download", "下载完成"],
  ["pt.import", "入库成功或异常"],
];
const names = { wechat: "微信 · Server酱 Turbo", telegram: "Telegram Bot" };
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
  key = ref(""),
  chat = ref(""),
  busy = ref(false),
  loaded = ref(false),
  message = ref(""),
  error = ref("");
const row = computed(() =>
  saved.value.find((x) => x.channel === channel.value),
);
function select(id: Channel) {
  channel.value = id;
  key.value = chat.value = message.value = error.value = "";
  const row = saved.value.find((x) => x.channel === id);
  enabled.value = !!row?.enabled;
  events.value = row ? [...row.events] : options.map((o) => o[0]);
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
        key: key.value.trim(),
        chat: chat.value.trim(),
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
  else key.value = chat.value = "";
}
</script>
<template>
  <details class="channels" @toggle="toggle">
    <summary><BellRing :size="17" /> 消息推送设置 · 微信 / Telegram</summary>
    <p>
      只发送事件摘要，不含漫画名、路径或站点信息。PT
      关闭时暂停事件推送。测试会向已保存的接收方发送一条消息。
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
      <p v-else>
        通过 @BotFather 创建机器人，先向机器人发送
        /start。群聊请先添加机器人并授予发言权限。服务器需能连接 Telegram。
      </p>
      <div class="fields">
        <label
          >{{ channel === "wechat" ? "SendKey" : "Bot Token"
          }}<input
            v-model="key"
            type="password"
            autocomplete="new-password"
            :disabled="busy"
            :placeholder="row ? '已保存，留空保持原配置' : '填写渠道密钥'"
        /></label>
        <label v-if="channel === 'telegram'"
          >Chat ID<input
            v-model="chat"
            :disabled="busy"
            autocomplete="off"
            :placeholder="
              row ? '更换时请同时填写 Bot Token' : '数字 ID 或 @频道名'
            "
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
        ><button
          :disabled="busy || !row || !!key || !!chat"
          @click="run('test')"
        >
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
