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
  method?: "GET" | "PUT",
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
  state: () => ({ page: "loading", name: "", saved: null as Settings | null }),
  actions: {
    async load() {
      if (!(await request<{ initialized: boolean }>("status")).initialized) {
        this.page = "setup";
        return;
      }
      try {
        this.name = (await request<{ username: string }>("me")).username;
        this.saved = await request<Settings>("settings");
        if (this.page !== "settings")
          this.page = location.hash === "#personal" ? "personal" : "shelf";
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) {
          this.$reset();
          this.page = "login";
        } else throw e;
      }
    },
  },
});
