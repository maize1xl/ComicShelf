<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { request } from './store';
import { SwitchRoot, SwitchThumb } from 'reka-ui';
type OCR = { enabled: boolean; allow_adult: boolean; endpoint: string; revision: number };
const cfg = ref<OCR>(), busy = ref(false), note = ref('');
async function sync(save = false) {
  busy.value = true;
  try {
    cfg.value = save ? await request<OCR>('settings/ocr', 'PUT', cfg.value) : await request<OCR>('settings/ocr');
    note.value = save ? '外部 OCR 设置已保存' : '';
  } catch (e) { note.value = e instanceof Error ? e.message : '操作失败'; }
  finally { busy.value = false; }
}
onMounted(() => sync());
</script>
<template>
  <section>
    <h2>外部 OCR · 字母数字识别</h2>
    <form v-if="cfg" @submit.prevent="sync(true)">
      <fieldset :disabled="busy">
        <div class="flex items-center justify-between gap-3 my-3"><span>启用外部 OCR</span><SwitchRoot class="switch shrink-0" aria-label="启用外部 OCR" v-model="cfg.enabled"><SwitchThumb class="thumb" /></SwitchRoot></div>
        <div class="flex items-center justify-between gap-3 my-3"><span>允许成人漫画调用外部 OCR</span><SwitchRoot class="switch shrink-0" aria-label="允许成人漫画调用外部 OCR" v-model="cfg.allow_adult" :disabled="!cfg.enabled"><SwitchThumb class="thumb" /></SwitchRoot></div>
        <label>服务地址<input v-model.trim="cfg.endpoint" type="url" :required="cfg.enabled" placeholder="http://主机:9898/captcha/base64" /></label>
        <p>两个开关默认关闭，未分级的作品仅允许本地识别。外部服务会将页面图片发往百度 OCR，只返回字母和数字。HTTP 连接不加密，请仅在可信网络中使用。</p>
        <p>在阅读器中单独选择外部识别并确认后才发送图片。中日文正文仍可使用本地 OCR。</p>
        <button class="primary" type="submit">保存外部 OCR 设置</button>
      </fieldset>
    </form>
    <p role="status" v-if="note">{{ note }}</p>
  </section>
</template>
<style scoped>
fieldset { min-width: 0; border: 0; padding: 0; }
label {display: grid; gap: .5rem;}
input { width: 100%; min-width: 0; }
p {color: var(--muted); line-height: 1.7; margin: .65rem 0;}
h2 {font-size: 1.05rem; font-weight: 650;}
</style>
