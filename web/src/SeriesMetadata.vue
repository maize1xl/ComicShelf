<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { request, useAdmin } from "./store";
const props = defineProps<{
  seriesId: string;
  volumes: { edition_id: string; edition: string }[];
}>();
const admin = useAdmin();
type Metadata = {
  genres: string[];
  styles: string[];
  work_type: string;
  rating: string;
  revision: number;
  manual_confirmed: boolean;
};
type Edition = {
  id: string;
  language: string;
  revision: number;
  manual_confirmed: boolean;
};
const metadata = ref<Metadata>(),
  editions = ref<Edition[]>([]),
  genres = ref(""),
  styles = ref(""),
  busy = ref(false),
  error = ref(""),
  notice = ref("");
const languages = [
  { value: "unknown", label: "未确认" },
  { value: "zh-Hans", label: "简体中文" },
  { value: "zh-Hant", label: "繁体中文" },
  { value: "ja", label: "日语" },
  { value: "multi", label: "多语言" },
  { value: "other", label: "其他语言" },
];
const editionNames = computed(
  () =>
    new Map(props.volumes.map((v) => [v.edition_id, v.edition || "默认版本"])),
);
type Suggestion = {
  rule_id: string;
  rule_name: string;
  dimension: string;
  label: string;
  reason: string;
  keywords: string[];
};
const suggestions = ref<Suggestion[]>([]);
async function suggest() {
  const v = await request<{ suggestions: Suggestion[] }>(
    `shelf/${props.seriesId}/classification-suggestions`,
    "POST",
    {},
  );
  suggestions.value = v.suggestions;
  notice.value = v.suggestions.length
    ? "建议尚未应用，可逐项填入后保存"
    : "没有匹配规则，分类保持不变";
}
function accept(s: Suggestion) {
  if (!metadata.value) return;
  if (s.dimension === "genre")
    genres.value = [...new Set([...split(genres.value), s.label])].join("、");
  if (s.dimension === "style")
    styles.value = [...new Set([...split(styles.value), s.label])].join("、");
  if (s.dimension === "work_type") metadata.value.work_type = s.label;
  if (s.dimension === "rating" && admin.isAdmin)
    metadata.value.rating = s.label;
  notice.value = "已填入表单，请核对后点击保存分类";
}
const split = (s: string) =>
  s
    .split(/[,，、\n]/)
    .map((v) => v.trim())
    .filter(Boolean);
async function load() {
  [metadata.value, editions.value] = await Promise.all([
    request<Metadata>(`shelf/${props.seriesId}/metadata`),
    request<Edition[]>(`shelf/${props.seriesId}/editions/metadata`),
  ]);
  genres.value = metadata.value.genres.join("、");
  styles.value = metadata.value.styles.join("、");
}
async function run(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = notice.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = e instanceof Error ? e.message : "保存失败";
  } finally {
    busy.value = false;
  }
}
async function save() {
  if (!metadata.value) return;
  await request(`shelf/${props.seriesId}/metadata`, "PUT", {
    ...metadata.value,
    genres: split(genres.value),
    styles: split(styles.value),
  });
  metadata.value.revision++;
  metadata.value.manual_confirmed = true;
  notice.value = "分类已人工确认";
}
async function saveLanguage(edition: Edition) {
  await request(
    `shelf/${props.seriesId}/editions/${edition.id}/metadata`,
    "PUT",
    { language: edition.language, revision: edition.revision },
  );
  edition.revision++;
  edition.manual_confirmed = true;
  notice.value = "正文语言已人工确认";
}
async function identify() {
  await request(`ai/check/${props.seriesId}`, "POST", {});
  notice.value = "识别完成，请在系统管理的 AI 识别页面查看来源并复核。";
}
onMounted(() => run(load));
</script>
<template>
  <details class="metadata-panel">
    <summary>分类与正文语言</summary>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <form v-if="metadata" @submit.prevent="run(save)">
      <p>
        题材、风格、作品类型和内容分级分别保存。正文语言需要核对内容，标题语言不代表正文语言。
      </p>
      <div class="fields">
        <label
          >题材<input
            v-model="genres"
            :disabled="!admin.canManage || busy"
            placeholder="奇幻、冒险" /></label
        ><label
          >风格<input
            v-model="styles"
            :disabled="!admin.canManage || busy"
            placeholder="日常、写实" /></label
        ><label
          >作品类型<input
            v-model="metadata.work_type"
            :disabled="!admin.canManage || busy"
            maxlength="40" /></label
        ><label
          >内容分级<select
            v-model="metadata.rating"
            :disabled="!admin.isAdmin || busy"
          >
            <option value="unknown">无法确认</option>
            <option value="general">非成人</option>
            <option value="adult">成人</option>
          </select></label
        >
      </div>
      <p v-if="metadata.manual_confirmed">已人工确认</p>
      <button
        class="primary"
        v-if="admin.canManage"
        :disabled="busy"
        type="submit"
      >
        保存分类
      </button>
    </form>
    <div class="action-row" v-if="admin.canManage">
      <button :disabled="busy" @click="run(suggest)">查看规则分类建议</button>
      <button v-if="admin.isAdmin" :disabled="busy" @click="run(identify)">
        AI 联网识别本作
      </button>
    </div>
    <article v-for="s in suggestions" :key="s.rule_id">
      <strong>{{ s.rule_name }}：{{ s.label }}</strong>
      <p>{{ s.reason }}（{{ s.keywords.join("、") }}）</p>
      <button
        v-if="s.dimension !== 'rating' || admin.isAdmin"
        :disabled="busy"
        @click="accept(s)"
      >
        填入待保存
      </button>
    </article>
    <div v-for="edition in editions" :key="edition.id" class="edition">
      <span>{{ editionNames.get(edition.id) || "版本" }}</span><select
        v-model="edition.language"
        :disabled="!admin.canManage || busy"
        :aria-label="(editionNames.get(edition.id) || '版本') + '正文语言'"
      >
        <option
          v-for="language in languages"
          :key="language.value"
          :value="language.value"
        >
          {{ language.label }}
        </option></select
      ><button
        v-if="admin.canManage"
        :disabled="busy"
        class="primary"
        @click="run(() => saveLanguage(edition))"
      >
        保存语言</button
      ><small v-if="edition.manual_confirmed">人工确认</small>
    </div>
    <button v-if="error" :disabled="busy" @click="run(load)">重新加载</button>
  </details>
</template>
<style scoped>
.metadata-panel {
  margin: 1rem 0;
  padding: 1rem;
  border: 1px solid var(--line);
  border-radius: 14px;
}
.metadata-panel summary {
  cursor: pointer;
  font-weight: 600;
}
.fields {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1rem;
  margin: 1rem 0;
}
.fields label {
  display: grid;
  gap: 0.4rem;
}
.fields input,
.fields select {
  width: 100%;
  min-width: 0;
}
.edition {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  margin-top: 1rem;
  flex-wrap: wrap;
}
.edition span {
  flex: 1;
}
.edition select {
  max-width: 12rem;
}
@media (max-width: 540px) {
  .fields {
    grid-template-columns: 1fr;
  }
  .edition span {
    flex-basis: 100%;
  }
}
</style>
