<template>
  <!-- One skeleton per page. The variant mirrors the layout that replaces it, so
       nothing moves when the data arrives. -->
  <div aria-hidden="true" class="animate-pulse">
    <div v-if="variant === 'table'" class="panel-card overflow-hidden">
      <div class="flex gap-6 px-5 py-3 bg-white border-b border-black/[0.08]">
        <span v-for="c in columns" :key="c" class="h-4 flex-1 flex items-center"><span class="h-2.5 w-14 rounded-full bg-black/[0.06]"></span></span>
      </div>
      <div v-for="r in rows" :key="r" class="flex items-center gap-6 px-5 border-b border-black/[0.05] last:border-b-0" :class="rowClass || 'h-[3.75rem]'">
        <span v-for="c in columns" :key="c" class="flex-1"><span class="block h-3 rounded-full bg-black/[0.05]" :class="c === 1 ? 'w-3/4' : 'w-1/2'"></span></span>
      </div>
    </div>

    <div v-else-if="variant === 'cards'" :class="['grid gap-5', gridClass]">
      <div v-for="r in rows" :key="r" class="panel-card overflow-hidden p-5 space-y-4" :class="cardClass">
        <span class="block h-4 w-2/5 rounded-full bg-black/[0.06]"></span>
        <span class="block h-3 w-3/5 rounded-full bg-black/[0.04]"></span>
        <span class="block h-3 w-full rounded-full bg-black/[0.03]"></span>
      </div>
    </div>

    <div v-else-if="variant === 'form'" class="space-y-4">
      <div v-for="r in rows" :key="r" class="space-y-2">
        <span class="block h-3 w-24 rounded-full bg-black/[0.05]"></span>
        <span class="block h-10 w-full rounded-xl bg-black/[0.03]"></span>
      </div>
    </div>

    <div v-else-if="variant === 'timeline'" :class="cardClass">
      <span class="block h-5 py-1"><span class="block h-3 w-20 rounded-full bg-black/[0.06]"></span></span>
      <div class="mt-1.5 ml-1.5 border-l-2 border-black/[0.06]">
        <div v-for="r in rows" :key="r" class="grid gap-x-4 pl-6 py-2 sm:grid-cols-[6rem_minmax(0,1fr)]">
          <span class="h-5 sm:h-6 flex items-center"><span class="h-2.5 w-16 rounded-full bg-black/[0.04]"></span></span>
          <span>
            <span class="h-6 flex items-center"><span class="h-3 w-1/3 rounded-full bg-black/[0.06]"></span></span>
            <span class="mt-0.5 h-5 flex items-center"><span class="h-2.5 w-1/4 rounded-full bg-black/[0.04]"></span></span>
          </span>
        </div>
      </div>
    </div>

    <div v-else class="divide-y divide-black/[0.06]">
      <div v-for="r in rows" :key="r" class="flex items-center justify-between gap-6" :class="rowClass || 'h-14'">
        <span class="h-3 w-1/3 rounded-full bg-black/[0.06]"></span>
        <span class="h-3 w-20 rounded-full bg-black/[0.04]"></span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
withDefaults(
  defineProps<{
    /** table: DataTable; cards: card grid; form: labelled fields; list: plain rows without a card; timeline: dated entries on a line. */
    variant?: 'table' | 'cards' | 'form' | 'list' | 'timeline';
    rows?: number;
    columns?: number;
    gridClass?: string;
    /** Give cards the height of the real ones, e.g. 'h-72'. */
    cardClass?: string;
    /** The same for table rows, e.g. 'h-24'. */
    rowClass?: string;
  }>(),
  { variant: 'list', rows: 4, columns: 5, gridClass: 'sm:grid-cols-2 xl:grid-cols-3', cardClass: '', rowClass: '' }
);
</script>
