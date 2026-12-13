import { defineStore } from "pinia";
export type Settings = {
  site_name: string;
  theme: string;
  show_status: boolean;
  revision: number;
  cover_width: number;
  cover_quality: number;
  page_width: number;
  page_quality: number;
  workers: number;
  memory_mb: number;
  disk_gb: number;
  auto_clean: boolean;
};
export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}
export function request(
  path: string,
  method: "POST",
  data?: unknown,
): Promise<void>;
export function request<T>(
  path: string,
  method?: "GET" | "PUT" | "POST" | "DELETE",
  data?: unknown,
): Promise<T>;
export async function request(
  path: string,
  method = "GET",
  data?: unknown,
): Promise<unknown> {
  const res = await fetch("/api/v1/" + path, {
    method,
    headers: { "X-ComicShelf": "1", "Content-Type": "application/json" },
    body: JSON.stringify(data),
    signal: AbortSignal.timeout(15000),
  });
  if (!res.ok) throw new ApiError(res.status, (await res.json()).error);
  return res.status === 204 ? undefined : res.json();
}
export const useAdmin = defineStore("admin", {
  state: () => ({
    page: "loading",
    name: "",
    role: "reader",
    id: "",
    displayName: "",
    avatarVersion: "",
    background: { revision: 1, custom: false, opacity: 35 },
    backgroundPreviewOpacity: null as number | null,
    oidcEnabled: false,
    autoLogin: false,
    ptEnabled: false,
    saved: null as Settings | null,
  }),
  getters: {
    canManage: (state) => state.role === "admin" || state.role === "librarian",
    isAdmin: (state) => state.role === "admin",
  },
  actions: {
    async load() {
      if (!(await request<{ initialized: boolean }>("status")).initialized) {
        this.page = "setup";
        return;
      }
      try {
        const me = await request<{
          id: string;
          username: string;
          role: string;
          display_name: string;
          avatar_version: string;
        }>("me");
        this.name = me.username;
        this.id = me.id;
        this.role = me.role;
        this.displayName = me.display_name;
        this.avatarVersion = me.avatar_version || "";
        this.ptEnabled = await request<{ pt_enabled: boolean }>("search/capabilities")
          .then((caps) => caps.pt_enabled === true)
          .catch(() => false);
        this.saved = await request<Settings>(
          this.role === "admin" ? "settings" : "appearance",
        );
        this.background = await request<{
          revision: number;
          custom: boolean;
          opacity: number;
        }>("appearance/background");
        if (this.page !== "settings" || this.role !== "admin")
          this.page =
            location.hash === "#personal"
              ? "personal"
              : location.hash === "#account"
                ? "account"
                : "shelf";
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) {
          this.$reset();
          this.page = "login";
          const options = await request<{
            enabled: boolean;
            auto_login: boolean;
          }>("auth/options");
          this.oidcEnabled = options.enabled;
          this.autoLogin = options.auto_login;
          if (
            options.auto_login &&
            !new URLSearchParams(location.search).has("local") &&
            !sessionStorage.getItem("cs_local")
          ) {
            location.replace(
              "/api/v1/auth/oidc/start?return=" +
                encodeURIComponent("/" + location.hash),
            );
          }
        } else throw e;
      }
    },
  },
});
