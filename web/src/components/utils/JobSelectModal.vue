<script lang="ts" setup>
import { type JobBucket, useJobs } from '../../stores/useJobs';
import { putJob } from '../../client/sdk.gen';

const { jobs, filteredJobs, filteredBuckets, search, loading, checked } = useJobs();

async function withMinLoading<T>(fn: () => Promise<T>, minDuration = 500): Promise<T> {
  const start = Date.now();
  loading.value = true;

  try {
    const result = await fn();
    const elapsed = Date.now() - start;
    if (elapsed < minDuration) {
      await new Promise((resolve) => setTimeout(resolve, minDuration - elapsed));
    }
    return result;
  } finally {
    loading.value = false;
  }
}

async function toggleJob(event: Event, id: string) {
  const input = event.target as HTMLInputElement;
  const original = input.checked;

  await withMinLoading(async () => {
    try {
      await putJob({ query: { name: id, action: 'toggle' } });
      if (original) {
        if (!checked.value.includes(id)) checked.value.push(id);
      } else {
        checked.value = checked.value.filter((x) => x !== id);
      }
    } catch {
      input.checked = !original;
    }
  });
}

type JobAction = 'disable_all' | 'enable_all' | 'enable_scheduled' | 'enable_non_scheduled';

function isBucketChecked(bucket: JobBucket): boolean {
  return bucket.jobs.length > 0 && bucket.jobs.every((name) => checked.value.includes(name));
}

async function toggleBucket(bucket: JobBucket) {
  const wasChecked = isBucketChecked(bucket);

  await withMinLoading(async () => {
    try {
      await putJob({ query: { name: bucket.name, action: 'toggle_bucket' } });
      if (wasChecked) {
        const names = new Set(bucket.jobs);
        checked.value = checked.value.filter((name) => !names.has(name));
      } else {
        for (const name of bucket.jobs) {
          if (!checked.value.includes(name)) checked.value.push(name);
        }
      }
    } catch {
      // leave selection unchanged on request failure
    }
  });
}

function selectedJobs(action: JobAction): string[] {
  switch (action) {
    case 'disable_all':
      return [];
    case 'enable_all':
      return [...jobs.value.keys()];
    case 'enable_scheduled':
      return [...jobs.value.values()].filter((job) => !job.disable_cron).map((job) => job.name);
    case 'enable_non_scheduled':
      return [...jobs.value.values()].filter((job) => job.disable_cron).map((job) => job.name);
  }
}

async function changeAction(action: JobAction) {
  await withMinLoading(async () => {
    await putJob({ query: { action: action } });
    checked.value = selectedJobs(action);
  });
}
</script>

<template>
  <dialog id="selectModal" class="modal modal-bottom sm:modal-middle">
    <div class="modal-box grid gap-6">
      <div class="grid gap-1">
        <h3 class="text-lg font-bold">Select Jobs</h3>
        <div class="flex flex-wrap gap-2 text-secondary text-sm">
          <button :disabled="loading" @click="changeAction('enable_all')" class="link link-hover hover:text-primary">All Jobs</button>
          |
          <button :disabled="loading" @click="changeAction('disable_all')" class="link link-hover hover:text-primary">No Jobs</button>
          |
          <button :disabled="loading" @click="changeAction('enable_scheduled')" class="link link-hover hover:text-primary">All Scheduled Jobs</button>
          |
          <button :disabled="loading" @click="changeAction('enable_non_scheduled')" class="link link-hover hover:text-primary">All Non-Scheduled Jobs</button>
          <template v-for="bucket in filteredBuckets" :key="bucket.name">
            |
            <button
              :disabled="loading"
              :title="isBucketChecked(bucket) ? 'Disable all jobs in this bucket' : 'Enable all jobs in this bucket'"
              :data-bucket-checked="isBucketChecked(bucket)"
              data-test-id="bucket-toggle"
              :data-test-bucket="bucket.name"
              class="link link-hover hover:text-primary"
              @click="toggleBucket(bucket)"
            >
              {{ bucket.name }}
            </button>
          </template>
        </div>
      </div>
      <label class="input w-full">
        <span class="icon-[fa7-solid--search] size-4"></span>
        <input type="search" v-model="search" class="grow" placeholder="Search" />
      </label>
      <div class="grid sm:grid-cols-2 gap-2">
        <label class="label flex gap-5" v-for="[id] in filteredJobs.entries()" :key="id" data-test-id="job-toggle" :data-test-job="id">
          <input
            @change.prevent="(e) => toggleJob(e, id)"
            :value="id"
            type="checkbox"
            class="toggle"
            :checked="checked.includes(id)"
            :class="checked.includes(id) ? 'toggle-primary' : 'toggle-neutral'"
            :disabled="loading"
          />
          <span class="truncate max-w-40">
            {{ id }}
          </span>
        </label>
      </div>
    </div>
    <form v-if="!loading" method="dialog" class="modal-backdrop">
      <button>close</button>
    </form>
  </dialog>
</template>
