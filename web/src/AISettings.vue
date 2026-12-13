<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { Activity, TextSearch, LoaderCircle, Check, X } from "lucide-vue-next";
import { Sparkles, Globe, Server, ClipboardCheck } from "lucide-vue-next";
import { request } from "./store";
import OCRSettings from "./OCRSettings.vue";
type Config = {
  enabled: boolean;
  auto_check: boolean;
  auto_adult: boolean;
  endpoint: string;
  model: string;
  search_url: string;
  revision: number;
  has_key: boolean;
  last_error: string;
};
type Review = {
  id: string;
  series_id: string;
  title: string;
  state: string;
  manual: boolean;
  current_rating: string;
  checked_at: string;
  value: { rating: string; reason: string };
  evidence: { url: string; title: string; content: string }[];
};
const cfg = ref<Config>(),
  saved = ref(""),
  key = ref(""),
  clear = ref(false),
  reviews = ref<Review[]>([]),
  busy = ref(false),
  message = ref(""),
  error = ref(""),
  query = ref(""),
  books = ref<{ id: string; display_title: string; title: string }[]>([]),
  selected = ref<string[]>([]);
const rating: Record<string, string> = {
  adult: "成人",
  general: "非成人",
  unknown: "无法确认",
};
const dirty = computed(
  () => saved.value !== JSON.stringify(cfg.value) || !!key.value || clear.value,
);
const pending = computed(
  () => reviews.value.filter((r) => r.state === "pending").length,
);
async function run(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = message.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = e instanceof Error ? e.message : "操作失败";
  } finally {
    busy.value = false;
  }
}
async function refresh() {
  reviews.value = await request<Review[]>("ai/reviews");
}
async function load() {
  cfg.value = await request<Config>("ai/settings");
  saved.value = JSON.stringify(cfg.value);
  key.value = "";
  clear.value = false;
  await refresh();
}
async function save() {
  await request("ai/settings", "PUT", {
    ...cfg.value,
    key: key.value,
    clear_key: clear.value,
  });
  await load();
  message.value = "设置已保存";
}
const picker = ref<HTMLDialogElement>(), models = ref<string[]>([]), filter = ref("");
const probing = ref(""), probeError = ref(""), probeNote = ref("");
const matches = computed(() => models.value.filter(id => id.toLowerCase().includes(filter.value.trim().toLowerCase())));
watch([() => cfg.value?.endpoint, () => cfg.value?.model, key, clear], () => {
  probeNote.value = probeError.value = "";
  picker.value?.close();
});
async function probe(action: "models" | "model-test") {
  if (!cfg.value) return;
  probing.value = action;
  probeNote.value = probeError.value = "";
  const { endpoint, model, revision } = cfg.value;
  try {
    const result = await request<string[]>(`ai/${action}`, "POST", {
      endpoint, model, revision, key: clear.value ? "" : key.value, clear_key: clear.value,
    });
    if (action === "model-test") probeNote.value = `${model} 已正常响应`;
    else if (!result.length) probeError.value = "当前连接未返回可选模型，可手动填写模型名称。";
    else {
      models.value = result;
      filter.value = "";
      picker.value?.showModal();
    }
  } catch (e) {
    probeError.value = e instanceof Error ? e.message : "请求失败，请检查模型连接";
  } finally {
    probing.value = "";
  }
}
async function test() {
  await request("ai/test", "POST", {});
  message.value = "模型与检索服务均已响应。测试未发送真实作品信息。";
}
async function search() {
  const res = await request<{ items: typeof books.value }>(
    "search?q=" + encodeURIComponent(query.value.trim()),
  );
  books.value = res.items;
  selected.value = [];
  if (!books.value.length) message.value = "未找到本地作品";
}
async function check() {
  let count = 0;
  for (const id of selected.value) {
    try {
      await request("ai/check/" + id, "POST", {});
      count++;
    } catch (e) {
      error.value = e instanceof Error ? e.message : "识别失败";
      break;
    }
  }
  await refresh();
  message.value = `已识别 ${count} / ${selected.value.length} 部，请复核建议`;
}
async function review(r: Review, state: string) {
  await request("ai/reviews/" + r.id, "PUT", { state });
  await refresh();
  message.value =
    state === "accepted" ? "已保存人工确认的分级" : "已忽略该建议";
}
onMounted(() => run(load));
</script>
<template>
  <div class="ai">
    <small>COMICSHELF / AI</small>
    <h1>AI 识别</h1>
    <p>结合联网检索结果判断作品分级。默认由管理员复核建议。</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="message" role="status">{{ message }}</p>
    <form v-if="cfg" @submit.prevent="run(save)">
      <fieldset :disabled="busy">
        <section>
          <div class="row">
            <h2><Sparkles :size="20" />启用 AI 识别</h2>
            <button
              type="button"
              role="switch"
              aria-label="启用 AI 识别"
              :aria-checked="cfg.enabled"
              @click="cfg.enabled = !cfg.enabled"
            ></button>
          </div>
          <p>
            只发送作品名、作者、别名及检索摘要。不会发送漫画正文、文件路径或 PT
            登录信息。
          </p>
          <div class="row">
            <span>自动检查新增的未分级作品</span
            ><button
              type="button"
              role="switch"
              aria-label="自动检查新增作品"
              :aria-checked="cfg.auto_check"
              :disabled="!cfg.enabled"
              @click="cfg.auto_check = !cfg.auto_check"
            ></button>
          </div>
          <p>仅处理开启后新增的作品。已有的人工分级保持不变。</p>
          <div class="row">
            <span>自动将证据明确的未分级作品标为成人</span
            ><button
              type="button"
              role="switch"
              aria-label="自动标为成人"
              :aria-checked="cfg.auto_adult"
              :disabled="!cfg.enabled"
              @click="cfg.auto_adult = !cfg.auto_adult"
            ></button>
          </div>
          <p>
            默认由管理员复核。开启后，手动和定时检查均可自动标记。引用须同时匹配作品名、作者和明确的成人分级，其他结果仍待复核。
          </p>
        </section>
        <div class="columns">
          <section>
            <h2><Server :size="19" />模型服务</h2>
            <label
              >接口地址 · OpenAI 兼容<input
                type="url"
                v-model.trim="cfg.endpoint"
                placeholder="https://api.example.com/v1"
                :required="cfg.enabled" /></label
            >
            <label for="ai-model">模型名称</label>
            <div class="model-box">
              <input id="ai-model" v-model.trim="cfg.model" placeholder="填写或选择模型 ID" :required="cfg.enabled" />
              <div class="model-tools">
                <button type="button" title="测试当前模型（可能产生少量费用）" aria-label="测试当前模型" :disabled="!cfg.endpoint || !cfg.model" @click="run(() => probe('model-test'))">
                  <LoaderCircle v-if="probing === 'model-test'" class="animate-spin" :size="19"/><Activity v-else :size="19"/>
                </button>
                <button type="button" title="获取并选择模型" aria-label="获取并选择模型" :disabled="!cfg.endpoint" @click="run(() => probe('models'))">
                  <LoaderCircle v-if="probing === 'models'" class="animate-spin" :size="19"/><TextSearch v-else :size="19"/>
                </button>
              </div>
            </div>
            <p v-if="probeError" role="alert">{{ probeError }}</p>
            <p v-else-if="probeNote || probing" role="status" class="break-all">{{ probeNote || (probing === 'models' ? '正在获取模型…' : '正在测试模型…') }}</p>
            <label
              >API Key<input
                type="password"
                autocomplete="new-password"
                v-model="key"
                :disabled="clear"
                :placeholder="
                  cfg.has_key ? '已加密保存，留空保留' : '本地免密服务可留空'
                " /></label
            ><label v-if="cfg.has_key" class="tick"
              ><input type="checkbox" v-model="clear" />清除已保存的密钥</label
            >
          </section>
          <section>
            <h2><Globe :size="19" />联网检索</h2>
            <label
              >SearXNG 检索地址<input
                type="url"
                v-model.trim="cfg.search_url"
                placeholder="https://search.example.com/search"
                :required="cfg.enabled"
            /></label>
            <p>
              请使用支持 JSON
              输出的检索接口。模型仅能引用本次检索到的来源，证据不足时显示“无法确认”。
            </p>
            <p>测试会向两项服务发送测试请求，可能产生服务费用。</p>
            <p v-if="cfg.last_error" role="alert">{{ cfg.last_error }}</p>
          </section>
        </div>
        <div class="actions">
          <button class="primary" :disabled="!dirty">保存设置</button
          ><button
            type="button"
            :disabled="dirty || !cfg.enabled"
            @click="run(test)"
          >
            测试连接</button
          ><small>{{
            dirty ? "有未保存的修改" : cfg.enabled ? "识别已开启" : "识别已关闭"
          }}</small>
        </div>
      </fieldset>
    </form>
    <dialog v-if="cfg" ref="picker" class="model-dialog" aria-label="选择模型" @click.self="picker?.close()" @close="models = []">
      <div>
        <div class="row">
          <h2>选择模型 · {{ matches.length }}</h2>
          <button type="button" aria-label="关闭" @click="picker?.close()"><X :size="18"/></button>
        </div>
        <input autofocus type="search" v-model="filter" aria-label="搜索模型" placeholder="搜索模型 ID" @keydown.enter.prevent="matches.length === 1 && (cfg.model = matches[0]!, picker?.close())" />
        <div class="model-list">
          <button v-for="id in matches" :key="id" type="button" :aria-pressed="cfg.model === id" @click="cfg.model = id; picker?.close()">
            <span>{{ id }}</span><Check v-if="cfg.model === id" :size="17" class="shrink-0"/>
          </button>
          <p v-if="!matches.length">没有匹配的模型，请换个关键词。</p>
        </div>
      </div>
    </dialog>
    <OCRSettings />
    <section v-if="cfg?.enabled && !dirty">
      <h2>手动识别</h2>
      <form
        class="actions"
        role="search"
        aria-label="AI 识别作品查找"
        @submit.prevent="run(search)"
      >
        <input
          type="search"
          aria-label="搜索本地作品"
          v-model="query"
          maxlength="200"
          placeholder="搜索本地作品"
          required
        /><button class="primary" :disabled="busy">查找</button>
      </form>
      <label class="tick" v-for="book in books" :key="book.id"
        ><input
          type="checkbox"
          v-model="selected"
          :disabled="busy"
          :value="book.id"
        />{{ book.display_title || book.title }}</label
      ><button
        v-if="books.length"
        :disabled="busy || !selected.length"
        @click="run(check)"
      >
        联网识别所选 {{ selected.length }} 部
      </button>
    </section>
    <section>
      <div class="row">
        <h2><ClipboardCheck :size="19" />复核记录 · {{ pending }} 条待处理</h2>
        <button :disabled="busy" @click="run(refresh)">刷新</button>
      </div>
      <p v-if="!reviews.length">暂无识别记录</p>
      <article v-for="r in reviews" :key="r.id">
        <a :href="'#work/' + r.series_id">{{ r.title }}</a> ·
        {{ rating[r.value.rating] }}
        <small>{{ new Date(r.checked_at).toLocaleString() }}</small>
        <p>{{ r.value.reason }}</p>
        <details v-for="s in r.evidence" :key="s.url">
          <summary>{{ s.title || "查看来源" }}</summary>
          <p>{{ s.content }}</p>
          <a :href="s.url" target="_blank" rel="noreferrer noopener"
            >打开原始来源</a
          >
        </details>
        <div v-if="r.state === 'pending'" class="actions">
          <button
            :disabled="
              busy ||
              r.manual ||
              r.current_rating === 'adult' ||
              r.value.rating === 'unknown'
            "
            @click="run(() => review(r, 'accepted'))"
          >
            确认采纳</button
          ><button :disabled="busy" @click="run(() => review(r, 'rejected'))">
            忽略</button
          ><small v-if="r.manual || r.current_rating === 'adult'"
            >受保护的分级请到作品详情核对</small
          >
        </div>
        <small v-else>{{
          r.state === "auto_adult"
            ? "已自动标为成人"
            : r.state === "accepted"
              ? "已采纳"
              : "已忽略"
        }}</small>
      </article>
    </section>
  </div>
