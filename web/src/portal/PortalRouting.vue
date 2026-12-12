<script setup lang="ts">
import SimpleRouting from './SimpleRouting.vue';
import { ref, computed, onMounted, reactive, shallowRef, watch } from 'vue';
import ClientPolicyPage from '../modules/routing/pages/ClientPolicyPage.vue';
import ToastContainer from '../components/ToastContainer.vue';
import AppDialog from '../components/AppDialog.vue';
import { generateQRCodeSVG } from '../app/qrcode';
import { showToast } from '../app/api';
import { portalAPI, type Subscription } from './api';
import { personalEditor, type PersonalEditor } from './personalEditor';
const props = defineProps<{subscription:Subscription}>();
const editor = shallowRef<PersonalEditor>(), error = ref(''), selected=ref(''), visible=ref(false);
const format=ref('clash'), qr=ref('');
const profile=computed(()=>editor.value?.data.library.profiles.find(p=>p.id===selected.value));
const url=computed(()=>{
  const path=props.subscription.formats?.find(f=>f.id===format.value)?.url;
  if (!path || !profile.value) return '';
  const link=new URL(path,location.origin);
  link.searchParams.set('routing',selected.value);
  return link.href;
});
watch(url,()=>qr.value='');
async function load() {
  error.value='';
  try {
    editor.value=personalEditor(reactive(await portalAPI.routing()),id=>{
      selected.value=id; visible.value=true; qr.value=''; format.value='clash';
    });
  } catch(e) { error.value=(e as Error).message; }
}
async function copy() {
  try { await navigator.clipboard.writeText(url.value); showToast('已复制订阅链接'); }
  catch { showToast('请手动选择链接复制','error'); }
}
function toggleQR(){
  try { qr.value=qr.value?'':generateQRCodeSVG(url.value,200); }
  catch { showToast('链接过长，请复制链接','error'); }
}
const advanced=ref(false);
const advancedPage=ref<InstanceType<typeof ClientPolicyPage>>();
function openSimple(id?:string) {
  advancedPage.value?.openPersonal(id);
}
onMounted(load);
</script>
<template>
  <div v-if="editor" class="space-y-4">
    <div class="flex gap-3 items-center flex-wrap" :class="advanced?'justify-end':'justify-between'">
      <h1 v-if="!advanced" class="font-bold text-xl">我的分流</h1>
      <div class="flex gap-3 items-center flex-wrap">
      <div class="inline-flex p-1 bg-black/[0.05] rounded-xl text-sm">
        <button v-for="(label,i) in ['简单模式','高级模式']" :key="label" class="rounded-lg py-1.5 px-4" :class="advanced===!!i?'bg-white text-ios-blue shadow-sm font-semibold':'text-ios-secondary'" :aria-pressed="advanced===!!i" @click="advanced=!!i">{{label}}</button>
      </div>
      <button v-if="!advanced && editor.data.library.profiles.length" class="ios-btn-primary" @click="openSimple()">＋ 新建订阅</button>
      </div>
    </div>
    <SimpleRouting v-show="!advanced" :editor="editor" @edit="openSimple"/>
    <ClientPolicyPage v-show="advanced" ref="advancedPage" :personal="editor"/>
  </div>
  <div v-else-if="error" role="alert">{{error}} <button class="ios-btn-secondary" @click="load">重试</button></div>
  <p v-else>正在读取个人订阅…</p>
  <ToastContainer/>
  <AppDialog :show-footer="false" v-model="visible" :title="(profile?.name || '')+' · 订阅链接'">
    <div class="space-y-4 text-sm">
      <template v-if="subscription.state==='ready'">
        <select aria-label="订阅格式" v-model="format" class="form-input-base"><option value="clash">Mihomo / Clash Meta</option><option value="clash-legacy">旧版 Clash（不支持后台和远程规则集）</option></select>
        <input class="form-input-base font-mono select-all" readonly :value="url" aria-label="订阅链接" @click="($event.target as HTMLInputElement).select()"/>
        <div class="flex gap-3"><button class="ios-btn-primary" :disabled="!url" @click="copy">复制链接</button><button :disabled="!url" class="ios-btn-secondary" @click="toggleQR">二维码</button></div>
        <div v-if="qr" class="w-fit mx-auto" v-html="qr"></div>
        <p v-if="url.startsWith('http://127.0.0.1:')" class="text-amber-700">仅限本机访问</p>
      </template>
      <router-link v-else class="text-ios-blue" to="/portal/subscription">前往订阅页获取可用链接 →</router-link>
    </div>
  </AppDialog>
</template>