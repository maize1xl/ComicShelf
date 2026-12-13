<script setup lang="ts">
import { onMounted, ref } from "vue";
import { request } from "./store";
type Rule = {
  id: string;
  name: string;
  keywords: string[];
  exclude_words: string[];
  dimension: string;
  label: string;
  priority: number;
  enabled: boolean;
  revision: number;
};
const rules = ref<Rule[]>([]),
  busy = ref(false),
  error = ref(""),
  notice = ref(""),
  keywords = ref(""),
  exclude = ref("");
const blank = (): Rule => ({
  id: "",
  name: "",
  keywords: [],
  exclude_words: [],
  dimension: "genre",
  label: "",
  priority: 0,
  enabled: true,
  revision: 0,
});
const form = ref(blank());
const dimensions: Record<string, string> = {
  genre: "题材",
  style: "风格",
  work_type: "作品类型",
  rating: "内容分级",
};
const words = (s: string) =>
  s
    .split(/[,，、\n]/)
    .map((x) => x.trim())
    .filter(Boolean);
async function load() {
  rules.value = await request<Rule[]>("classification/rules");
}
function choose(rule?: Rule) {
  form.value = rule ? { ...rule } : blank();
  keywords.value = form.value.keywords.join("、");
  exclude.value = form.value.exclude_words.join("、");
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
  await request(
    "classification/rules" + (form.value.id ? "/" + form.value.id : ""),
    form.value.id ? "PUT" : "POST",
    {
      ...form.value,
      keywords: words(keywords.value),
      exclude_words: words(exclude.value),
    },
  );
  choose();
  await load();
  notice.value = "规则已保存，可在作品详情查看分类建议";
}
onMounted(() => run(load));
</script>
<template>
  <section class="classification">
    <h1>漫画分类规则</h1>
    <p>
      根据名称及别名生成建议，不自动覆盖人工分类。没有命中规则代表无法确认，不能据此判定非成人。
    </p>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <div class="layout">
      <div>
        <article v-for="rule in rules" :key="rule.id">
          <h3>{{ rule.name }} · {{ rule.enabled ? "已启用" : "已停用" }}</h3>
          <p>
            {{ dimensions[rule.dimension] }}：{{ rule.label }} · 优先级
            {{ rule.priority }}
          </p>
          <p>
            包含：{{ rule.keywords.join("、")
            }}<span v-if="rule.exclude_words.length"
              >；排除：{{ rule.exclude_words.join("、") }}</span
            >
          </p>
          <button :disabled="busy" @click="choose(rule)">编辑</button>
        </article>
        <p v-if="!rules.length">暂无规则，可添加题材或风格关键词。</p>
      </div>
      <form @submit.prevent="run(save)">
        <h2>{{ form.id ? "编辑规则" : "添加规则" }}</h2>
        <label
          >规则名称<input v-model="form.name" required maxlength="100" /></label
        ><label
          >必需关键词（顿号分隔，全部匹配）<input
            v-model="keywords"
            required /></label
        ><label>排除关键词<input v-model="exclude" /></label
        ><label
          >分类维度<select v-model="form.dimension" @change="form.label = ''">
            <option v-for="(name, id) in dimensions" :key="id" :value="id">
              {{ name }}
            </option>
          </select></label
        ><label
          >分类结果<select
            v-if="form.dimension === 'rating'"
            v-model="form.label"
            required
          >
            <option value="">请选择</option>
            <option value="adult">成人</option>
            <option value="general">非成人</option>
            <option value="unknown">无法确认</option></select
          ><input v-else v-model="form.label" required maxlength="40" /></label
        ><label
          >优先级<input
            v-model.number="form.priority"
            type="number"
            min="-1000"
            max="1000" /></label
        ><label class="check"
          ><input v-model="form.enabled" type="checkbox" />启用</label
        >
        <div class="action-row">
          <button class="primary" :disabled="busy">保存规则</button
          ><button v-if="form.id" type="button" @click="choose()">取消</button>
        </div>
      </form>
    </div>
  </section>
</template>
<style scoped>
.classification {
  min-width: 0;
}
.layout {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 1.3rem;
  margin: 1rem 0;
}
.classification article,
.classification form {
  padding: 1rem;
  border: 1px solid var(--line);
  border-radius: 14px;
  margin-bottom: 1rem;
}
.classification form,
.classification label {
  display: grid;
  gap: 0.6rem;
}
.classification form {
  align-content: start;
  gap: 1rem;
}
.classification input,
.classification select {
  width: 100%;
  min-width: 0;
}
.classification .check {
  display: flex;
  align-items: center;
}
.classification .check input {
  width: auto;
}
.classification h1 {
  font-size: 1.6rem;
}
.classification h3 {
  font-weight: 600;
}
.classification p {
  margin: 0.6rem 0;
  overflow-wrap: anywhere;
}
@media (max-width: 720px) {
  .layout {
    grid-template-columns: 1fr;
  }
}
</style>
