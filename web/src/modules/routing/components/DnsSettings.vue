<script setup lang="ts">
import { computed, ref } from 'vue';
import type { ClientPolicyConfig, RuleTemplateDNS } from '../api';

const props = defineProps<{ extra: ClientPolicyConfig['extra']; defaults: RuleTemplateDNS }>();
const emit = defineEmits<{ change: [] }>();
const dns = computed(() => props.extra.dns);
const domesticDefault = computed({
  get: () => !!dns.value.domesticDefault,
  set: value => { dns.value.domesticDefault = value; }
});
const expanded = ref(false);
const modes = [
  { id: 'smart', label: '智能分流' },
  { id: 'remote', label: '隐私优先' },
  { id: 'custom', label: '自定义' }
] as const;
type Mode = typeof modes[number]['id'];
const mode = computed(() => dns.value.splitMode || 'custom');
const drafts = new Map<Mode, RuleTemplateDNS>();
function switchMode(next: Mode) {
  if (mode.value === next) return;
  drafts.set(mode.value, dns.value);
  const saved = drafts.get(next);
  if (saved) props.extra.dns = saved;
  else {
    const copy: RuleTemplateDNS = JSON.parse(JSON.stringify(next === 'custom' ? dns.value : props.defaults));
    if (next === 'custom') {
      if (mode.value === 'remote') delete copy.directNameservers;
      delete copy.splitMode;
      delete copy.domesticDefault;
    } else copy.splitMode = next;
    props.extra.dns = copy;
  }
  expanded.value = next === 'custom';
  emit('change');
}

const ali = 'https://223.5.5.5/dns-query';
const cloud = 'https://1.1.1.1/dns-query';
const google = 'https://8.8.8.8/dns-query';
const local = [
  { name: '阿里 DoH', urls: [ali] },
  { name: '腾讯 DoH', urls: ['https://doh.pub/dns-query'] },
  { name: '阿里 + 腾讯', urls: [ali, 'https://doh.pub/dns-query'] }
];
const remote = [
  { name: 'Cloudflare + Google', urls: [cloud, google] },
  { name: 'Cloudflare DoH', urls: [cloud] },
  { name: 'Google DoH', urls: [google] }
];
const fields = [
  { key: 'directNameservers', title: '国内 DNS', options: local },
  { key: 'nameservers', title: '国外 DNS', options: remote },
  { key: 'proxyServerNameservers', title: '节点 DNS', options: [...local, ...remote] }
] as const;
type Field = typeof fields[number];
function selected(field: Field) {
  return field.options.findIndex(option => option.urls.join() === dns.value[field.key]?.join());
}
function selectServer(field: Field, event: Event) {
  const index = Number((event.target as HTMLSelectElement).value);
  if (index === -1) { expanded.value = true; return; }
  dns.value[field.key] = [...field.options[index].urls];
  emit('change');
}
const switches = computed(() => [
  { id: 'rules', label: 'DNS 遵循分流规则', enabled: !!dns.value.respectRules },
  { id: 'fake', label: 'Fake-IP', enabled: dns.value.enhancedMode === 'fake-ip' },
  { id: 'ipv6', label: 'IPv6', enabled: props.extra.ipv6 }
]);
function toggle(id: string) {
  if (id === 'rules') {
    dns.value.respectRules = !dns.value.respectRules;
    if (dns.value.respectRules && !dns.value.proxyServerNameservers?.length)
      dns.value.proxyServerNameservers = [ali];
  } else if (id === 'fake') {
    dns.value.enhancedMode = dns.value.enhancedMode === 'fake-ip' ? 'redir-host' : 'fake-ip';
  } else props.extra.ipv6 = !props.extra.ipv6;
  emit('change');
}
</script>

<template>
  <div class="space-y-4">
    <header class="flex items-center justify-between">
      <h3 class="text-base font-semibold">DNS 分流</h3>
      <button type="button" class="switch" role="switch" aria-label="启用 DNS" :aria-checked="dns.enable"
        @click="dns.enable = !dns.enable; emit('change')"></button>
    </header>
    <template v-if="dns.enable">
      <div class="grid grid-cols-3 gap-2" role="group" aria-label="DNS 分流模式">
        <button v-for="m in modes" :key="m.id" type="button" :aria-pressed="mode === m.id"
          class="rounded-xl border py-3 text-sm font-medium transition-colors"
          :class="mode === m.id ? 'bg-blue-50 border-blue-300 text-ios-blue' : 'border-black/10 hover:bg-black/[.03]'"
          @click="switchMode(m.id)">{{ m.label }}</button>
      </div>
      <section v-if="mode !== 'custom'" class="panel-card grid gap-4 p-5 sm:grid-cols-2">
        <label v-for="field in fields.filter(f => mode === 'smart' || f.key !== 'directNameservers')" :key="field.key"
          class="min-w-0 space-y-2 text-sm font-medium">
          <span>{{ field.title }}</span>
          <select class="form-input-base w-full font-normal" :value="selected(field)" @change="selectServer(field, $event)">
            <option v-for="(opt, i) in field.options" :key="opt.name" :value="i">{{ opt.name }}</option>
            <option v-if="selected(field) === -1" :value="-1">自定义</option>
          </select>
        </label>
        <label v-if="mode === 'smart'" class="space-y-2 text-sm font-medium">
          <span>未匹配域名</span>
          <select v-model="domesticDefault" class="form-input-base w-full font-normal" @change="emit('change')">
            <option :value="false">国外 DNS</option>
            <option :value="true">国内 DNS</option>
          </select>
        </label>
      </section>
      <section class="panel-card px-5 divide-y divide-black/5">
        <button v-for="item in switches" :key="item.id" type="button" role="switch" :aria-checked="item.enabled"
          :disabled="item.id === 'rules' && mode === 'remote'" class="flex w-full items-center justify-between py-3.5 text-sm font-medium"
          @click="toggle(item.id)">
          {{ item.label }}<span class="switch" :aria-checked="item.enabled" aria-hidden="true"></span>
        </button>
      </section>
      <details class="panel-card px-5" :open="expanded" @toggle="expanded = ($event.target as HTMLDetailsElement).open">
        <summary class="cursor-pointer py-4 text-sm font-semibold">高级设置</summary>
        <div class="space-y-4 pb-4"><slot /></div>
      </details>
    </template>
  </div>
</template>

<style scoped>
.switch { display: inline-flex; padding: 3px; width: 42px; height: 24px; border-radius: 99px; background: #d1d5db; transition: background .15s; }
.switch::after { content: ''; width: 18px; height: 18px; border-radius: 50%; background: white; box-shadow: 0 1px 3px #0002; transition: transform .15s; }
.switch[aria-checked=true] { background: #3975e6; }
.switch[aria-checked=true]::after { transform: translateX(18px); }
</style>
