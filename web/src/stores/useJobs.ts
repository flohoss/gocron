import { computed, ref } from 'vue';
import { createGlobalState } from '@vueuse/core';
import type { JobView, RunView } from '../client/types.gen';
import { getJobs, getRuns } from '../client/sdk.gen';
import { useRoute } from 'vue-router';

export type JobCheckChange = {
  name: string;
  enabled: boolean;
};

export type EventInfo = {
  idle: boolean;
  run?: RunView;
  jobs?: JobView[];
};

export type JobBucket = {
  name: string;
  jobs: string[];
};

const RUN_PAGE_SIZE = 5;

export const useJobs = createGlobalState(() => {
  const route = useRoute();

  const idle = ref(false);
  const jobs = ref(new Map<string, JobView>());
  const error = ref<string | null>(null);
  const loading = ref(false);
  const loadingOlderRuns = ref(false);
  const hasMoreRuns = ref(true);
  const loadJobs = ref(false);
  const checked = ref<string[]>([]);
  const search = ref('');
  const pendingToggles = new Map<string, boolean>();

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
      for (const bucket of job.buckets ?? []) {
        const names = grouped.get(bucket);
        if (names) {
          names.push(job.name);
        } else {
          grouped.set(bucket, [job.name]);
        }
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
      const enabled = pendingToggles.get(job.name) ?? !job.disabled;
      if (enabled) acc.push(job.name);
      return acc;
    }, []);
  }

  async function commitChecked(changes: JobCheckChange[], request: () => Promise<unknown>): Promise<void> {
    if (changes.length === 0) return;

    const previous = new Map(changes.map((change) => [change.name, checked.value.includes(change.name)]));
    const next = new Set(checked.value);
    for (const change of changes) {
      pendingToggles.set(change.name, change.enabled);
      if (change.enabled) {
        next.add(change.name);
      } else {
        next.delete(change.name);
      }
    }
    checked.value = [...next];

    try {
      await request();
      for (const change of changes) pendingToggles.delete(change.name);
    } catch {
      const reverted = new Set(checked.value);
      for (const change of changes) {
        pendingToggles.delete(change.name);
        if (previous.get(change.name)) {
          reverted.add(change.name);
        } else {
          reverted.delete(change.name);
        }
      }
      checked.value = [...reverted];
    }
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

  let olderRunsRequest = 0;

  async function fetchJob() {
    error.value = null;
    loading.value = true;
    olderRunsRequest++;
    loadingOlderRuns.value = false;
    hasMoreRuns.value = true;

    try {
      if (!currentJob.value) return;
      const jobName = currentJob.value.name;
      const jobSlug = currentJob.value.slug;

      const result = await getRuns({ path: { job_name: jobSlug }, query: { limit: RUN_PAGE_SIZE } });
      if (!result.data) return;

      const existingJobView = jobs.value.get(jobName);
      if (!existingJobView) return;

      hasMoreRuns.value = result.data.length >= RUN_PAGE_SIZE;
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

  async function fetchOlderRuns() {
    if (loadingOlderRuns.value || !hasMoreRuns.value) return;
    const job = currentJob.value;
    const oldestRun = job?.runs?.[0];
    if (!job || !oldestRun) return;

    const request = ++olderRunsRequest;
    const jobName = job.name;
    const jobSlug = job.slug;
    loadingOlderRuns.value = true;

    try {
      const result = await getRuns({
        path: { job_name: jobSlug },
        query: { limit: RUN_PAGE_SIZE, before: oldestRun.start_time_unix },
      });
      if (request !== olderRunsRequest) return;
      if (!result.data || result.data.length === 0) {
        hasMoreRuns.value = false;
        return;
      }
      if (result.data.length < RUN_PAGE_SIZE) {
        hasMoreRuns.value = false;
      }

      const existingJobView = jobs.value.get(jobName);
      if (!existingJobView) return;

      jobs.value.set(jobName, {
        ...existingJobView,
        runs: mergeRuns(existingJobView.runs ?? [], result.data),
      });
    } catch (err: any) {
      if (request === olderRunsRequest) {
        error.value = err.toString();
      }
    } finally {
      if (request === olderRunsRequest) {
        loadingOlderRuns.value = false;
      }
    }
  }

  return {
    idle,
    jobs,
    search,
    filteredJobs,
    filteredBuckets,
    loading,
    hasMoreRuns,
    loadJobs,
    disabled,
    currentJob,
    checked,
    jobsUnchecked,
    commitChecked,
    parseEventInfo,
    fetchJobs,
    fetchJob,
    fetchOlderRuns,
  };
});
