<template>
  <div>
    <div class="hidden lg:block">
      <DataTable>
        <template #header>
          <th v-if="owner"><input type="checkbox" aria-label="选择本页全部服务器" :checked="allSelected" :disabled="!selectable.length" @change="toggleAll" /></th>
          <th>服务器</th><th>状态</th><th v-for="field in columns" :key="field.key">{{ field.label }}</th><th v-if="owner">操作</th>
        </template>
        <template #body>
          <tr v-for="row in rows" :key="row.node.id" :class="{ 'row-link': !owner }" :tabindex="owner ? undefined : 0" @click="openRow(row)" @keydown.enter.self="openRow(row)">
            <td v-if="owner"><input v-if="!row.node.deletedAt" type="checkbox" :aria-label="`选择 ${row.node.name}`" :checked="selected.includes(row.node.id)" @change="$emit('toggle', row.node.id)" /></td>
            <td><span class="mr-1.5 select-none" :title="countryTitle(row.country)">{{ row.country.flag }}</span><RouterLink :to="`/nodes/${row.node.id}`" @click.stop class="text-ios-blue font-semibold hover:underline">{{ row.node.name }}</RouterLink><p v-if="row.region" class="text-xs text-ios-secondary">{{ row.region }}</p></td>
            <td><StatusBadge :status="row.status.tone" :label="row.status.label" /><RelayCleanupBadge :node="row.node" class="ml-1.5" /><SourceAddressBadge :node="row.node" :status-key="row.status.key" class="ml-1.5" /><p v-if="row.processingNotice" class="text-xs text-ios-orange">{{ row.processingNotice }}</p></td>
            <td v-for="field in visibleFields(row)" :key="field.key" class="text-xs font-mono tabular-nums whitespace-nowrap" :class="field.warning ? 'text-ios-orange' : 'text-ios-secondary'">
              <TrafficValue v-if="field.key === 'today' || field.key === 'month'" :bytes="field.bytes" /><span v-else>{{ field.value }}</span>
            </td>
            <td v-if="owner" class="whitespace-nowrap">
              <ServerRowMenu :node="row.node" compact @install="$emit('install', row.node)" @delete="$emit('delete', row.node)" />
            </td>
          </tr>
        </template>
      </DataTable>
    </div>
    <div class="space-y-4 lg:hidden">
      <article v-for="row in rows" :key="row.node.id" class="panel-card p-4 space-y-3" :class="{ 'row-link': !owner }" @click="openRow(row)">
        <div class="flex items-center gap-3">
          <input v-if="owner && !row.node.deletedAt" type="checkbox" :aria-label="`选择 ${row.node.name}`" :checked="selected.includes(row.node.id)" @change="$emit('toggle', row.node.id)" />
          <span class="select-none" :title="countryTitle(row.country)">{{ row.country.flag }}</span>
          <RouterLink :to="`/nodes/${row.node.id}`" @click.stop class="text-ios-blue font-semibold flex-1">{{ row.node.name }}</RouterLink>
          <StatusBadge :status="row.status.tone" :label="row.status.label" /><RelayCleanupBadge :node="row.node" class="ml-1.5" /><SourceAddressBadge :node="row.node" :status-key="row.status.key" class="ml-1.5" />
        </div>
        <p v-if="row.region" class="text-xs text-ios-secondary">{{ row.region }}</p>
        <dl class="grid grid-cols-2 gap-3 text-sm">
          <div v-for="field in visibleFields(row)" :key="field.key" class="min-w-0">
            <dt class="text-xs text-ios-tertiary">{{ field.label }}</dt>
            <dd class="font-mono tabular-nums break-words" :class="field.warning ? 'text-ios-orange' : 'text-ios-label'">
              <TrafficValue v-if="field.key === 'today' || field.key === 'month'" :bytes="field.bytes" /><span v-else>{{ field.value }}</span>
            </dd>
          </div>
        </dl>
        <ServerRowMenu v-if="owner" :node="row.node" @install="$emit('install', row.node)" @delete="$emit('delete', row.node)" />
      </article>
    </div>
  </div>
</template>
<script setup lang="ts">
import { computed } from 'vue';
import { useRouter } from 'vue-router';
import type { NodeView } from '../api';
import type { ServerField, ServerRow } from './serverListModel';
import { countryTitle } from '../nodeMeta';
import DataTable from '../../../components/DataTable.vue';
import StatusBadge from '../../../components/StatusBadge.vue';
import RelayCleanupBadge from './RelayCleanupBadge.vue';
import SourceAddressBadge from './SourceAddressBadge.vue';
import TrafficValue from '../../../components/TrafficValue.vue';
import ServerRowMenu from './ServerRowMenu.vue';
const props = defineProps<{ rows: ServerRow[]; columns: ServerField[]; owner: boolean; selected: string[] }>();
const emit = defineEmits<{ toggle: [id: string]; install: [node: NodeView]; delete: [node: NodeView] }>();
const router = useRouter();
function openRow(row: ServerRow) { if (!props.owner) void router.push(`/nodes/${row.node.id}`); }
const selectable = computed(() => props.rows.filter(row => !row.node.deletedAt));
const allSelected = computed(() => selectable.value.length > 0 && selectable.value.every(row => props.selected.includes(row.node.id)));
function visibleFields(row: ServerRow) { return row.fields.filter(field => props.columns.some(column => column.key === field.key)); }
function toggleAll() {
  const remove = allSelected.value;
  for (const row of selectable.value) if (props.selected.includes(row.node.id) === remove) emit('toggle', row.node.id);
}
</script>
