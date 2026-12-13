<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { request } from "./store";
import { BellRing, Pause, Play } from "lucide-vue-next";
type Edition = {
  edition_id: string;
  edition: string;
  publisher: string;
  language: string;
};
type Match = {
  id: string;
  title: string;
  language: string;
  requested: boolean;
  fills?: string;
  source?: string;
  site?: boolean;
  kind: string;
  number: string;
};
type Follow = Edition & {
  series_id: string;
  title: string;
  enabled: boolean;
  matches: Match[];
  gaps: string[];
};
const props = defineProps<{ seriesId?: string; volumes?: Edition[] }>();
const emit = defineEmits<{ open: [id: string] }>();
const rows = ref<Follow[]>([]),
  selected = ref(""),
  active = ref(false),
  busy = ref(false),
  error = ref(""),
  ready = ref(false),
  feeds = ref(false),
  preview = ref(""),
  removing = ref("");
const editions = computed(() =>
  Array.from(new Map(props.volumes?.map((v) => [v.edition_id, v])).values()),
);
const languages: Record<string, string> = {
  "zh-Hans": "简体中文",
  "zh-Hant": "繁体中文",
  ja: "日文",
  multi: "多语言",
  unknown: "语言待确认",
  other: "其他语言",
};
function label(v: Edition) {
  return [
    v.edition || "默认版本",
    v.publisher,
    languages[v.language] || v.language || "语言待确认",
  ]
    .filter(Boolean)
    .join(" · ");
}
const path = "personal/follows";
const live = ref(false),
  results = ref<Record<string, Match[]>>({}),
  failedSites = ref<Record<string, number>>({});
