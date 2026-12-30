<template>
  <section class="panel-card divide-y divide-black/[0.05]">
    <LabelHelp class="px-6 pb-2 pt-4" help="新服务器安装 Agent 时，用面板地址和 Web 端口下载面板证书并登记，之后用 Agent gRPC 地址和端口连接面板。这里的修改只影响之后生成的安装命令，不改动已有服务器。">
      <h3 class="text-base font-semibold leading-normal">节点安装连接地址</h3>
    </LabelHelp>
    <ErrorState v-if="error" class="mx-6" :message="error" @retry="load" />
    <template v-else-if="saved">
      <SettingRow v-slot="{ id }" label="面板地址" help="填服务器能访问到的公网域名或 IPv4，不含协议和端口。留空则使用浏览器当前访问面板的地址。"><input :id="id" v-model.trim="form.host" maxlength="253" placeholder="跟随浏览器地址" class="form-input-base min-w-0 !w-52" /></SettingRow>
      <SettingRow v-slot="{ id }" label="面板 Web 端口" help="面板自己的 HTTPS 端口，不是 Agent 的 gRPC 端口。"><input :id="id" v-model.number="form.httpPort" type="number" min="1" max="65535" placeholder="例如 22550" class="form-input-base min-w-0 !w-52" /></SettingRow>
      <SettingRow v-slot="{ id }" label="Agent gRPC 地址" help="只有面板 Web 在 CDN 或反向代理后面、gRPC 单独暴露时才需要填。地址必须被面板证书覆盖，且不能经过终止 TLS 的代理。"><input :id="id" v-model.trim="form.grpcHost" maxlength="253" placeholder="与面板地址相同" class="form-input-base min-w-0 !w-52" /></SettingRow>
      <SettingRow v-slot="{ id }" label="Agent gRPC 端口"><input :id="id" v-model.number="form.grpcPort" type="number" min="1" max="65535" placeholder="面板实际监听端口" class="form-input-base min-w-0 !w-52" /></SettingRow>
      <SettingSave :dirty="dirty" :saving="saving" :error="formError" @save="save" @reset="fill(saved)" />
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue';
import { showToast } from '../../../app/api';
import { APIError } from '../../../app/apiClient';
import { clearInstallEndpointCache } from '../../nodes/installEndpoint';
import { settingsAPI, type InstallEndpoint } from '../settingsApi';
import ErrorState from '../../../components/ErrorState.vue';
import LabelHelp from '../../../components/LabelHelp.vue';
import SettingRow from '../../../components/SettingRow.vue';
import SettingSave from '../../../components/SettingSave.vue';

// The panel address a new node uses for one-click Agent installation. It is
// edited once here instead of per server in the install dialogs.
const emit = defineEmits<{ (e: 'settled'): void }>();
const saved = ref<InstallEndpoint | null>(null), saving = ref(false), error = ref(''), formError = ref('');
// The API uses 0 for "no port saved" and the input has to show that as an empty
// field with its placeholder: a 0 in a number input reads as a real port that
// fails validation. The form therefore keeps '' and the helpers below translate
// at the API boundary.
const form = reactive<{ host: string; httpPort: number | ''; grpcHost: string; grpcPort: number | '' }>({ host: '', httpPort: '', grpcHost: '', grpcPort: '' });
function portInput(port: number): number | '' { return port >= 1 ? port : ''; }
function inputs(value: InstallEndpoint) {
  return { host: value.host, httpPort: portInput(value.httpPort), grpcHost: value.grpcHost ?? '', grpcPort: portInput(value.grpcPort ?? 0) };
}
const dirty = computed(() => !!saved.value && JSON.stringify(form) !== JSON.stringify(inputs(saved.value)));
function fill(value: InstallEndpoint) { saved.value = value; Object.assign(form, inputs(value)); formError.value = ''; }
async function load() {
  try { fill(await settingsAPI.installEndpoint()); error.value = ''; }
  catch (e) { error.value = (e as Error).message; }
  finally { emit('settled'); }
}
async function save() {
  if (saving.value || !saved.value) return;
  const host = form.host.trim(), grpcHost = form.grpcHost.trim();
  // An empty field and a cleared number input both mean "未设置" (0 on the wire).
  const port = (value: number | '') => value === '' ? 0 : Math.trunc(Number(value));
  const rawHTTP = port(form.httpPort), rawGRPC = port(form.grpcPort);
  const httpPort = Number.isFinite(rawHTTP) ? rawHTTP : 0, grpcPort = Number.isFinite(rawGRPC) ? rawGRPC : 0;
  // Mirrors the server's and the installer's rule: a DNS name or IPv4 literal
  // without scheme or port, and each port or nothing.
  if (host && !/^[A-Za-z0-9.-]+$/.test(host)) { formError.value = '面板地址只能是域名或 IPv4（字母、数字、点、连字符，不含端口或协议）。'; return; }
  if (grpcHost && !/^[A-Za-z0-9.-]+$/.test(grpcHost)) { formError.value = 'Agent gRPC 地址只能是域名或 IPv4（字母、数字、点、连字符，不含端口或协议）。'; return; }
  if (httpPort !== 0 && (httpPort < 1 || httpPort > 65535)) { formError.value = '面板 Web 端口须为 1～65535 的整数；留空表示未设置。'; return; }
  if (grpcPort !== 0 && (grpcPort < 1 || grpcPort > 65535)) { formError.value = 'Agent gRPC 端口须为 1～65535 的整数；留空表示用面板实际监听端口。'; return; }
  if (httpPort !== 0 && httpPort === grpcPort) { formError.value = '面板 Web 端口与 Agent gRPC 端口不能相同：面板的两个监听不能共用一个端口。'; return; }
  saving.value = true; formError.value = '';
  try {
    fill(await settingsAPI.saveInstallEndpoint(host, httpPort, grpcHost, grpcPort, saved.value.revision));
    // Other install dialogs read this once per page load; drop that copy so the
    // next dialog uses the value just saved.
    clearInstallEndpointCache();
    showToast('安装连接地址已保存');
  } catch (e) {
    // A stale revision means another session saved meanwhile: re-read and let
    // the Owner confirm against the current value.
    if (e instanceof APIError && e.status === 409) {
      showToast('安装连接地址已在其他页面修改，已刷新为最新值，请核对后重试', 'error');
      await load();
    } else formError.value = (e as Error).message;
  } finally { saving.value = false; }
}
onMounted(load);
</script>
