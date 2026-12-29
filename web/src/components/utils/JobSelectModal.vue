<script lang="ts" setup>
import { type JobBucket, type JobCheckChange, useJobs } from '../../stores/useJobs';
import { putJob } from '../../client/sdk.gen';

const { jobs, filteredJobs, filteredBuckets, search, checked, commitChecked } = useJobs();

function commitStates(changes: JobCheckChange[]) {
  return commitChecked(changes, () => putJob({ body: changes.map((change) => ({ name: change.name, disabled: !change.enabled })), throwOnError: true }));
}

function toggleJob(id: string) {
  const enabled = !checked.value.includes(id);
  return commitStates([{ name: id, enabled }]);
}

type JobAction = 'disable_all' | 'enable_all' | 'enable_scheduled' | 'enable_non_scheduled';

function isBucketChecked(bucket: JobBucket): boolean {
  return bucket.jobs.length > 0 && bucket.jobs.every((name) => checked.value.includes(name));
}

function selectBucket(bucket: JobBucket) {
  const bucketJobs = new Set(bucket.jobs);
  const changes: JobCheckChange[] = [...jobs.value.keys()]
    .filter((name) => checked.value.includes(name) !== bucketJobs.has(name))
    .map((name) => ({ name, enabled: bucketJobs.has(name) }));
  return commitStates(changes);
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

function changeAction(action: JobAction) {
  const selected = new Set(selectedJobs(action));
  const changes: JobCheckChange[] = [...jobs.value.keys()]
    .filter((name) => checked.value.includes(name) !== selected.has(name))
    .map((name) => ({ name, enabled: selected.has(name) }));
  return commitStates(changes);
}
</script>

<template>
  <dialog id="selectModal" class="modal modal-bottom sm:modal-middle">
    <div class="modal-box grid gap-6">
      <div class="grid gap-1">
        <h3 class="text-lg font-bold">Select Jobs</h3>
        <div class="flex flex-wrap gap-2 text-secondary text-sm">
          <button @click="changeAction('enable_all')" class="link link-hover hover:text-primary">All Jobs</button>
          |
          <button @click="changeAction('disable_all')" class="link link-hover hover:text-primary">No Jobs</button>
          |
          <button @click="changeAction('enable_scheduled')" class="link link-hover hover:text-primary">All Scheduled Jobs</button>
          |
          <button @click="changeAction('enable_non_scheduled')" class="link link-hover hover:text-primary">All Non-Scheduled Jobs</button>
          <template v-for="bucket in filteredBuckets" :key="bucket.name">
            |
            <button
              title="Enable only jobs in this bucket"
              :data-bucket-checked="isBucketChecked(bucket)"
              data-test-id="bucket-toggle"
              :data-test-bucket="bucket.name"
              class="link link-hover hover:text-primary"
              @click="selectBucket(bucket)"
            >
              {{ bucket.name }}
            </button>
          </template>
        </div>
      </div>
      <label class="input w-full">
        <span class="icon-[fa7-solid--search] size-4"></span>
        <input type="search" v-model="search" class="grow" placeholder="Search" autofocus />
      </label>
      <div class="grid sm:grid-cols-2 gap-2">
        <label class="label flex gap-5" v-for="[id] in filteredJobs.entries()" :key="id" data-test-id="job-toggle" :data-test-job="id">
          <input
            @change.prevent="toggleJob(id)"
            :value="id"
            type="checkbox"
            class="toggle"
            :checked="checked.includes(id)"
            :class="checked.includes(id) ? 'toggle-primary' : 'toggle-neutral'"
          />
          <span class="truncate max-w-40">
            {{ id }}
          </span>
        </label>
      </div>
    </div>
    <form method="dialog" class="modal-backdrop">
      <button>close</button>
    </form>
  </dialog>
</template>
