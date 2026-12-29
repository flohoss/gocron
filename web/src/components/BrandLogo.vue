<script setup lang="ts">
withDefaults(defineProps<{ size?: 'sm' | 'md' | 'lg' }>(), { size: 'md' });
</script>

<template>
  <span class="inline-flex select-none items-center gap-2">
    <img src="/static/logo.webp" alt="" class="w-auto" :class="size === 'lg' ? 'h-24' : size === 'sm' ? 'h-8' : 'h-8 sm:h-12'" />
    <span
      class="bg-linear-to-b from-[#67d5fe] to-[#2f8dc9] bg-clip-text font-extrabold tracking-tight text-transparent"
      :class="size === 'lg' ? 'text-5xl' : size === 'sm' ? 'text-xl' : 'text-xl sm:text-3xl'"
    >
      GoCron
    </span>
  </span>
</template>
