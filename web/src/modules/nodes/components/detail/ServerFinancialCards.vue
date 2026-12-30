<template>
  <!-- The "费用" group of the basic information card. -->
  <div class="min-w-0">
    <h2 class="text-sm font-semibold text-ios-secondary mb-1">费用</h2>
    <dl class="divide-y divide-black/[0.05] text-xs tabular-nums">
      <div class="flex items-baseline justify-between gap-3 py-2">
        <dt class="text-ios-secondary shrink-0">节点价格</dt>
        <dd class="text-sm font-medium text-ios-label text-right">
          <template v-if="priceInfo">{{ priceInfo.symbol }}{{ priceInfo.price }}<template v-if="priceInfo.cycle"> / {{ priceInfo.cycle }}</template></template>
          <span v-else class="text-ios-tertiary font-normal">未设置</span>
        </dd>
      </div>
      <!-- A monthly price already is the monthly cost. -->
      <div v-if="monthly && priceInfo?.cycle !== '月'" class="flex items-baseline justify-between gap-3 py-2">
        <dt class="text-ios-secondary shrink-0">月均支出</dt>
        <dd class="text-sm font-medium text-ios-label text-right">{{ monthly.symbol }}{{ monthly.value }} / 月</dd>
      </div>
      <div class="flex items-baseline justify-between gap-3 py-2">
        <dt class="text-ios-secondary shrink-0">剩余时间</dt>
        <dd class="text-sm font-medium text-right" :class="remainingColor">
          <span v-if="remaining.days === null" class="text-ios-tertiary font-normal">—</span>
          <template v-else-if="remaining.days === 0">今日到期</template>
          <template v-else>{{ remaining.days < 0 ? `已逾期 ${-remaining.days}` : remaining.days }} 天</template>
        </dd>
      </div>
      <div v-if="remaining.days !== null" class="flex items-baseline justify-between gap-3 py-2">
        <dt class="text-ios-secondary shrink-0">到期</dt>
        <dd class="text-sm font-medium text-ios-label text-right">{{ meta.renewDate?.slice(0, 10) }}</dd>
      </div>
      <div class="flex items-baseline justify-between gap-3 py-2">
        <dt class="text-ios-secondary shrink-0">剩余价值</dt>
        <dd class="relative flex flex-wrap items-baseline justify-end gap-x-2 text-sm font-medium text-ios-label text-right">
          <!-- In the row itself: the card keeps its height when the rates cannot be read. -->
          <details v-if="residualError" role="alert" class="text-xs font-normal text-ios-red">
            <summary class="cursor-pointer list-none underline decoration-dotted underline-offset-4">汇率读取失败</summary>
            <p class="absolute right-0 bottom-full z-10 mb-1 w-60 rounded-xl border border-black/[0.06] bg-white p-3 text-left text-ios-secondary shadow-lg break-words">未换算成 {{ displayCurrency }}：{{ residualError }}</p>
          </details>
          <span v-if="residual" :title="residual.original">{{ residual.symbol }}{{ residual.value }}</span>
          <span v-else class="text-ios-tertiary font-normal">—</span>
        </dd>
      </div>
    </dl>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import {
  type NodeMeta,
  parseRenewPrice,
  calculateRemainingDays,
  calculateMonthlyExpenditure,
  calculateResidualValue,
  CURRENCY_SYMBOLS
} from '../../nodeMeta';
import type { ExchangeRates } from '../../../dashboard/api';
import { APIError } from '../../../../app/apiClient';
import { convertAmount, displayCurrency, loadExchangeRates, todaysExchangeRates } from '../../../dashboard/financeDisplay';

const props = defineProps<{ meta: NodeMeta }>();

const priceInfo = computed(() => {
  const parsed = parseRenewPrice(props.meta.renewPrice, props.meta.renewCurrency, props.meta.renewCycle);
  if (!parsed.price) return null;
  const symbol = CURRENCY_SYMBOLS[parsed.currency] || parsed.currency;
  return {
    symbol,
    price: parsed.price,
    cycle: parsed.cycle ? parsed.cycle.replace(/^\//, '') : ''
  };
});

const monthly = computed(() => calculateMonthlyExpenditure(props.meta));
const remaining = computed(() => calculateRemainingDays(props.meta.renewDate));
// Coloured only once the renewal needs attention, like the server list.
const remainingColor = computed(() => {
  const days = remaining.value.days;
  if (days === null || days > (props.meta.renewNoticeDays ?? 7)) return 'text-ios-label';
  return days < 0 ? 'text-ios-red' : 'text-ios-orange';
});
// The remaining value is shown in the currency picked on the dashboard, with
// the amount in the server's own currency on hover. When it cannot be
// converted, the own-currency amount is shown together with the reason.
const rates = ref<ExchangeRates | null>(todaysExchangeRates());
const ratesError = ref('');
onMounted(async () => {
  if (rates.value) return;
  try {
    rates.value = await loadExchangeRates();
  } catch (e) {
    ratesError.value = e instanceof APIError ? `读取汇率失败（HTTP ${e.status}）：${e.message}` : (e as Error).message;
  }
});
const converted = computed(() => {
  const own = calculateResidualValue(props.meta);
  if (!own) return { value: null, error: '' };
  const original = `${own.symbol}${own.value} ${own.currency}`;
  const target = displayCurrency.value;
  const show = (amount: number) => ({ symbol: CURRENCY_SYMBOLS[target] || target, value: amount.toFixed(2), currency: target, original: `按原币种：${original}` });
  if (own.currency === target) return { value: { ...show(Number(own.value)), original: '' }, error: '' };
  const unconverted = { symbol: own.symbol, value: own.value, currency: own.currency, original: '' };
  if (ratesError.value) return { value: unconverted, error: ratesError.value };
  if (!rates.value) return { value: null, error: '' };
  try {
    return { value: show(convertAmount(Number(own.value), own.currency, target, rates.value)), error: '' };
  } catch (e) {
    return { value: unconverted, error: (e as Error).message };
  }
});
const residual = computed(() => converted.value.value);
const residualError = computed(() => converted.value.error);
</script>
