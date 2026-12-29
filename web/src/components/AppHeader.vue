<script setup lang="ts">
import { computed } from 'vue';
import { useRouter } from 'vue-router';
import { postJob, postJobs } from '../client/sdk.gen';
import { useAuth } from '../stores/useAuth';
import { useJobs } from '../stores/useJobs';
import BrandLogo from './BrandLogo.vue';
import JobSelectModal from './utils/JobSelectModal.vue';

const { disabled, loading, currentJob, checked, jobsUnchecked } = useJobs();
const { authEnabled, logout } = useAuth();
const router = useRouter();

const run = async () => {
  if (currentJob.value === null) {
    await postJobs();
  } else {
    await postJob({ path: { name: currentJob.value.name } });
  }
};

const playLabel = computed(() => {
  if (checked.value.length === 0) {
    return 'No Jobs Selected';
  } else if (currentJob.value === null && jobsUnchecked.value) {
    return 'Run Selected Jobs';
  }
  return 'Run ' + (currentJob.value !== null ? currentJob.value.name : 'All Jobs');
});

const showExtraButtons = computed(() => currentJob.value === null);
</script>

<template>
  <header class="mx-auto my-4 w-full max-w-3xl px-4 md:my-9 lg:my-10">
    <div class="grid grid-cols-[1fr_auto_1fr] items-center gap-2 sm:gap-4">
      <div class="justify-self-start">
        <button v-if="$route.name !== 'homeView'" @click="router.push('/')" title="Back" data-test-id="back-button" class="btn btn-soft btn-circle">
          <span class="icon-[fa7-solid--chevron-left] size-4"></span>
        </button>
        <div v-else class="join">
          <button @click="router.push('/commands')" title="Terminal" data-test-id="terminal-button" class="btn px-[0.7rem] btn-soft join-item rounded-l-full">
            <span class="icon-[fa7-solid--terminal] size-4"></span>
          </button>
          <a
            v-if="!authEnabled"
            href="/api/docs"
            title="OpenAPI Documentation"
            data-test-id="openapi-button"
            class="btn px-3 btn-soft btn-secondary join-item rounded-r-full"
          >
            <span class="icon-[simple-icons--openapiinitiative] size-4"></span>
          </a>
          <button v-else @click="logout" title="Logout" data-test-id="logout-button" class="btn px-3 btn-soft btn-secondary join-item rounded-r-full">
            <span class="icon-[fa7-solid--right-from-bracket] size-4"></span>
          </button>
        </div>
      </div>

      <BrandLogo class="justify-self-center" data-test-id="brand" />

      <Transition mode="out-in">
        <div class="join justify-self-end" v-if="$route.name !== 'commandView'">
          <button
            v-if="showExtraButtons"
            onclick="selectModal.showModal()"
            title="Select Jobs"
            data-test-id="select-button"
            class="btn px-3 btn-soft join-item rounded-l-full"
            :class="jobsUnchecked ? 'btn-primary' : 'btn-secondary'"
            :disabled="disabled"
          >
            <span class="icon-[fa7-solid--list-check] size-4"></span>
          </button>
          <button
            v-if="currentJob"
            @click="router.push({ name: 'commandView', query: { job: currentJob.slug } })"
            title="Terminal"
            data-test-id="job-terminal-button"
            class="btn px-[0.7rem] btn-soft join-item rounded-l-full"
          >
            <span class="icon-[fa7-solid--terminal] size-4"></span>
          </button>
          <button
            @click="run"
            data-test-id="run-button"
            :title="playLabel"
            class="btn px-[0.6rem] btn-soft join-item rounded-r-full"
            :disabled="disabled || checked.length === 0"
          >
            <span v-if="!disabled || loading" class="icon-[fa7-solid--play] size-4"></span>
            <span v-else class="loading loading-spinner size-4"></span>
          </button>
        </div>
      </Transition>
    </div>
    <JobSelectModal />
  </header>
</template>
