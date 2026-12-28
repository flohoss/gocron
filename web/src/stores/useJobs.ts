import { computed, ref } from 'vue';
import { createGlobalState } from '@vueuse/core';
import type { JobView, RunView } from '../client/types.gen';
import { getJobs, getRuns } from '../client/sdk.gen';
import { useRoute } from 'vue-router';

export type EventInfo = {
  idle: boolean;
  run?: RunView;
  jobs?: JobView[];
};

export type JobBucket = {
  name: string;
  jobs: string[];
};

export const useJobs = createGlobalState(() => {
  const route = useRoute();

  const idle = ref(false);
  const jobs = ref(new Map<string, JobView>());
  const error = ref<string | null>(null);
  const loading = ref(false);
  const loadJobs = ref(false);
  const checked = ref<string[]>([]);
  const search = ref('');

  const disabled = computed(() => loading.value || !idle.value);
  const currentJob = computed(() => {
    if (route.params.id) {
      const slug = route.params.id + '';
      for (const job of jobs.value.values()) {
        if (job.slug === slug) {
          return job;
        }
      }
    }
    return null;
  });
  const jobsUnchecked = computed(() => {
    return jobs.value.size - checked.value.length;
  });
  const filteredJobs = computed(() => {
    return new Map([...jobs.value].filter((job) => job[1].name.toLowerCase().includes(search.value.toLowerCase())));
  });
  const buckets = computed<JobBucket[]>(() => {
    const grouped = new Map<string, string[]>();
    for (const job of jobs.value.values()) {
      if (!job.bucket) continue;
      const names = grouped.get(job.bucket);
      if (names) {
        names.push(job.name);
      } else {
        grouped.set(job.bucket, [job.name]);
      }
    }
    return [...grouped.entries()].map(([name, jobNames]) => ({ name, jobs: jobNames }));
  });
  const filteredBuckets = computed(() => {
    const query = search.value.toLowerCase();
    return buckets.value.filter((bucket) => bucket.name.toLowerCase().includes(query) || bucket.jobs.some((name) => name.toLowerCase().includes(query)));
  });

  function setJobs(newJobs: JobView[]) {
    jobs.value.clear();
    newJobs.forEach((job) => jobs.value.set(job.name, job));
    checked.value = newJobs.reduce<string[]>((acc, job) => {
      if (!job.disabled) acc.push(job.name);
      return acc;
    }, []);
  }

  function parseEventInfo(info: string | null, onJobs?: () => void): void {
    if (!info) return;

    const parsed: EventInfo = JSON.parse(info);
    idle.value = parsed.idle;

    if (parsed.jobs) {
      setJobs(parsed.jobs);
      onJobs?.();
    }

    if (!parsed.run) return;

    const jobName = parsed.run.job_name;
    const existingJobView = jobs.value.get(jobName);
    if (!existingJobView) return;

    const existingRuns = existingJobView.runs ?? [];

    const runIndex = existingRuns.findIndex((run) => parsed.run && run.id === parsed.run.id);

    let updatedRuns;
    if (runIndex !== -1) {
      updatedRuns = [...existingRuns];
      updatedRuns[runIndex] = parsed.run;
    } else {
      updatedRuns = [...existingRuns, parsed.run];
    }

    jobs.value.set(jobName, {
      ...existingJobView,
      runs: updatedRuns,
    });
  }

  async function fetchJobs() {
    error.value = null;
    loadJobs.value = true;

    try {
      const result = await getJobs();
      if (!result.data) return;
      setJobs(result.data);
    } catch (err: any) {
      error.value = err.toString();
    } finally {
      loadJobs.value = false;
    }
  }

  function mergeRuns(existing: RunView[], fetched: RunView[]): RunView[] {
    const byId = new Map<number, RunView>();
    for (const run of [...existing, ...fetched]) {
      const current = byId.get(run.id);
      if (!current || (run.logs?.length ?? 0) > (current.logs?.length ?? 0)) {
        byId.set(run.id, run);
      }
    }
    return [...byId.values()].sort((a, b) => a.start_time_unix - b.start_time_unix);
  }

  async function fetchJob() {
    error.value = null;
    loading.value = true;

    try {
      if (!currentJob.value) return;
      const jobName = currentJob.value.name;
      const jobSlug = currentJob.value.slug;

      const result = await getRuns({ path: { job_name: jobSlug } });
      if (!result.data) return;

      const existingJobView = jobs.value.get(jobName);
      if (!existingJobView) return;

      jobs.value.set(jobName, {
        ...existingJobView,
        runs: mergeRuns(existingJobView.runs ?? [], result.data),
      });
    } catch (err: any) {
      error.value = err.toString();
    } finally {
      loading.value = false;
    }
  }

  return {
    idle,
    jobs,
    search,
    filteredJobs,
    buckets,
    filteredBuckets,
    loading,
    loadJobs,
    disabled,
    currentJob,
    checked,
    jobsUnchecked,
    parseEventInfo,
    fetchJobs,
    fetchJob,
  };
});
