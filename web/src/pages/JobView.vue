<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue';
import { useJobs } from '../stores/useJobs';
import CommandWindow from '../components/utils/CommandWindow.vue';
import { GetColor, Severity } from '../severity';
import { Status } from '../status';

const LOAD_OLDER_THRESHOLD_PX = 80;
const LOAD_OLDER_DELAY_MS = 200;

const { jobs, loading, hasMoreRuns, currentJob, fetchJob, fetchOlderRuns } = useJobs();

const inTopZone = ref(false);
let triggerTimer: ReturnType<typeof setTimeout> | null = null;

function clearTrigger() {
  if (triggerTimer !== null) {
    clearTimeout(triggerTimer);
    triggerTimer = null;
  }
}

function scheduleOlderRunsFetch() {
  clearTrigger();
  triggerTimer = setTimeout(() => {
    triggerTimer = null;
    void fetchOlderRuns();
  }, LOAD_OLDER_DELAY_MS);
}

function onScroll(event: Event) {
  if (!hasMoreRuns.value) {
    inTopZone.value = false;
    clearTrigger();
    return;
  }

  const container = event.currentTarget as HTMLElement;
  const nearTop = container.scrollTop <= LOAD_OLDER_THRESHOLD_PX;

  if (!nearTop) {
    inTopZone.value = false;
    clearTrigger();
    return;
  }

  if (!inTopZone.value) {
    inTopZone.value = true;
    scheduleOlderRunsFetch();
  } else if (triggerTimer !== null) {
    scheduleOlderRunsFetch();
  }
}

onUnmounted(clearTrigger);

watch(
  () => jobs.value.size,
  async (size) => {
    if (size > 0 && currentJob.value) {
      await fetchJob();
    }
  },
  { immediate: true }
);

watch(
  () => currentJob.value?.name,
  (name) => {
    document.title = name ? `GoCron - ${name}` : 'GoCron';
  },
  { immediate: true }
);
</script>

<template>
  <CommandWindow :title="currentJob?.name" @scroll="onScroll">
    <div v-if="loading" class="p-4 flex justify-center items-center">
      <span class="text-secondary loading loading-dots loading-xl"></span>
    </div>
    <template v-else-if="currentJob">
      <div v-if="currentJob.runs?.length" class="flex justify-center items-center mb-2 min-h-6" data-scroll-anchor-ignore>
        <span v-if="!hasMoreRuns" class="text-secondary text-xs" data-test-id="no-older-runs">No older runs</span>
        <button v-else type="button" class="link link-hover text-secondary text-xs" data-test-id="load-older-runs" @click="fetchOlderRuns">
          Check for older runs
        </button>
      </div>
      <template v-for="run in currentJob.runs" :key="run.id">
        <pre
          :id="`run-${run.id}`"
          :data-run-id="run.id"
          :class="GetColor(Severity.Debug)"
        ><code>{{ run.start_time }}: Job <span class="text-primary font-bold">{{ currentJob.name }}</span> started</code></pre>

        <template v-for="log in run.logs" :key="`${log.run_id}-${log.created_at}`">
          <span :class="[GetColor(log.severity_id), 'flex']">
            <pre><code>{{ log.created_at_time }}: </code></pre>
            <pre><code>{{ log.message }}</code></pre>
          </span>
        </template>
        <pre
          v-if="run.end_time !== '' && run.duration !== ''"
          :class="GetColor(run.status_id === Status.Canceled ? Severity.Error : Severity.Debug)"
          class="mb-2 last:mb-0"
        ><code>{{ run.end_time }}: {{ run.status_id === Status.Canceled ? 'Job canceled' : 'Job finished' }} (took {{ run.duration }})</code></pre>
      </template>
    </template>
  </CommandWindow>
</template>
