<script setup lang="ts">
import { ref, computed } from "vue";
import {
  FolderOpen,
  Folder,
  ChevronRight,
  ChevronDown,
  ArrowUp,
  HardDrive,
  X,
  House,
} from "lucide-vue-next";
import { request, ApiError, useAdmin } from "./store";
type Directory = {
  path: string;
  parent: string;
  selectable: boolean;
  children: { name: string; path: string }[];
};
const value = defineModel<string>({ required: true }),
  dialog = ref<HTMLDialogElement>(),
  view = ref<Directory>(),
  filter = ref(""),
  error = ref(""),
  pending = ref(false),
  admin = useAdmin();
const visible = computed(
  () =>
    view.value?.children.filter((d) =>
      d.name.toLowerCase().includes(filter.value.trim().toLowerCase()),
    ) || [],
);
let generation = 0;
async function browse(path = "") {
  const ticket = ++generation;
  pending.value = true;
  error.value = "";
  try {
    const next = await request<Directory>(
      "directories?path=" + encodeURIComponent(path),
    );
    if (ticket === generation) {
      view.value = next;
      filter.value = "";
    }
  } catch (e) {
    if (ticket !== generation) return;
    if (e instanceof ApiError && e.status === 401) {
      dialog.value?.close();
      admin.$reset();
      admin.page = "login";
      return;
    }
    error.value = e instanceof ApiError ? e.message : "无法连接服务器，请重试";
  } finally {
    if (ticket === generation) pending.value = false;
  }
}
function open() {
  view.value = undefined;
  filter.value = "";
  dialog.value?.showModal();
  browse(value.value);
}
function select() {
  if (view.value?.selectable && !pending.value && !error.value) {
    value.value = view.value.path;
    dialog.value?.close();
  }
}
</script>
<template>
  <div class="mt-5 font-semibold" id="folder-title">漫画目录</div>
  <button type="button" aria-haspopup="dialog" class="picker" @click="open">
    <FolderOpen :size="20" /><span>{{ value || "选择目录" }}</span
    ><ChevronDown :size="17" />
  </button>
  <Teleport to="body"
    ><dialog ref="dialog" aria-labelledby="browse-title" @close="generation++">
      <div class="flex justify-between items-center">
        <h2 id="browse-title" class="font-bold text-xl">选择服务器目录</h2>
        <button type="button" aria-label="关闭" @click="dialog?.close()">
          <X :size="21" />
        </button>
      </div>
      <div class="toolbar">
        <button
          type="button"
          aria-label="返回起点"
          title="返回起点"
          :disabled="pending"
          @click="browse()"
        >
          <House :size="19" /></button
        ><button
          type="button"
          aria-label="上一级"
          title="上一级"
          :disabled="pending || !view?.path || view.path === '/'"
          @click="browse(view?.parent)"
        >
          <ArrowUp :size="19" /></button
        ><span class="break-all text-sm">{{ view?.path || "服务器" }}</span>
      </div>
      <input
        v-model="filter"
        type="search"
        aria-label="筛选当前目录"
        placeholder="筛选当前目录下的文件夹"
        :disabled="pending"
      />
      <div class="folders" :key="view?.path" aria-live="polite">
        <p v-if="pending">正在读取目录…</p>
        <p v-if="error" role="alert">{{ error }}</p>
        <template v-if="!pending"
          ><button
            type="button"
            v-for="d in visible"
            :key="d.path"
            class="entry"
            @click="browse(d.path)"
          >
            <component
              :is="view?.path ? Folder : HardDrive"
              :size="20"
            /><span>{{ d.name }}</span
            ><ChevronRight :size="16" />
          </button>
          <p v-if="!visible.length && !error">
            {{
              filter
                ? "没有匹配的文件夹"
                : view?.selectable
                  ? "没有子文件夹，可直接选择当前目录。"
                  : "未找到可用的目录。"
            }}
          </p></template
        >
      </div>
      <footer class="flex items-center justify-end gap-5">
        <button type="button" @click="dialog?.close()">取消</button
        ><button
          type="button"
          class="primary"
          :disabled="pending || !view?.selectable || !!error"
          @click="select"
        >
          选择当前目录
        </button>
      </footer>
    </dialog></Teleport
  >
</template>
<style scoped>
.picker,
.entry,
.toolbar {
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  text-align: left;
  padding: 11px 12px;
  border-radius: 10px;
}
.picker,
.toolbar {
  background: var(--bg);
  border: 1px solid var(--line);
  margin: 7px 0;
}
.picker span,
.entry span {
  overflow-wrap: anywhere;
  flex: 1;
  min-width: 0;
}
.picker svg,
.entry svg,
.toolbar button {
  color: var(--accent);
  flex-shrink: 0;
}
.entry:hover,
.entry:focus-visible,
.picker:hover {
  background: var(--tint);
}
dialog {
  margin: auto;
  width: min(92vw, 540px);
  padding: 22px;
  border: 1px solid var(--edge);
  background: var(--card);
  color: var(--ink);
  border-radius: 20px;
  box-shadow: 0 20px 80px #17133542;
  max-height: 92dvh;
  overflow: auto;
}
dialog::backdrop {
  background: #14133470;
  backdrop-filter: blur(3px);
}
.toolbar {
  margin-top: 16px;
}
.toolbar span {
  max-height: 4.5rem;
  overflow: auto;
}
.folders {
  height: clamp(130px, 37dvh, 335px);
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 4px;
}
.folders p {
  padding: 14px 4px;
}
footer {
  padding-top: 16px;
  border-top: 1px solid var(--line);
}
button:disabled {
  cursor: not-allowed;
}
</style>
