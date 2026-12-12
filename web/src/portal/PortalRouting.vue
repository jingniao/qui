<script setup lang="ts">
import SimpleRouting from './SimpleRouting.vue';
import { ref, computed, nextTick, reactive, shallowRef, watch } from 'vue';
import { allowPreload } from '../app/preload';
import ToastContainer from '../components/ToastContainer.vue';
import AppDialog from '../components/AppDialog.vue';
import { showToast } from '../app/api';
import { portalAPI, type RoutingCards, type Subscription } from './api';
import { personalEditor, type PersonalEditor } from './personalEditor';

const loadEditor = () => import('../modules/routing/pages/ClientPolicyPage.vue');
type EditorComponent = Awaited<ReturnType<typeof loadEditor>>['default'];
const props = defineProps<{subscription:Subscription; data: RoutingCards}>();
const selected=ref(''), visible=ref(false);
const cards = reactive({ ...props.data });
const editor = shallowRef<PersonalEditor>();
function subscribe(id: string) {
  selected.value=id; visible.value=true; qr.value=''; format.value='clash';
}
const format=ref('clash'), qr=ref('');
const profile=computed(()=>cards.library.profiles.find(p=>p.id===selected.value));
const url=computed(()=>{
  const path=props.subscription.formats?.find(f=>f.id===format.value)?.url;
  if (!path || !profile.value) return '';
  const link=new URL(path,location.origin);
  link.searchParams.set('routing',selected.value);
  return link.href;
});
watch(url,()=>qr.value='');
async function copy() {
  try { await navigator.clipboard.writeText(url.value); showToast('已复制订阅链接'); }
  catch { showToast('请手动选择链接复制','error'); }
}
async function toggleQR() {
  if (qr.value) { qr.value = ''; return; }
  const target = url.value;
  try {
    const { generateQRCodeSVG } = await import('../app/qrcode');
    if (visible.value && target === url.value) qr.value = generateQRCodeSVG(target, 200);
  } catch (error) { showToast((error as Error).message, 'error'); }
}
const advanced = ref(false);
const Editor = shallowRef<EditorComponent>();
const advancedPage = ref<InstanceType<EditorComponent>>();
const opening = ref(false);
// Only static presets and the editor module are reusable. The user's library
// and current grants always come from the fresh card request.
const fetchEditor = () => Promise.all([loadEditor(), portalAPI.routingDefaults()]);
let preparation: ReturnType<typeof fetchEditor> | undefined;
function prepareEditor() {
  return preparation ??= fetchEditor().catch(error => {
    preparation = undefined;
    throw error;
  });
}
function warmEditor() {
  if (!Editor.value && allowPreload()) void prepareEditor().catch(error => console.warn('编辑器预加载失败', error));
}
async function openEditor(mode: 'advanced' | 'simple', id?: string) {
  if (opening.value) return;
  opening.value = true;
  try {
    if (!Editor.value) {
      const [component, defaults] = await prepareEditor();
      editor.value = personalEditor(Object.assign(cards, defaults), subscribe);
      Editor.value = component.default;
    }
    await nextTick();
    if (!advancedPage.value) return;
    if (mode === 'advanced') advanced.value = true;
    else await advancedPage.value.openPersonal(id);
  } catch (error) { showToast((error as Error).message, 'error'); }
  finally { opening.value = false; }
}
function openSimple(id?: string) { void openEditor('simple', id); }
</script>
<template>
  <div class="space-y-4" :aria-busy="opening" :class="{ 'cursor-progress': opening }">
    <div class="flex gap-3 items-center flex-wrap" :class="advanced?'justify-end':'justify-between'">
      <h1 v-if="!advanced" class="font-bold text-xl">我的分流</h1>
      <div class="flex gap-3 items-center flex-wrap">
      <span v-if="opening" role="status" aria-label="加载编辑器" class="w-4 h-4 rounded-full border-2 border-ios-blue border-t-transparent motion-safe:animate-spin"></span>
      <div class="inline-flex p-1 bg-black/[0.05] rounded-xl text-sm">
        <button v-for="(label,i) in ['简单模式','高级模式']" :key="label" class="rounded-lg py-1.5 px-4" :class="advanced===!!i?'bg-white text-ios-blue shadow-sm font-semibold':'text-ios-secondary'" :aria-pressed="advanced===!!i" @pointerenter="i && warmEditor()" @focus="i && warmEditor()" @click="i ? openEditor('advanced') : advanced=false">{{label}}</button>
      </div>
      <button v-if="!advanced && cards.library.profiles.length" class="ios-btn-primary" @pointerenter="warmEditor" @focus="warmEditor" @click="openSimple()">＋ 新建订阅</button>
      </div>
    </div>
    <SimpleRouting v-show="!advanced" :data="cards" @subscribe="subscribe" @edit="openSimple" @warm="warmEditor"/>
    <component v-if="Editor && editor" :is="Editor" v-show="advanced" ref="advancedPage" :personal="editor"/>
  </div>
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