async function gaps(f: Follow, online = false) {
  failedSites.value[f.series_id] = 0;
  if (online) {
    const r = await request<{ sources: { status: string }[] }>(
      "search/pt?q=" + encodeURIComponent(f.title),
    );
    failedSites.value[f.series_id] = r.sources.filter(
      (x) => x.status !== "ok",
    ).length;
  }
  results.value[f.series_id] = await request<Match[]>(
    path + "/" + f.series_id + "/gaps",
  );
}
async function load() {
  results.value = {};
  const caps = await request<{
    pt_enabled: boolean;
    follow_feeds: boolean;
    live_search: boolean;
  }>("search/capabilities");
  active.value = caps.pt_enabled;
  feeds.value = caps.follow_feeds;
  live.value = caps.live_search;
  rows.value = active.value
    ? await request<Follow[]>(
        path + (props.seriesId ? "?series=" + props.seriesId : ""),
      )
    : [];
  selected.value =
    rows.value[0]?.edition_id || editions.value[0]?.edition_id || "";
  ready.value = true;
}
async function run(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  preview.value = "";
  removing.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = e instanceof Error ? e.message : "追更操作失败";
  } finally {
    busy.value = false;
  }
}
async function save(id: string, edition_id: string, enabled: boolean) {
  await request(path + "/" + id, "PUT", { edition_id, enabled });
  await load();
}
async function cancel(id: string) {
  await request(path + "/" + id, "DELETE");
  await load();
}
async function download(f: Follow, m: Match, confirm: boolean) {
  await request(`pt/items/${m.id}/download`, "POST", {
    confirm,
    follow: f.series_id,
    gap: !!m.fills,
    expected_title: m.title,
  });
  if (confirm) await load();
  else preview.value = f.series_id + m.id;
}
onMounted(() => run(load));
</script>
<template>
  <div v-if="active || error" class="follow-panel">
    <p v-if="error" role="alert">
      {{ error }} <button :disabled="busy" @click="run(load)">重试</button>
    </p>
    <template v-if="ready && active">
      <div v-if="seriesId && !rows.length" class="action-row">
        <select
          v-if="editions.length > 1"
          v-model="selected"
          aria-label="追更版本"
        >
          <option
            v-for="(v, i) in editions"
            :key="v.edition_id"
            :value="v.edition_id"
          >
            {{ i + 1 }} · {{ label(v) }}
          </option>
        </select>
        <button
          class="primary"
          :disabled="busy || !selected"
          @click="run(() => save(seriesId!, selected, true))"
        >
          <BellRing :size="16" />开启追更
        </button>
        <small>自动匹配新卷、缺卷、话和特别篇，下载需确认。</small>
      </div>
      <p v-if="!feeds">暂无启用的 PT 订阅，启用后开始匹配。</p>
      <p v-if="!seriesId && !rows.length">
        还没有追更作品。打开书架中的作品详情，点击「开启追更」。
      </p>
      <div v-for="f in rows" :key="f.series_id" class="follow-card">
        <div class="action-row">
          <button v-if="!seriesId" @click="emit('open', f.series_id)">
            {{ f.title }}</button><strong>{{
            f.enabled ? "追更中" : "已暂停"
          }}</strong
          ><small>{{ label(f) }}</small>
          <button
            :disabled="busy"
            @click="run(() => save(f.series_id, f.edition_id, !f.enabled))"
          >
            <component :is="f.enabled ? Pause : Play" :size="15" />{{
              f.enabled ? "暂停" : "恢复追更"
            }}
          </button>
          <button
            class="danger"
            :disabled="busy"
            @click="
              removing = f.series_id;
              preview = '';
            "
          >
            取消追更
          </button>
        </div>
        <div v-if="removing === f.series_id" class="action-row">
          <span>清除本作的追更候选？已有下载和漫画保留。</span
          ><button
            class="danger"
            :disabled="busy"
            @click="run(() => cancel(f.series_id))"
          >
            确认取消</button
          ><button @click="removing = ''">保留追更</button>
        </div>
        <div v-if="f.gaps?.length" class="gap-box">
          <strong>待补齐 · {{ f.gaps.join("、") }}</strong>
          <div v-if="f.enabled" class="action-row">
            <button :disabled="busy" @click="run(() => gaps(f))">
              查找已有候选
            </button>
            <button
              v-if="live"
              :disabled="busy"
              @click="run(() => gaps(f, true))"
            >
              实时搜索补缺
            </button>
            <small v-if="live"
              >实时搜索会将作品名发送至已启用的搜索站点。</small
            >
          </div>
          <template v-if="results[f.series_id]">
            <small v-if="failedSites[f.series_id]"
              >{{ failedSites[f.series_id] }} 个站点暂时不可用</small
            >
            <p v-if="!results[f.series_id]?.length">
              暂无可用补缺资源，已申请的卷册会自动排除。
            </p>
            <div class="match" v-for="m in results[f.series_id]" :key="m.id">
              <div>
                {{ m.title
                }}<small
                  >{{ m.site ? "站点搜索记录" : "订阅历史" }} · {{ m.source }} ·
                  {{ languages[m.language] }} · 可补第 {{ m.fills }}
                  {{ m.kind }}</small
                >
              </div>
              <div v-if="preview === f.series_id + m.id" class="action-row">
                <button
                  class="primary"
                  :disabled="busy"
                  @click="run(() => download(f, m, true))"
                >
                  确认下载完整资源</button
                ><button @click="preview = ''">返回</button>
              </div>
              <button
                v-else
                :disabled="busy"
                @click="run(() => download(f, m, false))"
              >
                申请补缺
              </button>
            </div>
          </template>
        </div>
        <details v-if="f.matches.length">
          <summary>
            最近匹配 {{ f.matches.length }} 条 · 请核对作品、版本与语言
          </summary>
          <div v-for="m in f.matches" :key="m.id" class="match">
            <div>
              {{ m.title
              }}<small
                >{{ languages[m.language] }} ·
                {{
                  m.kind === "特别篇" ? m.number : `第 ${m.number} ${m.kind}`
                }}</small
              >
            </div>
            <span v-if="m.requested">已申请</span>
            <div v-else-if="preview === f.series_id + m.id" class="action-row">
              <button
                class="primary"
                :disabled="busy"
                @click="run(() => download(f, m, true))"
              >
                确认下载</button
              ><button @click="preview = ''">返回</button>
            </div>
            <button
              v-else-if="f.enabled"
              :disabled="busy"
              @click="run(() => download(f, m, false))"
            >
              申请下载
            </button>
          </div>
        </details>
        <small v-else>{{
          f.enabled
            ? "等待订阅刷新，暂未发现新资源。"
            : "恢复后只匹配新发现的资源。"
        }}</small>
      </div></template
    >
  </div>
</template>
<style scoped>
.follow-panel,
.follow-card {
  display: grid;
  gap: 12px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.follow-panel {
  margin: 14px 0;
}
.follow-card {
  padding: 14px;
  border: 1px solid var(--line);
  border-radius: 12px;
  background: var(--card);
}
.follow-panel small,
.follow-panel p {
  color: var(--muted);
}
.follow-panel select {
  max-width: 100%;
  min-width: 0;
  width: auto;
  margin: 0;
}
.follow-card strong,
summary {
  color: var(--action-accent);
}
summary {
  cursor: pointer;
  padding: 6px 0;
  font-size: 14px;
}
.match {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  border-top: 1px solid var(--line);
  padding: 12px 0;
}
.match > div:first-child {
  flex: 1 1 200px;
  min-width: 0;
}
.match small {
  display: block;
  margin-top: 5px;
}
</style>
