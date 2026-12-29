<script setup lang="ts">
import { RouterView, useRoute, useRouter } from 'vue-router';
import AppHeader from './components/AppHeader.vue';
import { useJobs } from './stores/useJobs';
import { useAuth } from './stores/useAuth';
import { useEventSource } from '@vueuse/core';
import { computed, onMounted, watch } from 'vue';

const route = useRoute();
const router = useRouter();
const { parseEventInfo, fetchJobs } = useJobs();
const { fetchCurrentUser, canUseApp } = useAuth();

const isLoginRoute = computed(() => route.name === 'loginView');

onMounted(async () => {
  await fetchCurrentUser();
  if (canUseApp.value) await fetchJobs();
});

const streamUrl = computed(() => (canUseApp.value ? '/api/events?stream=status' : undefined));

const { data, close } = useEventSource(streamUrl, [], {
  autoReconnect: { delay: 100 },
});
addEventListener('beforeunload', () => {
  close();
});
watch(
  () => data.value,
  (info) => parseEventInfo(info, () => router.push('/'))
);
</script>

<template>
  <div v-if="isLoginRoute" class="min-h-dvh">
    <RouterView v-slot="{ Component }">
      <Transition mode="out-in">
        <component :is="Component" />
      </Transition>
    </RouterView>
  </div>
  <div v-else class="container flex h-dvh flex-col pb-2 md:pb-4 lg:pb-6">
    <AppHeader />
    <main class="flex min-h-0 flex-1 flex-col">
      <RouterView v-slot="{ Component }">
        <Transition mode="out-in">
          <component :is="Component" />
        </Transition>
      </RouterView>
    </main>
  </div>
</template>

<style>
.v-enter-active,
.v-leave-active {
  transition: opacity 0.1s ease-out;
}

.v-enter-from,
.v-leave-to {
  opacity: 0;
}
</style>
