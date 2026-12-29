<script setup lang="ts">
import { useEventSource, useMagicKeys } from '@vueuse/core';
import CommandWindow from '../components/utils/CommandWindow.vue';
import { computed, ref, watch, watchEffect } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { postCommand } from '../client/sdk.gen';
import { GetColor } from '../severity';
import { useCommands } from '../stores/useCommands';
import { useAuth } from '../stores/useAuth';
import { useJobs } from '../stores/useJobs';

const { responses, history, addResponse, addToHistory, clearResponses, selectedJobSlug } = useCommands();
const { canUseApp } = useAuth();
const { jobs } = useJobs();
const route = useRoute();
const router = useRouter();

const { data, close } = useEventSource(
  computed(() => (canUseApp.value ? '/api/events?stream=command' : undefined)),
  [],
  { autoReconnect: { delay: 100 } }
);
addEventListener('beforeunload', () => {
  close();
});

watch(data, () => {
  const parsedResponse = JSON.parse(data.value);
  if (!parsedResponse) return;
  addResponse(parsedResponse);
});

const command = ref('');
const historyIndex = ref(-1);
const jobOptions = computed(() => [...jobs.value.values()]);
const requestedJobSlug = computed(() => (typeof route.query.job === 'string' ? route.query.job : ''));
const appliedJobSlug = ref('');

watch(
  [requestedJobSlug, jobOptions],
  ([slug, options]) => {
    if (!slug) {
      appliedJobSlug.value = '';
      return;
    }
    if (slug === appliedJobSlug.value || options.length === 0) return;
    appliedJobSlug.value = slug;
    selectedJobSlug.value = options.some((job) => job.slug === slug) ? slug : '';
  },
  { immediate: true }
);

function updateJobQuery(event: Event) {
  const slug = (event.target as HTMLSelectElement).value;
  if (requestedJobSlug.value === slug) return;
  router.replace({ name: 'commandView', query: { ...route.query, job: slug || undefined } });
}

function executeCommand() {
  postCommand({
    body: {
      command: command.value,
      job_slug: selectedJobSlug.value ? selectedJobSlug.value : undefined,
    },
  });
  addToHistory(command.value);
  historyIndex.value = -1;
  command.value = '';
}

function navigateHistory(direction: string) {
  if (direction === 'up') {
    if (historyIndex.value < history.value.length - 1) {
      historyIndex.value++;
      command.value = history.value[history.value.length - 1 - historyIndex.value] ?? '';
    }
  } else if (direction === 'down') {
    if (historyIndex.value > 0) {
      historyIndex.value--;
      command.value = history.value[history.value.length - 1 - historyIndex.value] ?? '';
    } else {
      historyIndex.value = -1;
      command.value = '';
    }
  }
}

const { ctrl, l } = useMagicKeys();

watchEffect(() => {
  if (ctrl?.value && l?.value) clearResponses();
});
</script>

<template>
  <CommandWindow :stickToBottom="true" title="Terminal">
    <pre v-for="(response, index) in responses" :key="index" :class="GetColor(response.severity)" class="flex">
      <code>{{ response.command }}</code>
    </pre>
    <template v-slot:top>
      <div class="hidden md:flex flex-wrap items-center gap-10 text-xs">
        <div class="flex items-center gap-2">
          Press
          <kbd class="kbd kbd-xs">ctrl</kbd>
          +
          <kbd class="kbd kbd-xs">l</kbd>
          to clear terminal
        </div>
        <div class="flex items-center gap-2">
          Press
          <kbd class="kbd kbd-xs"><span class="icon-[fa7-solid--arrow-up] size-3"></span></kbd>
          or
          <kbd class="kbd kbd-xs"><span class="icon-[fa7-solid--arrow-down] size-3"></span></kbd>
          to navigate history
        </div>
      </div>
    </template>
    <template v-slot:bottom>
      <div class="grid gap-5">
        <label class="select w-full">
          <span class="icon-[fa7-solid--briefcase] size-4"></span>
          <select v-model="selectedJobSlug" @change="updateJobQuery" data-test-id="env-select" aria-label="Job environment">
            <option value="">No environment</option>
            <option v-for="job in jobOptions" :key="job.slug" :value="job.slug">{{ job.name }}</option>
          </select>
        </label>
        <label class="input w-full">
          <span class="icon-[fa7-solid--terminal] size-4"></span>
          <input
            @keydown.up.prevent="navigateHistory('up')"
            @keydown.down.prevent="navigateHistory('down')"
            @keydown.esc="command = ''"
            @keydown.enter="executeCommand"
            v-model="command"
            autofocus
            type="text"
            placeholder="Command"
          />
        </label>
      </div>
    </template>
  </CommandWindow>
</template>
