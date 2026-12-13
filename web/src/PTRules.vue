<script setup lang="ts">
import { onMounted, ref } from "vue";
import { request } from "./store";
type Rules = {
  include: string[];
  exclude: string[];
  min_size: number;
  max_size: number;
  languages: string[];
  preferred_language: string;
  automatic: boolean;
};
type Feed = {
  id: string;
  name: string;
  revision: number;
  rules: Partial<Rules>;
};
const feeds = ref<Feed[]>([]),
  selected = ref(""),
  busy = ref(false),
  error = ref(""),
  notice = ref(""),
  include = ref(""),
  exclude = ref(""),
  minMiB = ref(0),
  maxMiB = ref(0),
  rules = ref<Rules>(blank()),
  preview = ref<
    {
      id: string;
      title: string;
      matched: boolean;
      language: string;
      reason: string;
      automatic: boolean;
    }[]
  >([]);
const languages = [
  { id: "zh-Hans", name: "简体中文" },
  { id: "zh-Hant", name: "繁体中文" },
  { id: "ja", name: "日语" },
  { id: "multi", name: "多语言" },
  { id: "other", name: "其他" },
  { id: "unknown", name: "未知（始终人工确认）" },
];
function blank(): Rules {
  return {
    include: [],
    exclude: [],
    min_size: 0,
    max_size: 0,
    languages: [],
    preferred_language: "",
    automatic: false,
  };
}
function choose() {
  const f = feeds.value.find((f) => f.id === selected.value);
  rules.value = { ...blank(), ...f?.rules };
  include.value = (rules.value.include || []).join("、");
  exclude.value = (rules.value.exclude || []).join("、");
  minMiB.value = rules.value.min_size / 1048576;
  maxMiB.value = rules.value.max_size / 1048576;
  preview.value = [];
}
async function load() {
  feeds.value = await request<Feed[]>("pt/feeds");
  if (!selected.value) selected.value = feeds.value[0]?.id || "";
  choose();
}
const words = (s: string) =>
  s
    .split(/[,，、\n]/)
    .map((x) => x.trim())
    .filter(Boolean);
function payload() {
  return {
    ...rules.value,
    include: words(include.value),
    exclude: words(exclude.value),
    min_size: Math.round(minMiB.value * 1048576),
    max_size: Math.round(maxMiB.value * 1048576),
  };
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
  const feed = feeds.value.find((f) => f.id === selected.value);
  if (!feed) return;
  await request(`pt/feeds/${feed.id}/rules`, "PUT", {
    rules: payload(),
    revision: feed.revision,
  });
  await load();
  notice.value = "规则已保存，下次订阅刷新时生效";
}
async function test() {
  preview.value = await request<typeof preview.value>(
    `pt/feeds/${selected.value}/rules/preview`,
    "POST",
    payload(),
  );
  notice.value = "预览最近100条已有候选，本次未发起站点请求或下载";
}
onMounted(() => run(load));
</script>
<template>
  <section class="rules">
    <h2>订阅规则</h2>
    <p>
      允许语言决定是否匹配，优先语言决定可自动下载的版本。正文语言未知时保留人工确认；资源语言标签不会覆盖漫画的人工语言元数据。
    </p>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <label
      >选择订阅<select v-model="selected" :disabled="busy" @change="choose">
        <option v-for="f in feeds" :key="f.id" :value="f.id">
          {{ f.name }}
        </option>
      </select></label
    >
    <form v-if="selected" @submit.prevent="run(save)">
      <div class="fields">
        <label
          >必须包含的关键词（顿号分隔）<input
            v-model="include"
            placeholder="所有关键词均需匹配" /></label
        ><label
          >排除关键词<input
            v-model="exclude"
            placeholder="任一关键词匹配即排除" /></label
        ><label
          >最小大小 MiB<input
            v-model.number="minMiB"
            type="number"
            min="0"
            step="0.01" /></label
        ><label
          >最大大小 MiB（0 不限制）<input
            v-model.number="maxMiB"
            type="number"
            min="0"
            step="0.01"
        /></label>
      </div>
      <fieldset>
        <legend>允许语言（不选表示全部）</legend>
        <label v-for="language in languages" :key="language.id" class="check"
          ><input
            v-model="rules.languages"
            type="checkbox"
            :value="language.id"
          />{{ language.name }}</label
        >
      </fieldset>
      <label
        >优先语言<select v-model="rules.preferred_language">
          <option value="">不指定</option>
          <option
            v-for="language in languages.filter((l) => l.id !== 'unknown')"
            :key="language.id"
            :value="language.id"
          >
            {{ language.name }}
          </option>
        </select></label
      ><label class="check"
        ><input
          v-model="rules.automatic"
          type="checkbox"
        />对符合规则且语言明确的资源自动下载</label
      >
      <p v-if="rules.automatic">
        保存后，启用中的订阅刷新会自动发送下载请求。非优先语言和未知语言仍需人工确认。
      </p>
      <div class="actions">
        <button class="primary" :disabled="busy">保存规则</button
        ><button type="button" :disabled="busy" @click="run(test)">
          预览已有候选
        </button>
      </div>
    </form>
    <article v-for="item in preview" :key="item.id">
      <strong>{{ item.title }}</strong>
      <p>
        {{ item.matched ? "匹配" : "不匹配" }} · {{ item.language }} ·
        {{ item.automatic ? "可自动下载" : "人工确认或排除" }}
      </p>
      <p>{{ item.reason }}</p>
    </article>
  </section>
</template>
<style scoped>
.rules {
  display: grid;
  gap: 1rem;
}
.rules label {
  display: grid;
  gap: 0.5rem;
}
.rules .check {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.rules .check input {
  width: auto;
}
.rules .fields {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1rem;
}
.rules input,
.rules select {
  min-width: 0;
  width: 100%;
}
.rules form {
  display: grid;
  gap: 1rem;
}
.rules fieldset {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem;
}
.rules article {
  padding: 1rem;
  border: 1px solid var(--line);
  border-radius: 12px;
}
.actions {
  display: flex;
  gap: 0.75rem;
}
@media (max-width: 600px) {
  .rules .fields {
    grid-template-columns: 1fr;
  }
}
</style>