</template>
<style scoped>
.ai {
  max-width: 1050px;
  margin: auto;
  min-width: 0;
}
.ai h1 {
  font-size: 1.7rem;
  font-weight: 700;
  margin: 0.5rem 0;
}
.ai h2,
.actions,
.row,
.tick {
  display: flex;
  align-items: center;
  gap: 0.7rem;
}
.ai h2 {
  font-size: 1.05rem;
  font-weight: 650;
}
.row {
  justify-content: space-between;
}
.ai section {
  background: var(--card);
  padding: 1.3rem;
  border: 1px solid var(--line);
  border-radius: 18px;
  margin: 1rem 0;
}
.ai p,
.ai small {
  color: var(--muted);
  line-height: 1.7;
  margin: 0.65rem 0;
}
.ai fieldset {
  min-width: 0;
  border: 0;
  padding: 0;
}
.ai label:not(.tick) {
  display: grid;
  gap: 0.4rem;
  margin-top: 1rem;
}
.ai input:not([type="checkbox"]) {
  width: 100%;
  min-width: 0;
}
.ai .tick {
  margin: 0.8rem 0;
}
.ai .tick input {
  width: auto;
}
.columns section { min-width: 0; }
.model-box { position: relative; margin-top: .4rem; }
.ai #ai-model { padding-right: calc(2 * var(--action-height) + 8px); min-height: var(--action-height); }
.model-tools { position: absolute; inset: 0 3px 0 auto; display: flex; align-items: center; }
#app .ai .model-tools button {
  width: var(--action-height); min-width: 0; height: calc(var(--action-height) - 4px); min-height: 0;
  background: transparent; color: var(--muted); padding: 0; border: 0; box-shadow: none;
}
#app .ai .model-tools button:enabled:hover, #app .ai .model-list button[aria-pressed="true"] {
  background: var(--action-soft); color: var(--action-accent);
}
.model-dialog { margin: auto; padding: 0; width: min(28rem, 92vw); max-height: 88dvh; background: var(--card); color: inherit; border: 1px solid var(--line); border-radius: 16px; }
.model-dialog::backdrop { background: rgb(12 18 39 / 45%); }
.model-dialog > div { display: grid; gap: .8rem; padding: 1rem; grid-template-columns: minmax(0, 1fr); }
.model-list { display: grid; gap: .35rem; max-height: 50dvh; overflow: auto; overscroll-behavior: contain; }
#app .ai .model-list button { justify-content: space-between; text-align: left; white-space: normal; overflow-wrap: anywhere; height: auto; padding: .55rem .75rem; }
.columns {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 1rem;
}
.columns section {
  margin: 0;
}
.actions {
  margin-top: 1rem;
  flex-wrap: wrap;
}
.actions input {
  flex: 1;
}
.ai article {
  border-top: 1px solid var(--line);
  padding: 1rem 0;
  overflow-wrap: anywhere;
}
.ai button[role="switch"] {
  padding: 3px;
  width: 46px;
  min-width: 46px;
  height: 26px;
  border: 0;
  background: var(--muted);
  border-radius: 20px;
}
.ai button[role="switch"]::before {
  content: "";
  display: block;
  width: 20px;
  height: 20px;
  border-radius: 50%;
  background: white;
  transition: transform 0.15s;
}
.ai button[aria-checked="true"] {
  background: var(--accent);
}
.ai button[aria-checked="true"]::before {
  transform: translateX(20px);
}
.ai [role="alert"] {
  color: #c74745;
}
.ai a,
.ai [role="status"] {
  color: var(--accent);
}
@media (max-width: 720px) {
  .columns {
    grid-template-columns: 1fr;
  }
  .ai section {
    padding: 1rem;
  }
}
</style>
