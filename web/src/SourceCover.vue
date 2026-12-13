<script setup lang="ts">
import { ref } from "vue";
import { BookOpen } from "lucide-vue-next";
const props = defineProps<{
  id: string;
  format: string;
  pages: number;
  missing: boolean;
  revision: string | null;
}>();
const failed = ref(false);
</script>
<template>
  <div class="cover">
    <img
      v-if="
        !missing &&
        pages > 0 &&
        ['ZIP', 'IMAGES', 'RAR4', 'RAR5', '7Z', 'PDF', 'EPUB'].includes(
          format,
        ) &&
        !failed
      "
      loading="lazy"
      decoding="async"
      :src="`/api/v1/sources/${props.id}/cover?cs_static=cover&v=${encodeURIComponent(revision || '')}`"
      alt=""
      @error="failed = true"
    />
    <div v-else class="flex flex-col items-center gap-2 text-center">
      <BookOpen :size="27" /><strong>{{
        format === "IMAGES" ? "图片集" : format
      }}</strong
      ><small>{{
        missing ? "来源缺失" : failed ? "封面暂不可用" : "暂无封面"
      }}</small>
    </div>
  </div>
</template>
<style scoped>
.cover {
  display: grid;
  place-items: center;
  aspect-ratio: 2/3;
  border-radius: 5px 11px 11px 5px;
  overflow: hidden;
  background: linear-gradient(135deg, var(--tint), var(--bg));
  border: 1px solid var(--line);
  color: var(--accent);
  box-shadow: 0 4px 10px #302c6012;
  position: relative;
}
.cover img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  position: absolute;
  inset: 0;
}
.cover::after {
  content: "";
  position: absolute;
  inset: 0 auto 0 4px;
  width: 1px;
  background: #302c6022;
  box-shadow: 1px 0 #ffffff55;
}
</style>
