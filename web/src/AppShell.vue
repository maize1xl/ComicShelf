<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import {
  BookOpen,
  LibraryBig,
  Heart,
  UserRound,
  LayoutDashboard,
  FolderOpen,
  ListTodo,
  CalendarClock,
  Rss,
  Settings,
  Users,
  ShieldCheck,
  KeyRound,
  Plug,
  Database,
  Activity,
  History,
  Menu,
  X,
  ChevronDown,
  PanelLeftClose,
  PanelLeftOpen,
  Sun,
  Moon,
  LogOut,
} from "lucide-vue-next";
import { useAdmin } from "./store";
const admin = useAdmin();
const emit = defineEmits<{ navigate: [page: string]; logout: []; theme: [] }>();
const open = ref(false),
  collapsed = ref(false),
  sidebar = ref<HTMLElement>(),
  trigger = ref<HTMLButtonElement>();
const groups = computed(() => [
  {
    name: "阅读空间",
    items: [
      { id: "shelf", label: "漫画书架", icon: BookOpen },
      { id: "personal", label: "个人中心", icon: Heart },
    ],
  },
  ...(admin.canManage
    ? [
        {
          name: "资源管理",
          items: [
            { id: "management", label: "运行概览", icon: LayoutDashboard },
            { id: "libraries", label: "资源库", icon: FolderOpen },
            { id: "tasks", label: "扫描任务", icon: ListTodo },
            { id: "schedules", label: "计划扫描", icon: CalendarClock },
            ...(admin.isAdmin
              ? [{ id: "pt", label: "PT与订阅", icon: Rss }]
              : []),
          ],
        },
      ]
    : []),
  ...(admin.isAdmin
    ? [
        {
          name: "系统管理",
          items: [
            { id: "settings", label: "系统设置", icon: Settings },
            { id: "users", label: "用户与授权", icon: Users },
            { id: "sso", label: "单点登录", icon: KeyRound },
            { id: "integrations", label: "MCP与开放接口", icon: Plug },
            { id: "cache", label: "图片缓存", icon: Database },
            { id: "operations", label: "运行诊断", icon: Activity },
            { id: "security", label: "安全审计", icon: ShieldCheck },
            { id: "history", label: "变更记录", icon: History },
          ],
        },
      ]
    : []),
]);
const heading = computed(
  () =>
    groups.value.flatMap((g) => g.items).find((i) => i.id === admin.page)
      ?.label || "我的账号",
);
const avatar = computed(() =>
  admin.avatarVersion ? `/api/v1/account/avatar?v=${admin.avatarVersion}` : "",
);
const initial = computed(() =>
  (admin.displayName || admin.name || "C").slice(0, 1).toUpperCase(),
);
const role = computed(
  () =>
    ({ admin: "系统管理员", librarian: "资源管理员", reader: "读者" })[
      admin.role
    ] || "读者",
);
function navigate(id: string) {
  emit("navigate", id);
  open.value = false;
}
function close() {
  open.value = false;
  nextTick(() => trigger.value?.focus());
}
function trap(e: KeyboardEvent) {
  if (!open.value) return;
  if (e.key === "Escape") {
    e.preventDefault();
    close();
  }
  if (e.key !== "Tab") return;
  const nodes = Array.from(
    sidebar.value?.querySelectorAll<HTMLElement>(
      "button:not(:disabled), a, summary",
    ) || [],
  ).filter((el) => el.getClientRects().length > 0);
  const first = nodes[0],
    last = nodes[nodes.length - 1];
  if (e.shiftKey && document.activeElement === first) {
    e.preventDefault();
    last?.focus();
  } else if (!e.shiftKey && document.activeElement === last) {
    e.preventDefault();
    first?.focus();
  }
}
watch(open, async (value) => {
  document.body.style.overflow = value ? "hidden" : "";
  document.querySelector(".app-content")?.toggleAttribute("inert", value);
  if (value) {
    await nextTick();
    sidebar.value?.querySelector<HTMLButtonElement>(".drawer-close")?.focus();
  }
});
watch(collapsed, (value) => {
  document.documentElement.classList.toggle("sidebar-collapsed", value);
  if (value)
    sidebar.value?.querySelectorAll("details").forEach((item) => {
      item.open = true;
    });
});
const desktop = matchMedia("(min-width: 901px)");
const resize = () => {
  if (desktop.matches) open.value = false;
};
desktop.addEventListener("change", resize);
function focusContent() {
  document.querySelector<HTMLElement>("#main-content")?.focus();
}
watch(
  () => admin.page,
  () => {
    open.value = false;
  },
);
onBeforeUnmount(() => {
  desktop.removeEventListener("change", resize);
  document.body.style.overflow = "";
  document.documentElement.classList.remove("sidebar-collapsed");
  document.querySelector(".app-content")?.removeAttribute("inert");
});
</script>
<template>
  <a class="skip-content" href="#main-content" @click.prevent="focusContent"
    >跳转到主要内容</a
  >
  <button
    v-if="open"
    class="sidebar-shade"
    aria-label="关闭导航遮罩"
    tabindex="-1"
    @click="close"
  />
  <aside
    ref="sidebar"
    class="app-sidebar"
    :class="{ 'is-open': open, 'is-collapsed': collapsed }"
    :role="open ? 'dialog' : undefined"
    :aria-modal="open || undefined"
    aria-label="主导航"
    @keydown="trap"
  >
    <div class="sidebar-brand">
      <LibraryBig :size="28" /><strong
        >ComicShelf<span>你的私人漫画书房</span></strong
      ><button
        class="icon-button drawer-close"
        aria-label="关闭导航"
        @click="close"
      >
        <X :size="20" />
      </button>
    </div>
    <nav class="sidebar-nav" aria-label="功能菜单">
      <details v-for="group in groups" :key="group.name" open class="nav-group">
        <summary>{{ group.name }}<ChevronDown :size="14" /></summary>
        <button
          v-for="item in group.items"
          :key="item.id"
          :class="{ active: admin.page === item.id }"
          :aria-current="admin.page === item.id ? 'page' : undefined"
          :title="item.label"
          @click="navigate(item.id)"
        >
          <component :is="item.icon" :size="19" /><span>{{ item.label }}</span>
        </button>
      </details>
    </nav>
    <div class="sidebar-character" aria-hidden="true"></div>
    <button
      class="sidebar-profile"
      @click="navigate('account')"
      title="我的账号"
    >
      <span class="user-avatar"
        ><img v-if="avatar" :src="avatar" alt="我的头像" /><span v-else>{{
          initial
        }}</span></span
      ><span class="profile-label"
        ><strong>{{ admin.displayName || admin.name }}</strong
        ><small>{{ role }}</small></span
      ><UserRound :size="17" />
    </button>
  </aside>
  <header class="app-topbar" :inert="open || undefined">
    <button
      ref="trigger"
      class="icon-button mobile-menu"
      aria-label="打开导航"
      :aria-expanded="open"
      @click="open = true"
    >
      <Menu :size="22" />
    </button>
    <button
      class="icon-button desktop-menu"
      :aria-label="collapsed ? '展开侧栏' : '收起侧栏'"
      @click="collapsed = !collapsed"
    >
      <PanelLeftOpen v-if="collapsed" :size="20" /><PanelLeftClose
        v-else
        :size="20"
      />
    </button>
    <div class="topbar-title">
      <small>ComicShelf</small><strong>{{ heading }}</strong>
    </div>
    <div class="topbar-actions">
      <button
        class="icon-button"
        aria-label="切换深浅色"
        title="切换深浅色"
        @click="emit('theme')"
      >
        <Sun :size="19" /></button
      ><button
        class="topbar-account"
        aria-label="我的账号"
        @click="navigate('account')"
      >
        <span class="user-avatar small-avatar"
          ><img v-if="avatar" :src="avatar" alt="" /><span v-else>{{
            initial
          }}</span></span
        ><span class="account-name">{{
          admin.displayName || admin.name
        }}</span></button
      ><button
        class="icon-button"
        aria-label="退出登录"
        title="退出登录"
        @click="emit('logout')"
      >
        <LogOut :size="18" />
      </button>
    </div>
  </header>
</template>
