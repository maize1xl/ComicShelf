<script setup lang="ts">
import { onMounted, ref } from "vue";
import { request } from "./store";
type Diagnostics = {
  version: string;
  schema_version: number;
  uptime_seconds: number;
  platform: string;
  go_version: string;
  heap_bytes: number;
  goroutines: number;
  database: {
    ready: boolean;
    connections: number;
    busy: number;
    maximum: number;
  };
  media: {
    available: boolean;
    node?: string;
    sharp?: string;
    libvips?: string;
    pdfjs?: string;
  };
};
const data = ref<Diagnostics>(),
  busy = ref(false),
  error = ref("");
async function load() {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    data.value = await request<Diagnostics>("operations");
  } catch (e) {
    error.value = e instanceof Error ? e.message : "诊断暂不可用";
  } finally {
    busy.value = false;
  }
}
onMounted(load);
</script>
<template>
  <section class="operations-diagnostics">
    <h2>运行诊断</h2>
    <p>检查当前服务、数据库和图片处理环境。以下信息只对系统管理员可见。</p>
    <button :disabled="busy" @click="load">
      {{ busy ? "检查中…" : "刷新运行诊断" }}
    </button>
    <p v-if="error" role="alert">{{ error }}</p>
    <div v-if="data" class="diagnostic-grid">
      <article>
        <h3>服务</h3>
        <p>ComicShelf {{ data.version }}</p>
        <p>{{ data.platform }} · {{ data.go_version }}</p>
        <p>运行 {{ Math.floor(data.uptime_seconds / 60) }} 分钟</p>
        <p>
          Go 堆内存 {{ (data.heap_bytes / 1048576).toFixed(1) }} MiB ·
          {{ data.goroutines }} 个协程
        </p>
        <small>堆内存不包含图片处理子进程。</small>
      </article>
      <article>
        <h3>数据库</h3>
        <p>{{ data.database.ready ? "连接正常" : "连接异常" }}</p>
        <p>迁移版本 {{ data.schema_version }}</p>
        <p>
          {{ data.database.connections }} 个连接，其中
          {{ data.database.busy }} 个使用中，上限 {{ data.database.maximum }}
        </p>
      </article>
      <article>
        <h3>媒体引擎</h3>
        <p>
          {{
            data.media.available
              ? "图片处理检查通过"
              : "媒体引擎不可用，请检查部署依赖"
          }}
        </p>
        <template v-if="data.media.available"
          ><p>Node {{ data.media.node }}</p>
          <p>Sharp {{ data.media.sharp }} · libvips {{ data.media.libvips }}</p>
          <p>PDF.js {{ data.media.pdfjs }}</p></template
        >
      </article>
    </div>
    <article class="backup-guide">
      <h3>备份与恢复</h3>
      <p>
        使用随版本提供的 comicshelf-ops
        工具制作加密数据库备份。备份包含账号、配置、阅读进度、作品资料和PT凭据，不包含漫画源文件；图片缓存可重新生成。
      </p>
      <p>
        备份密钥需要独立妥善保管，丢失后无法恢复。校验备份文件通过不代表恢复演练通过。
      </p>
      <p>
        恢复仅允许写入单独的空数据库。完成后先核对数据、资源库路径、计划扫描与PT设置，再切换应用连接。页面不提供覆盖现有数据库的操作。
      </p>
      <p>
        健康检查：<code>/live</code> 检查进程，<code>/health</code>
        检查数据库就绪状态。
      </p>
    </article>
  </section>
</template>
<style scoped>
.operations-diagnostics {
  min-width: 0;
}
.diagnostic-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 210px), 1fr));
  gap: 16px;
  margin: 20px 0;
}
article {
  border: 1px solid var(--line);
  border-radius: 16px;
  padding: 18px;
  overflow-wrap: anywhere;
}
h3 {
  font-size: 16px;
  font-weight: 700;
  margin-bottom: 10px;
}
p {
  margin: 10px 0;
}
small {
  opacity: 0.75;
}
</style>
