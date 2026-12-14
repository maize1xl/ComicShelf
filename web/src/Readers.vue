<script setup lang="ts">
import {ref,onMounted} from 'vue'
import {request} from './store'
const protocols=[['komga','Komga','/komga'],['atom','OPDS 1.2 / PSE','/opds/v1.2/catalog'],['json','OPDS 2.0 / Divina','/opds/v2/catalog']] as const
type Settings={origin:string,komga:boolean,atom:boolean,json:boolean,download:boolean}
type Account={id:string,username:string,reader_access:boolean}
type Device={id:string,protocol:string,client:string,last_seen:string,username:string,blocked:boolean}
type Data={settings:Settings,users:Account[],devices:Device[],visits:{username:string,occurred:string,client:string,message:string}[]}
const data=ref<Data>(),busy=ref(false),notice=ref(''),base='operations/readers'
const address=(path:string)=>(data.value?.settings.origin.trim().replace(/\/$/,'')||location.origin)+path
async function run(action='',id=''){busy.value=true;notice.value='';try{if(action==='save')await request(base,'PUT',data.value!.settings);else if(action)await request(`${base}/${id}/${action}`,'POST',{});const next=await request<Data>(base);if(id&&data.value)next.settings=data.value.settings;data.value=next;if(action)notice.value=action==='logout'?'会话已注销，保存了密码的客户端可能自动重连':'操作已生效'}catch(e){notice.value=String(e)}finally{busy.value=false}}
async function copy(path:string){const url=address(path);try{await navigator.clipboard.writeText(url);notice.value='已复制连接地址'}catch{const input=document.getElementById(path) as HTMLInputElement;input.select();notice.value=document.execCommand('copy')?'已复制连接地址':'请复制选中的地址'}}
onMounted(()=>run())
</script>
<template><div class="readers"><h1>第三方阅读器</h1><p>使用本地账号密码登录，只能阅读已授权的资源库。远程连接请使用 HTTPS。</p>
<p role="status">{{notice}}</p><button :disabled="busy" @click="run()">刷新并重新加载设置</button>
<template v-if="data"><form @submit.prevent="run('save')"><label>外部访问地址<input v-model="data.settings.origin" type="url" placeholder="留空使用当前站点，如 https://books.example.com"></label>
<div v-for="[key,name,path] in protocols" :key="key" class="line"><label><input type="checkbox" v-model="data.settings[key]"> {{name}}</label><input :id="path" :aria-label="name+' 地址'" :value="address(path)" readonly><button type="button" @click="copy(path)">复制地址</button></div>
<label><input type="checkbox" v-model="data.settings.download"> 允许 OPDS 原文件下载</label><p>仅旧版令牌入口支持下载，仍需开放 API、OPDS 1.2 和独立下载权限。进度同步需要客户端主动回传。</p><button class="primary" :disabled="busy">保存协议设置</button></form>
<section><h2>最近连接的客户端</h2><p>按账号、协议、客户端标识和可选设备编号归组。同款设备可能合并。注销只撤销会话，禁用可阻止该标识用密码重连。</p><div class="list"><div class="line" v-for="d in data.devices" :key="d.id"><span>{{d.username}} · {{d.protocol}} · {{d.client}}<br>{{new Date(d.last_seen).toLocaleString()}}</span><button v-if="d.protocol==='Komga'" :disabled="busy" @click="run('logout',d.id)">注销会话</button><button :disabled="busy" :class="{danger:!d.blocked}" @click="run(d.blocked?'allow':'block',d.id)">{{d.blocked?'解除禁用':'禁用客户端'}}</button></div></div><p v-if="!data.devices.length">尚无连接记录</p></section>
<section><h2>账号权限</h2><div class="list"><div class="line" v-for="u in data.users" :key="u.id"><span>{{u.username}}</span><button :disabled="busy" @click="run(u.reader_access?'disable':'enable',u.id)">{{u.reader_access?'停用第三方访问':'允许第三方访问'}}</button></div></div></section>
<section><h2>最近 50 次访问</h2><p v-if="!data.visits.length">暂无访问记录</p><div class="list"><p v-for="(v,i) in data.visits" :key="i">{{new Date(v.occurred).toLocaleString()}} · {{v.username}} · {{v.client}} · {{v.message}}</p></div></section></template></div></template>
<style scoped>.readers{max-width:960px;margin:auto;overflow-wrap:anywhere}.readers p{font-size:.9rem;color:var(--muted);margin:.8rem 0}section,form{padding:1.2rem 0;border-top:1px solid var(--line);margin-top:1rem}.line{display:flex;align-items:center;gap:.7rem;flex-wrap:wrap;margin:1rem 0}.line input[readonly],.line span{flex:1 1 230px;min-width:0}.line label{flex:0 1 195px}input[type=url]{display:block;width:100%;margin:.5rem 0}.list{max-height:330px;overflow:auto}h2{font-size:1.1rem;font-weight:600}</style>
