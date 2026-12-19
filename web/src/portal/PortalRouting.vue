<script setup lang="ts">
import SimpleRouting from './SimpleRouting.vue';
import { ref, nextTick, shallowRef } from 'vue';
import { allowPreload } from '../app/preload';
import { showToast } from '../app/api';
import { portalAPI, type RoutingCards } from './api';
import { personalEditor, type PersonalEditor } from './personalEditor';

const loadEditor = () => import('../modules/routing/pages/ClientPolicyPage.vue');
type EditorComponent = Awaited<ReturnType<typeof loadEditor>>['default'];
const props = defineProps<{ data?: RoutingCards }>();
const emit = defineEmits<{ subscribe: [id: string] }>();
const advanced = ref(false);
const editor = shallowRef<PersonalEditor>();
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
  if (opening.value || !props.data) return;
  opening.value = true;
  try {
    if (!Editor.value) {
      const [component, defaults] = await prepareEditor();
      editor.value = personalEditor(Object.assign(props.data, defaults), id => emit('subscribe', id));
      Editor.value = component.default;
    }
    await nextTick();
    if (!advancedPage.value) return;
    if (mode === 'advanced') advanced.value = true;
    else await advancedPage.value.openPersonal(id);
  } catch (error) { showToast((error as Error).message, 'error'); }
  finally { opening.value = false; }
}
function edit(id?: string) {
  if (advanced.value) void advancedPage.value?.openPersonal(id, false);
  else void openEditor('simple', id);
}
</script>
<template>
  <div class="space-y-4" :aria-busy="opening" :class="{ 'cursor-progress': opening }">
    <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
      <div class="flex items-center gap-2">
        <h1 class="font-bold text-xl">我的订阅</h1>
        <span v-if="opening" role="status" aria-label="加载编辑器" class="w-4 h-4 rounded-full border-2 border-ios-blue border-t-transparent motion-safe:animate-spin"></span>
      </div>
      <div v-if="data" class="flex items-center justify-between gap-2 sm:gap-3">
        <div role="group" aria-label="分流模式" class="inline-grid grid-cols-2 h-9 p-1 bg-black/[0.05] rounded-xl text-sm">
          <button v-for="(label,i) in ['简单模式','高级模式']" :key="label" type="button"
            class="rounded-lg px-2 sm:px-4 whitespace-nowrap"
            :class="advanced===!!i ? 'bg-white text-ios-blue shadow-sm font-semibold' : 'text-ios-secondary'"
            :aria-pressed="advanced===!!i" @pointerenter="i && warmEditor()" @focus="i && warmEditor()"
            @click="i ? openEditor('advanced') : advanced=false">{{ label }}</button>
        </div>
        <button type="button" class="ios-btn-primary" :disabled="opening" @pointerenter="warmEditor" @focus="warmEditor"
          @click="edit()">
          <svg aria-hidden="true" class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-width="2" d="M12 4v16m8-8H4" />
          </svg>
          新建订阅
        </button>
      </div>
    </div>
    <section aria-label="订阅列表" class="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
      <slot/>
      <SimpleRouting v-if="data" :data="data" :advanced="advanced" @subscribe="emit('subscribe', $event)"
        @edit="edit" @warm="warmEditor" @copy="advancedPage?.copyPersonal($event)"/>
    </section>
    <component v-if="Editor && editor" :is="Editor" ref="advancedPage" :personal="editor"/>
  </div>
</template>
