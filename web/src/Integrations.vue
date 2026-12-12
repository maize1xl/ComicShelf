<script setup lang="ts">
import { onMounted, ref } from "vue";
import { request, useAdmin } from "./store";
const admin = useAdmin(),
  data = ref<{
    api_enabled: boolean;
    mcp_enabled: boolean;
    write_enabled: boolean;
    revision: number;
  }>(),
  busy = ref(false),
  error = ref(""),
  notice = ref("");
const mcpURL = location.origin + "/mcp",
  specURL = location.origin + "/api/v1/openapi.json",
  opdsURL = location.origin + "/api/v1/opds";
const example = JSON.stringify(
  {
    mcpServers: {
      ComicShelf: {
        url: mcpURL,
        headers: { Authorization: "Bearer YOUR_ACCESS_TOKEN" },
      },
    },
  },
  null,
  2,
);
async function load() {
  data.value = await request("integrations");
}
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
async function save() {
  await request("integrations", "PUT", data.value);
  await load();
  notice.value = "开放接口设置已保存，后续请求立即使用新规则";
}
onMounted(() => run(load));
</script>
<template>
  <div class="integration-panel">
    <small class="chapter">COMICSHELF / CONNECT</small>
    <h1>MCP 与开放接口</h1>
    <p>
      所有模块默认关闭。启用后，客户端仍需使用带有操作范围和资源库限制的个人访问令牌。
    </p>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <form v-if="data" @submit.prevent="run(save)">
      <label
        ><input type="checkbox" v-model="data.api_enabled" />启用开放API</label
      >
      <p>允许Bearer令牌访问受限业务接口，浏览器正常使用不受此开关影响。</p>
      <label
        ><input type="checkbox" v-model="data.mcp_enabled" />启用MCP服务</label
      >
      <p>
        Streamable
        HTTP，无状态连接。工具、资源和提示均遵循当前用户权限；每次请求重新校验。
      </p>
      <label
        ><input
          type="checkbox"
          v-model="data.write_enabled"
        />允许外部写入</label
      >
      <p>
        开启后，持有相应写入范围的令牌才可修改本人数据或操作扫描任务。MCP写入工具先预览、确认后执行，不提供批量修改。
      </p>
      <div class="integration-actions">
        <button type="button" :disabled="busy" @click="run(load)">
          重新加载</button
        ><button class="primary" :disabled="busy">保存开放设置</button>
      </div>
    </form>
    <section>
      <h2>连接方式</h2>
      <p>
        先在“我的账号 →
        访问令牌”创建令牌，再在客户端配置Authorization请求头。令牌不要放在URL参数中。
      </p>
      <button @click="admin.page = 'account'">管理我的令牌</button
      ><label
        >MCP地址<input :value="mcpURL" readonly aria-label="MCP地址"
      /></label>
      <p>
        本机可使用HTTP；远程连接需HTTPS。反向代理应在本机终止TLS并转发到回环地址，上游Host设为127.0.0.1:8080或localhost:8080，以符合本机Host保护。Cookie不能用于MCP认证。
      </p>
      <details>
        <summary>客户端配置示例</summary>
        <pre>{{ example }}</pre>
        <p>
          将YOUR_ACCESS_TOKEN替换为刚创建的令牌；不同客户端的配置格式可能不同。
        </p>
      </details>
      <p>
        <a :href="specURL" target="_blank" rel="noopener"
          >查看OpenAPI 3.1接口说明</a
        >
      </p>
      <p>
        REST写入使用JSON请求体，并设置X-ComicShelf: 1；MCP调用不需要该请求头。
      </p>
    </section>
    <section>
      <h2>OPDS漫画目录</h2>
      <label
        >OPDS地址<input :value="opdsURL" readonly aria-label="OPDS地址"
      /></label>
      <p>
        开启开放API后可连接OPDS
        1.2客户端，支持搜索、分页和封面。用户名可填ComicShelf，密码填写个人访问令牌；也支持Bearer认证。
      </p>
      <p>
        令牌需勾选“浏览与搜索作品”；需要下载时再单独勾选“OPDS下载原文件”。目录只展示令牌授权库中的可用压缩包、PDF和EPUB。图片文件夹不会重新打包。
      </p>
      <p>
        远程连接需HTTPS。客户端必须支持所选文件格式，下载后的阅读进度暂不回传。
      </p>
    </section>
    <section>
      <h2>可用能力</h2>
      <p>
        按令牌范围发现可用工具：资源库、双语搜索、作品与卷册、阅读清单、漫画页、个人记录、任务查询。单条收藏和扫描操作需要外部写入开关与对应授权。
      </p>
      <p>
        Resources提供授权库清单和作品元数据；Prompts提供只读整理建议。账号管理、服务器目录和系统配置不向令牌开放。原文件下载仅在OPDS接口单独授权，不向MCP工具开放。
      </p>
      <p>
        关闭模块或撤销令牌后，后续请求立即拒绝。已经提交的收藏或已入队的扫描不会自动撤销。
      </p>
    </section>
  </div>
</template>
<style scoped>
.integration-panel {
  min-width: 0;
}
.integration-panel label {
  margin: 18px 0 8px;
}
.integration-panel form label {
  display: flex;
  gap: 10px;
  align-items: center;
}
.integration-panel form input {
  width: auto;
}
.integration-panel button {
  border: 1px solid var(--line);
  border-radius: 10px;
  padding: 10px 14px;
  background: var(--card);
  color: var(--ink);
}
.integration-actions {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
  margin-top: 20px;
}
.integration-panel pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  background: var(--bg);
  color: var(--ink);
  padding: 16px;
  border-radius: 10px;
  font-size: 0.8rem;
}
.integration-panel h2 {
  font-size: 1.2rem;
  font-weight: 700;
}
.integration-panel a {
  color: var(--accent);
  text-decoration: underline;
}
.integration-panel summary {
  cursor: pointer;
  margin-top: 16px;
}
</style>
