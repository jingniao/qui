<template>
  <!-- Same places and heights as UserPanel. -->
  <div aria-hidden="true" class="animate-pulse">
    <div class="flex items-center gap-3.5">
      <span class="h-12 w-12 shrink-0 rounded-full bg-black/[0.05]"></span>
      <div class="flex-1 space-y-2.5"><span class="block h-4 w-28 rounded-full bg-black/[0.06]"></span><span class="block h-3 w-20 rounded-full bg-black/[0.04]"></span></div>
      <div class="flex flex-col items-end gap-2.5"><span class="block h-5 w-28 rounded-full bg-black/[0.06]"></span><span class="block h-3 w-24 rounded-full bg-black/[0.04]"></span></div>
    </div>
    <div class="mt-5 grid grid-cols-1 gap-5 md:grid-cols-[minmax(0,1fr)_14.5rem] lg:grid-cols-1 xl:grid-cols-[minmax(0,1fr)_14.5rem]">
      <div class="flex h-[29.0625rem] flex-col items-center rounded-2xl bg-ios-bg p-5">
        <span class="h-[2.5625rem] w-full rounded-xl bg-black/[0.04]"></span>
        <span class="mt-12 h-52 w-52 rounded-2xl bg-black/[0.05]"></span>
        <span class="mt-3.5 h-10 w-full rounded-xl bg-black/[0.04]"></span>
        <span class="mt-2.5 h-9 w-full rounded-xl bg-black/[0.06]"></span>
        <span class="mt-3 h-4 w-20 rounded-full bg-black/[0.04]"></span>
      </div>
      <div class="grid content-start gap-4">
        <div v-for="group in 2" :key="group"><span class="mb-2 block h-4 w-24 rounded-full bg-black/[0.04]"></span><div class="grid grid-cols-3 gap-2"><span v-for="button in 3" :key="button" class="h-9 rounded-xl bg-black/[0.04]"></span></div></div>
        <div class="h-20 rounded-xl bg-black/[0.03]"></div>
        <div class="grid gap-2"><span v-for="button in 3" :key="button" class="h-9 rounded-xl bg-black/[0.04]"></span></div>
      </div>
    </div>
    <div class="mt-5">
      <div v-for="row in 7" :key="row" class="flex h-[3.0625rem] items-center justify-between border-t border-black/[0.06] first:h-12 first:border-t-0"><span class="h-3 w-24 rounded-full bg-black/[0.05]"></span><span class="h-3 w-12 rounded-full bg-black/[0.04]"></span></div>
    </div>
  </div>
</template>
