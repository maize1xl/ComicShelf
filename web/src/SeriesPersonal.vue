<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { request } from "./store";
const props = defineProps<{ seriesId: string }>();
type List = { id: string; name: string; items: string[]; revision: number };
const favorite = ref(false),
  lists = ref<List[]>([]),
  selected = ref(""),
  busy = ref(false),
  error = ref(""),
  notice = ref("");
const chosen = computed(() => lists.value.find((l) => l.id === selected.value));
async function load() {
  const d = await request<{ favorite_ids: string[]; lists: List[] }>(
    "personal",
  );
  favorite.value = (d.favorite_ids || []).includes(props.seriesId);
  lists.value = d.lists || [];
  selected.value = selected.value || lists.value[0]?.id || "";
}
async function run(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  notice.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = e instanceof Error ? e.message : "操作失败";
  } finally {
    busy.value = false;
  }
}
async function toggle() {
  await request("personal/favorites/" + props.seriesId, "PUT", {
    favorite: !favorite.value,
  });
  favorite.value = !favorite.value;
}
async function add() {
  const l = chosen.value;
  if (!l || l.items.includes(props.seriesId)) return;
  await request("personal/lists/" + l.id, "PUT", {
    name: l.name,
    revision: l.revision,
    items: [...l.items, props.seriesId],
  });
  await load();
  notice.value = "已加入书单";
}
onMounted(() => run(load));
</script>
<template>
  <div class="series-personal">
    <button :aria-pressed="favorite" :disabled="busy" @click="run(toggle)">
      {{ favorite ? "已收藏 · 取消收藏" : "收藏作品" }}</button
    ><template v-if="lists.length"
      ><select aria-label="加入个人书单" v-model="selected" :disabled="busy">
        <option v-for="l in lists" :key="l.id" :value="l.id">
          {{ l.name }}
        </option></select
      ><button
        :disabled="busy || !chosen || chosen.items.includes(seriesId)"
        @click="run(add)"
      >
        {{ chosen?.items.includes(seriesId) ? "已在书单中" : "加入书单" }}
      </button></template
    ><small v-else>可在个人中心创建书单</small
    ><small v-if="notice" role="status">{{ notice }}</small>
    <p v-if="error" role="alert">
      {{ error }} <button @click="run(load)">重新加载</button>
    </p>
  </div>
</template>
<style scoped>
.series-personal {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  align-items: center;
  margin-top: 16px;
}
.series-personal select {
  width: auto;
  max-width: 240px;
}
.series-personal p {
  flex-basis: 100%;
}
</style>
