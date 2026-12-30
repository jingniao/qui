<template>
  <div class="divide-y divide-black/[0.05]">
    <ErrorState v-if="error" class="mx-6" :message="error" @retry="load" />
    <template v-else-if="info">
      <SettingRow label="Web / API 监听" :value="info.network.httpAddress" help="监听地址和 TLS 只能在服务器的配置文件里修改，改完要重启面板服务。" />
      <SettingRow label="节点控制监听" :value="info.network.grpcAddress" />
      <SettingRow label="运行模式" :value="`${info.network.development ? '本地开发' : '生产'}，${info.network.tlsEnabled ? `TLS 最低 ${info.network.minimumTLS}` : '未启用 TLS'}`" />
      <SettingRow label="面板证书" :value="certificate.text" :warn="certificate.warn" help="读取配置指定的证书文件。替换文件后需要重启面板才会生效。" />
      <SettingRow label="启动时间" :value="formatTime(info.startedAt)" />
      <SettingRow label="数据库" :value="`${formatBytes(info.databaseBytes, 1, 'MiB')} · SQLite ${info.sqliteVersion} / ${info.journalMode}`" help="只统计数据库主文件，不含 WAL。" />
      <SettingRow label="最新迁移" :value="info.migration || '暂无'" />
      <SettingRow label="运行环境" :value="`${info.os} / ${info.arch} · ${info.goVersion}`" />
    </template>
  </div>
</template>

<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { computed, onMounted, ref } from 'vue';
import { formatBytes } from '../../../app/bytes';
import { formatTime } from '../../../app/auth';
import { settingsAPI, type RuntimeInfo } from '../settingsApi';
import ErrorState from '../../../components/ErrorState.vue';
import SettingRow from '../../../components/SettingRow.vue';

// Tells the settings page that the first read has answered or failed.
const emit = defineEmits<{ (e: 'settled'): void }>();
const info = ref<RuntimeInfo | null>(null), error = ref('');
const certificate = computed(() => {
  const network = info.value!.network, file = network.certificate;
  if (!file.available) return { text: '尚未取得', warn: file.configured };
  if (file.validNow) return { text: `${formatTime(file.notAfter || '')} 到期`, warn: false };
  return { text: `不在有效期内（${formatTime(file.notBefore || '')} 至 ${formatTime(file.notAfter || '')}）`, warn: true };
});
async function load() {
  try { info.value = await settingsAPI.runtime(); error.value = ''; }
  catch (e) { error.value = (e as Error).message; }
  finally { emit('settled'); }
}
onMounted(() => instantLoad(load));
</script>
