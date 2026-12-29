<script setup lang="ts">
import { onBeforeUpdate, onMounted, onUpdated, useTemplateRef } from 'vue';

const { stickToBottom = false } = defineProps<{ title?: string; stickToBottom?: boolean }>();
const emit = defineEmits<{ scroll: [event: Event] }>();

const scrollContainer = useTemplateRef('scrollContainer');

let anchor: { element: Element; offset: number } | null = null;
let pinToBottom = false;

function isAtBottom(container: HTMLElement): boolean {
  return container.scrollTop + container.clientHeight >= container.scrollHeight - 1;
}

function firstVisibleChild(container: HTMLElement): { element: Element; offset: number } | null {
  const containerTop = container.getBoundingClientRect().top;
  for (const element of container.children) {
    if (element.getAttribute('data-scroll-anchor-ignore') !== null) continue;
    const rect = element.getBoundingClientRect();
    if (rect.bottom > containerTop) {
      return { element, offset: rect.top - containerTop };
    }
  }
  return null;
}

function restoreAnchor(container: HTMLElement): void {
  if (!anchor?.element.isConnected) return;
  const offset = anchor.element.getBoundingClientRect().top - container.getBoundingClientRect().top;
  const delta = offset - anchor.offset;
  if (Math.abs(delta) > 0.5) {
    container.scrollTop += delta;
  }
}

onMounted(() => {
  const container = scrollContainer.value;
  if (container) {
    container.scrollTop = container.scrollHeight;
  }
});

onBeforeUpdate(() => {
  const container = scrollContainer.value;
  if (!container) return;
  pinToBottom = stickToBottom || isAtBottom(container);
  anchor = pinToBottom ? null : firstVisibleChild(container);
});

onUpdated(() => {
  const container = scrollContainer.value;
  if (!container) return;
  if (pinToBottom) {
    container.scrollTop = container.scrollHeight;
  } else if (anchor) {
    restoreAnchor(container);
  }
  anchor = null;
  pinToBottom = false;
});
</script>

<template>
  <div class="bg-base-300 w-full text-sm rounded-xl">
    <div class="flex justify-between gap-5 bg-base-200 rounded-t-xl padding">
      <div class="flex items-center gap-2">
        <div class="console-btn bg-error text-error hover:text-error-content"></div>
        <div class="console-btn bg-warning text-warning hover:text-warning-content"></div>
        <div class="console-btn bg-success text-success hover:text-success-content"></div>
      </div>
      <slot name="top"></slot>
      <div v-if="title" class="text-secondary font-bold truncate max-w-full">{{ title }}</div>
    </div>
    <div
      ref="scrollContainer"
      data-test-id="command-scroll"
      class="flex flex-col h-[calc(100vh-13rem)] md:h-[calc(100vh-15rem)] lg:h-[calc(100vh-19rem)] overflow-scroll overscroll-none p-4"
      @scroll="emit('scroll', $event)"
    >
      <slot></slot>
      <div class="my-5"></div>
      <div class="mt-auto">
        <slot name="bottom"></slot>
      </div>
    </div>
  </div>
</template>
