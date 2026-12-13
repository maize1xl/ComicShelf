<script setup lang="ts">
import { ref, onMounted } from 'vue';
import { SwitchRoot, SwitchThumb } from 'reka-ui';
import { request } from './store';
type Config = { enabled:boolean; page_enabled:boolean; origin:string; revision:number };
const cfg=ref<Config>(), busy=ref(false), note=ref('');
async function sync(save=false){
  busy.value=true;
  try {
    cfg.value=save ? await request<Config>('settings/cdn','PUT',cfg.value) : await request<Config>('settings/cdn');
    note.value=save?'已保存，刷新后生效。':'';
  }catch(e){note.value=e instanceof Error?e.message:'操作失败'}finally{busy.value=false}
}
onMounted(()=>sync());
</script>
<template>
<section class="my-6 grid gap-3">
  <div class="flex items-center justify-between"><h3>静态资源 CDN</h3>
  <SwitchRoot v-if="cfg" v-model="cfg.enabled" :disabled="busy" class="switch" aria-label="启用静态资源 CDN"><SwitchThumb class="thumb" /></SwitchRoot></div>
  <p>仅加速公开的版本化前端资源，缓存 365 天。漫画和账号数据仍由本站鉴权。请先配置 /assets/ 回源并保留跨域响应头，关闭自动改写脚本与样式。</p>
  <template v-if="cfg">
    <input v-model.trim="cfg.origin" aria-label="CDN 域名" placeholder="https://static.example.com" :disabled="busy" />
    <div class="flex items-center justify-between gap-3"><h3>漫画正文 CDN</h3>
      <SwitchRoot v-model="cfg.page_enabled" :disabled="busy" class="switch" aria-label="启用漫画正文 CDN"><SwitchThumb class="thumb" /></SwitchRoot>
    </div>
    <p>独立于静态资源域名。请先在本站域名部署正文边缘脚本。阅读链接有效期 10 分钟，每次取图都校验登录状态和资源库权限。仅图片页参与加速，失效后自动回到本站读取。</p>
    <div class="flex flex-wrap items-center gap-3"><button class="primary" type="button" @click="sync(true)" :disabled="busy">保存 CDN 设置</button><a href="/?cdn=off#page/settings">绕过 CDN 打开设置</a></div>
  </template>
  <p role="status" v-if="note">{{note}}</p>
</section>
</template>
