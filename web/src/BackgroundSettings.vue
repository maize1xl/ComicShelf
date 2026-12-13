<script setup lang="ts">
import { ref, computed, watch, onBeforeUnmount } from "vue";
import { useAdmin, request, ApiError } from "./store";
import defaultBackground from "./character.webp";
const admin = useAdmin();
const preview = ref("");
const input = ref<HTMLInputElement>();
const busy = ref(false);
const error = ref("");
const notice = ref("");
const revision = ref(admin.background.revision);
const conflicted = ref(false);
const transparency = ref(100 - admin.background.opacity);
const dirty = computed(
  () =>
    !!preview.value || 100 - transparency.value !== admin.background.opacity,
);
watch(transparency, (value) => {
  admin.backgroundPreviewOpacity = 100 - value;
});
watch(
  () => admin.background,
  () => {
    transparency.value = 100 - admin.background.opacity;
    revision.value = admin.background.revision;
  },
);
onBeforeUnmount(() => {
  admin.backgroundPreviewOpacity = null;
});
const imageURL = computed(
  () =>
    preview.value ||
    (admin.background.custom
      ? `/api/v1/appearance/background/image?cs_static=background&v=${admin.background.revision}`
      : defaultBackground),
);
function cancel() {
  transparency.value = 100 - admin.background.opacity;
  admin.backgroundPreviewOpacity = null;
  preview.value = "";
  if (input.value) input.value.value = "";
  error.value = notice.value = "";
}
async function choose(event: Event) {
  const file = (event.target as HTMLInputElement).files?.[0];
  if (!file || busy.value) return;
  busy.value = true;
  error.value = notice.value = "";
  preview.value = "";
  try {
    if (
      !["image/jpeg", "image/png", "image/webp"].includes(file.type) ||
      file.size > 8 * 1024 * 1024
    )
      throw new Error("请选择 8MiB 以内的 JPEG、PNG 或 WebP 图片");
    const data = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result));
      reader.onerror = () => reject(new Error("无法读取所选图片"));
      reader.readAsDataURL(file);
    });
    const image = new Image();
    image.src = data;
    await image.decode();
    if (
      image.naturalWidth > 8192 ||
      image.naturalHeight > 8192 ||
      image.naturalWidth * image.naturalHeight > 16_000_000
    )
      throw new Error("图片单边不能超过 8192 像素，总像素不能超过 1600 万");
    revision.value = admin.background.revision;
    preview.value = data;
    notice.value = "当前为待保存预览，点击保存背景后对所有登录用户生效。";
  } catch (e) {
    error.value = e instanceof Error ? e.message : "图片无法读取";
    if (input.value) input.value.value = "";
  } finally {
    busy.value = false;
  }
}
async function reload() {
  busy.value = true;
  error.value = "";
  try {
    admin.background = await request("appearance/background");
    revision.value = admin.background.revision;
    conflicted.value = false;
    cancel();
    notice.value = "已加载当前背景，请重新选择图片。";
  } catch (e) {
    error.value = e instanceof Error ? e.message : "加载失败";
  } finally {
    busy.value = false;
  }
}
async function save(remove = false) {
  if (busy.value || conflicted.value || (!remove && !dirty.value)) return;
  busy.value = true;
  error.value = notice.value = "";
  try {
    admin.background = await request(
      "settings/background",
      "PUT",
      remove
        ? { remove: true, revision: admin.background.revision }
        : {
            image: preview.value.split(",")[1],
            revision: revision.value,
            opacity: 100 - transparency.value,
          },
    );
    revision.value = admin.background.revision;
    cancel();
    notice.value = remove
      ? "已恢复默认女孩背景和 65% 透明度。"
      : "背景已保存并应用，其他用户刷新页面后生效。";
  } catch (e) {
    if (e instanceof ApiError && e.status === 409) conflicted.value = true;
    error.value = e instanceof Error ? e.message : "保存失败";
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section class="background-settings" aria-labelledby="background-title">
    <div>
      <h2 id="background-title">页面背景</h2>
      <p>
        登录后使用全屏背景，PC
        和手机同步生效。自定义图片等比铺满屏幕，边缘可能裁切；默认女孩按屏幕高度展示。
      </p>
      <label
        >选择背景图片
        <input
          ref="input"
          type="file"
          accept="image/jpeg,image/png,image/webp"
          :disabled="busy || conflicted"
          @change="choose"
        />
      </label>
      <p>
        JPEG、PNG、WebP，最大 8MiB；最长边 8192 像素，总像素不超过 1600
        万。保存时自动优化至最长边 2560 像素。
      </p>
      <label class="transparency-control" for="background-transparency">
        <span
          >背景透明度
          <output for="background-transparency"
            >{{ transparency }}%</output
          ></span
        >
        <input
          id="background-transparency"
          type="range"
          min="0"
          max="100"
          step="1"
          v-model.number="transparency"
          :disabled="busy || conflicted"
          :aria-valuetext="`${transparency}% 透明`"
        />
      </label>
      <p>
        数值越高背景越淡；100% 完全透明。拖动即时预览，保存后生效，默认 65%。
      </p>
      <div class="background-actions">
        <button
          class="primary"
          type="button"
          :disabled="busy || !dirty || conflicted"
          @click="save()"
        >
          {{ busy ? "正在处理…" : "保存背景" }}
        </button>
        <button type="button" :disabled="busy || !dirty" @click="cancel">
          取消更改
        </button>
        <button
          type="button"
          :disabled="
            busy ||
            (!admin.background.custom &&
              admin.background.opacity === 35 &&
              !dirty) ||
            conflicted
          "
          @click="save(true)"
        >
          恢复默认
        </button>
        <button
          v-if="conflicted"
          type="button"
          :disabled="busy"
          @click="reload"
        >
          加载最新背景
        </button>
      </div>
      <p v-if="notice" role="status">{{ notice }}</p>
      <p v-if="error" role="alert">{{ error }}</p>
    </div>
    <figure>
      <img
        :src="imageURL"
        alt="页面背景预览"
        :class="{ custom: preview || admin.background.custom }"
      />
      <figcaption>
        {{
          preview
            ? "待保存预览"
            : admin.background.custom
              ? "当前自定义背景"
              : "默认女孩背景"
        }}
      </figcaption>
    </figure>
  </section>
</template>
<style scoped>
.background-settings {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(220px, 35%);
  gap: 24px;
  padding: 24px;
  margin: 20px 0;
}
.background-settings > div {
  min-width: 0;
}
.background-settings h2 {
  margin-top: 0;
}
.background-settings input {
  max-width: 100%;
}
.transparency-control {
  margin-top: 18px;
}
.transparency-control span {
  display: flex;
  justify-content: space-between;
  gap: 12px;
}
.transparency-control output {
  color: var(--accent);
  font-variant-numeric: tabular-nums;
}
.transparency-control input {
  width: 100%;
  min-height: 44px;
  accent-color: var(--accent);
  padding: 0;
  cursor: pointer;
}
.background-settings figure {
  margin: 0;
  align-self: start;
}
.background-settings img {
  display: block;
  width: 100%;
  height: 240px;
  object-fit: contain;
  border: 1px solid var(--line);
  border-radius: 12px;
  background: var(--bg);
}
.background-settings img.custom {
  object-fit: cover;
}
.background-settings figcaption {
  color: var(--muted);
  font-size: 13px;
  margin-top: 8px;
}
.background-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 16px;
}
@media (max-width: 760px) {
  .background-settings {
    grid-template-columns: minmax(0, 1fr);
    padding: 18px;
    gap: 18px;
  }
  .background-settings figure {
    grid-row: 1;
  }
  .background-settings img {
    height: 200px;
  }
  .background-actions button {
    flex: 1 1 130px;
  }
}
</style>
