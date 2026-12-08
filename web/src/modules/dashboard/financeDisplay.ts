import { ref, watch } from 'vue';
import { dashboardAPI, type ExchangeRates } from './api';
import { CURRENCY_SYMBOLS } from '../nodes/nodeMeta';
import { authState } from '../../app/auth';

const CURRENCY_KEY = 'qui_display_currency';
const storedCurrency = localStorage.getItem(CURRENCY_KEY) ?? '';

/**
 * The currency picked on the dashboard value card. Server detail pages show the
 * remaining value in it too. Kept per browser, CNY until the Owner picks one.
 */
export const displayCurrency = ref(storedCurrency in CURRENCY_SYMBOLS ? storedCurrency : 'CNY');
watch(displayCurrency, code => localStorage.setItem(CURRENCY_KEY, code));

/** The panel-timezone date financial data is cached for. */
export function financeDay(): string {
  return new Intl.DateTimeFormat('en-CA', { timeZone: authState.timezone || undefined, dateStyle: 'short' }).format(new Date());
}

// Rates are read at most once per panel-timezone day and kept in memory across
// in-app navigation; a failed read is not cached, so the next call retries.
let cachedRates: { day: string; value: ExchangeRates } | null = null;

export function todaysExchangeRates(): ExchangeRates | null {
  return cachedRates?.day === financeDay() ? cachedRates.value : null;
}

export async function loadExchangeRates(): Promise<ExchangeRates> {
  const today = todaysExchangeRates();
  if (today) return today;
  const day = financeDay();
  const value = await dashboardAPI.exchangeRates();
  cachedRates = { day, value };
  return value;
}

/** `amount` in `from` converted to `to`: amount ÷ rate(from) × rate(to). */
export function convertAmount(amount: number, from: string, to: string, rates: ExchangeRates): number {
  if (!(rates.rates[from] > 0) || !(rates.rates[to] > 0)) throw new Error(`未取得 ${rates.rates[from] > 0 ? to : from} 汇率，无法换算`);
  return amount / rates.rates[from] * rates.rates[to];
}
