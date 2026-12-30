<template>
  <div class="divide-y divide-black/[0.05]">
    <ErrorState v-if="error" class="mx-6" :message="error" @retry="load" />
    <template v-else-if="ready">
      <button v-for="row in rows" :key="row.label" type="button" class="flex min-h-[3.25rem] w-full items-center gap-3 px-6 py-2 text-left text-sm hover:bg-black/[0.02]" @click="open = true">
        <span class="shrink-0 text-ios-label">{{ row.label }}</span>
        <span class="ml-auto min-w-0 truncate" :class="row.warn ? 'text-ios-orange' : 'text-ios-secondary'">{{ row.value }}</span>
        <svg class="h-4 w-4 shrink-0 text-ios-tertiary" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7" /></svg>
      </button>
    </template>
    <SettingsDrawer v-model="open" title="通知设置" :panels="panels" />
  </div>
</template>

<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { computed, onMounted, ref, watch } from 'vue';
import { notificationsAPI, type NotificationChannel, type NotificationRule } from '../notificationsApi';
import ErrorState from '../../../components/ErrorState.vue';
import SettingsDrawer from '../../../components/SettingsDrawer.vue';
import NotificationSettings from './NotificationSettings.vue';

// Tells the settings page that the first read has answered or failed.
const emit = defineEmits<{ (e: 'settled'): void }>();
const panels = [NotificationSettings];
const rules = ref<NotificationRule[]>([]), channels = ref<NotificationChannel[]>([]), ready = ref(false), error = ref(''), open = ref(false);
const rows = computed(() => {
  const failed = channels.value.filter(channel => channel.enabled && channel.lastResultCode);
  return [
    { label: '通知规则', value: `${rules.value.length} 条，已开 ${rules.value.filter(rule => rule.enabled).length} 条`, warn: false },
    { label: '通知渠道', value: failed.length ? `${failed.map(channel => channel.name).join('、')} 最近投递失败` : channels.value.map(channel => channel.name).join('、') || '还没有渠道', warn: failed.length > 0 }
  ];
});
async function load() {
  try { [rules.value, channels.value] = await Promise.all([notificationsAPI.rules(), notificationsAPI.channels()]); ready.value = true; error.value = ''; }
  catch (e) { error.value = (e as Error).message; }
  finally { emit('settled'); }
}
// The drawer edits the same rules and channels, so the summary is read again when it closes.
watch(open, value => { if (!value) void load(); });
onMounted(() => instantLoad(load));
</script>
