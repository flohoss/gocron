<script setup lang="ts">
import { watch } from 'vue';
import { useJobs } from '../stores/useJobs';
import CommandWindow from '../components/utils/CommandWindow.vue';
import { GetColor, Severity } from '../severity';
import { Status } from '../status';

const { jobs, loading, currentJob, fetchJob } = useJobs();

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
  <CommandWindow :title="currentJob?.name">
    <div v-if="loading" class="p-4 flex justify-center items-center">
      <span class="text-secondary loading loading-dots loading-xl"></span>
    </div>
    <template v-else-if="currentJob" v-for="run in currentJob.runs" :key="run.id">
      <pre
        :id="`run-${run.id}`"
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
  </CommandWindow>
</template>
