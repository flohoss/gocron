<script setup lang="ts">
import type { RunView } from '../client/types.gen';
import { Status } from '../status';
import { computed, onMounted, onUnmounted, ref } from 'vue';

const { run } = defineProps<{ run: RunView }>();

function getStepColor(status: number): string {
  switch (status) {
    case Status.Running:
      return 'step-warning';
    case Status.Stopped:
      return 'step-error';
    case Status.Finished:
      return 'step-success';
    case Status.Canceled:
      return 'step-neutral';
    default:
      return 'step-neutral';
  }
}

function getStepIconClass(status: number): string {
  switch (status) {
    case Status.Stopped:
      return 'icon-[fa7-solid--times]';
    case Status.Finished:
      return 'icon-[fa7-solid--check]';
    case Status.Canceled:
      return 'icon-[fa7-solid--ban]';
    default:
      return 'icon-[fa7-solid--question]';
  }
}

const elapsedSeconds = ref(0);
const timer = ref<ReturnType<typeof setInterval> | null>(null);

function formatDuration(seconds: number) {
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  const s = seconds % 60;

  let result = '';
  if (h > 0) result += h + 'h';
  if (m > 0) result += m + 'm';
  if (s > 0 || seconds === 0) result += s + 's';
  return result;
}

const jobIsRunning = computed(() => run.status_id === Status.Running);

const duration = computed(() => {
  if (jobIsRunning.value) {
    return formatDuration(elapsedSeconds.value);
  } else {
    return run.duration;
  }
});

const startedAt = computed(() =>
  new Date(run.start_time_unix).toLocaleString(undefined, {
    dateStyle: 'medium',
    timeStyle: 'medium',
  })
);

onMounted(() => {
  if (jobIsRunning.value) {
    const now = Date.now();
    const startTimeMs = run.start_time_unix;
    elapsedSeconds.value = Math.floor((now - startTimeMs) / 1000);

    timer.value = setInterval(() => {
      elapsedSeconds.value++;
    }, 1000);
  }
});

onUnmounted(() => {
  if (timer.value) {
    clearInterval(timer.value);
  }
});
</script>

<template>
  <li class="step" :class="getStepColor(run.status_id)" :title="startedAt">
    <span class="step-icon">
      <span v-if="run.status_id === Status.Running" class="loading loading-spinner"></span>
      <span v-else :class="[getStepIconClass(run.status_id), 'size-6']"></span>
    </span>
    {{ duration }}
  </li>
</template>

<style scoped>
.steps .step::before {
  height: 0.2rem !important;
}
</style>
