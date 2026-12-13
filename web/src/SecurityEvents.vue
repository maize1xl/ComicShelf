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
const kind = ref(""),
  before = ref(0),
  busy = ref(false);
const actions: Record<string, string> = {
  "integration.configure": "修改开放模块设置",
  "token.create": "创建访问令牌",
  "token.revoke": "撤销访问令牌",
  "pt.configure": "修改PT设置",
  "pt.feed": "修改PT订阅",
  "pt.refresh": "读取PT订阅",
  "pt.test": "测试下载器",
  "pt.download": "确认PT下载",
  "pt.sync": "同步PT下载",
  "pt.ignore": "停止PT本地跟踪",
  "token.write": "令牌执行写入",
  "task.enqueue": "创建扫描任务",
  "task.start": "开始扫描任务",
  "task.cancel": "请求取消任务",
  "task.cancelled": "任务已取消",
  "task.failed": "任务失败",
  "task.succeeded": "任务完成",
  "task.recover": "恢复中断任务",
  "schedule.update": "修改计划扫描",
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
  if (busy.value) return;
  busy.value = true;
  try {
    entries.value = await request(
      `security/events?kind=${kind.value}&before=${before.value}`,
    );
    error.value = "";
  } catch (e) {
    error.value = e instanceof Error ? e.message : "加载失败";
  } finally {
    busy.value = false;
  }
}
onMounted(load);
</script>
<template>
  <div>
    <h1>安全审计</h1>
    <p>
      账号、授权、认证及扫描任务审计，每批100条。记录不包含密码、令牌或客户端密钥。
    </p>
    <label
      >审计类型<select
        aria-label="审计类型"
        v-model="kind"
        :disabled="busy"
        @change="
          before = 0;
          load();
        "
      >
        <option value="">全部记录</option>
        <option value="accounts">账号与认证</option>
        <option value="tasks">任务与计划</option>
      </select></label
    >
    <div class="action-row my-4">
      <button
        :disabled="busy"
        @click="
          before = 0;
          load();
        "
      >
        刷新最新记录
      </button>
      <button
        :disabled="busy || entries.length < 100"
        @click="
          before = entries[entries.length - 1]!.id;
          load();
        "
      >
        更早记录
      </button>
    </div>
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
