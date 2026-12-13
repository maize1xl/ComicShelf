<script setup lang="ts">
import { ref, watch, onUnmounted } from 'vue';
import { request, useAdmin } from './store';
const props=defineProps<{id:string;version:number;page:number}>();
defineEmits<{jump:[page:number]}>();
const admin=useAdmin(), lang=ref('jpn_vert'),target=ref(''),error=ref(''),busy=ref(false),q=ref(''),search=ref(''),opened=ref(false);
const states:Record<string,string>={queued:'等待处理',running:'处理中',completed:'已完成',cancelled:'已取消',failed:'处理失败'};
type Result={ocr_revision?:number;ocr_rating?:string;job?:{state:string;done:number;total:number;note:string};pages:{lang:string;target:string;page:number;body:string}[];model?:string;endpoint?:string;revision?:number};
const data=ref<Result>();
const endpoint=`sources/${props.id}/text`;
let timer:number|undefined,generation=0;
function reset(){clearTimeout(timer);generation++}
onUnmounted(reset);
async function load(){
  reset(); if(!opened.value)return;
  const ticket=generation;
  try{
    const result=await request<Result>(`${endpoint}?page=${props.page}&q=${encodeURIComponent(search.value)}`);
    if(ticket!==generation)return;
    data.value=result;error.value='';
    if(['queued','running'].includes(result.job?.state||'')) timer=window.setTimeout(load,2500);
  }catch(e){if(ticket===generation)error.value=e instanceof Error?e.message:'加载失败'}
}
watch([()=>props.page,opened],()=>{data.value=undefined;void load()});
async function submit(cancel=false){
  const external=lang.value==='external_alnum';
  if(!cancel && external && (!data.value?.ocr_revision || !window.confirm(`确认将${data.value.ocr_rating==='adult'?'成人漫画的':''}本卷页面图片发给外部服务及百度 OCR？只提取字母和数字，可能产生费用。`)))return;
  const translate=!external && !!target.value;
  if(!cancel&&translate&&!window.confirm(`将本卷各页识别文字发送给 ${data.value?.endpoint} 的 ${data.value?.model} 翻译，可能产生费用。不会发送图片或文件路径。确认继续？`))return;
  busy.value=true;reset();
  try{await request(endpoint,cancel?'DELETE':'POST',cancel?{}:{lang:lang.value,target:external?'':target.value,version:props.version,consent:translate,revision:data.value?.revision,ocr_revision:external?data.value?.ocr_revision:0,ocr_consent:external});await load()}
  catch(e){error.value=e instanceof Error?e.message:'提交失败'}finally{busy.value=false}
}
</script>
<template>
<details class="text-panel" @toggle="opened=($event.target as HTMLDetailsElement).open">
  <summary>正文识别与翻译</summary>
  <p v-if="error" role="alert">{{error}}</p>
  <template v-if="data">
    <p v-if="data.job">{{states[data.job.state]}} · {{data.job.done}} / {{data.job.total}} 页 {{data.job.note}}</p>
    <template v-if="admin.isAdmin">
      <button v-if="['queued','running'].includes(data.job?.state||'')" :disabled="busy" @click="submit(true)">取消剩余页面</button>
      <template v-else>
        <label>识别方式<select v-model="lang"><option value="jpn_vert">竖排日文</option><option value="jpn">日文</option><option value="chi_sim">简体中文</option><option value="chi_tra">繁体中文</option><option value="eng">英文</option><option v-if="data.ocr_revision" value="external_alnum">外部 OCR · 仅字母数字</option></select></label>
        <template v-if="lang === 'external_alnum'">
          <p>逐页发送图片至外部 OCR，仅提取字母和数字，结果单独保存。</p>
          <button :disabled="busy || !data.ocr_revision" @click="submit()">外部识别整卷</button>
        </template>
        <template v-else>
        <label>处理方式<select v-model="target"><option value="">仅本地 OCR</option><option v-for="v in ['简体中文','繁體中文','日本語','English']" :key="v" :value="v">翻译成 {{v}}</option></select></label>
        <p v-if="target && (!data.model || !data.endpoint)">请先在 AI 设置中保存模型和接口地址。</p>
        <button :disabled="busy || (!!target && (!data.model || !data.endpoint))" @click="submit()">{{target?'识别并翻译整卷':'本地识别整卷'}}</button>
        </template>
      </template>
    </template>
    <div class="flex gap-2"><input v-model="q" placeholder="在本卷原文和译文中搜索" @keydown.enter.stop.prevent="search=q.trim();load()" @keydown.stop /><button @click="search=q.trim();load()">查找</button></div>
    <button v-if="search" @click="search=q='';load()">返回当前页</button>
    <p v-if="!data.pages.length">{{search?'未找到匹配文字':'当前页暂无文字结果'}}</p>
    <article v-for="row in data.pages" :key="`${row.lang}/${row.target}/${row.page}`">
      <button v-if="search" @click="search=q='';$emit('jump',row.page);load()">第 {{row.page}} 页</button>
      <strong>{{row.lang==='external_alnum'?'外部 OCR · 字母数字':`${row.target || '原文'} · ${row.lang}`}}</strong><p>{{row.body||'未识别到文字'}}</p>
    </article>
  </template>
</details>
</template>
<style scoped>
.text-panel{padding:12px;border:1px solid var(--line);border-radius:12px;min-width:0}.text-panel summary{cursor:pointer;font-weight:600}.text-panel p{white-space:pre-wrap;overflow-wrap:anywhere;line-height:1.7}.text-panel>*+*{margin-top:10px}.text-panel input{min-width:0;flex:1}.text-panel button{flex-shrink:0}.text-panel article{user-select:text}
</style>
