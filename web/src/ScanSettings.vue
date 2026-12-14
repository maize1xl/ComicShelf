<script setup lang="ts">
import { ref,onMounted } from 'vue'
import {request} from './store'
const fields=[['workers','并发目录',1,4],['rate','哈希限速 MiB/s（0 不限）',0,2048],['batch','每批来源',1,256],['mib','每批目标 MiB',1,16384],['attempts','最多执行次数',1,20],['wait','恢复等待秒数',0,3600]] as const
const flags=[['autoHash','后台补哈希'],['yield','阅读时降低校验速度'],['recover','自动恢复'],['notify','扫描状态通知']] as const
type Options=Record<typeof fields[number][0],number>&Record<typeof flags[number][0],boolean>&{mode:string}
const scan=ref<Options>(), pending=ref(0),status=ref(''),busy=ref(false)
async function sync(save=false){busy.value=true;try{if(save){await request('operations/scan','PUT',scan.value);status.value='已保存，下次领取任务时使用'}else{const data=await request<{scan:Options,pending:number}>('operations/scan');scan.value=data.scan;pending.value=data.pending;status.value=''}}catch(e){status.value=String(e)}finally{busy.value=false}}
onMounted(()=>sync())
</script>
<template><details class="root-summary"><summary>扫描性能与恢复 · 待补哈希 {{pending}} 个来源</summary>
<form v-if="scan" @submit.prevent="sync(true)"><div class="fields"><label>扫描模式<select v-model="scan.mode"><option value="quick">快速 · 先上架</option><option value="standard">标准 · 增量校验</option><option value="deep">深度 · 逐页检查</option></select></label>
<label v-for="[key,label,min,max] in fields" :key="key">{{label}}<input type="number" required :min="min" :max="max" v-model.number="scan[key]"></label></div>
<div class="fields"><label v-for="[key,label] in flags" :key="key"><input type="checkbox" v-model="scan[key]"> {{label}}</label></div>
<p>限速仅针对文件哈希读取。深度检查会逐页试读，耗时较长。执行次数包含首次扫描。</p><button class="primary" :disabled="busy">保存设置</button> <button type="button" :disabled="busy" @click="sync()">刷新并重新加载设置</button></form><p role="status">{{status}}</p></details></template>
<style scoped>summary{cursor:pointer;font-weight:600}.fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(190px,100%),1fr));gap:1rem;margin:1rem 0}.fields input:not([type=checkbox]),select{display:block;width:100%;margin-top:.4rem}p{margin:.8rem 0;font-size:.9rem}</style>
