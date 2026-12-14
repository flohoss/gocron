import { createGlobalState, promiseTimeout } from '@vueuse/core';
import { computed, ref } from 'vue';
import { getAuthMe, postAuthLogout } from '../client/sdk.gen';
import type { CurrentUserBody } from '../client/types.gen';

const AUTH_RETRY_DELAYS_MS = [200, 500, 1000];

export const useAuth = createGlobalState(() => {
  const user = ref<CurrentUserBody | null>(null);
  const ready = ref(false);
  const unavailable = ref(false);

  let loading: Promise<void> | null = null;

  const authEnabled = computed(() => unavailable.value || (user.value?.auth_enabled ?? false));
  const authenticated = computed(() => user.value?.authenticated ?? false);

  const canUseApp = computed(() => ready.value && (!authEnabled.value || authenticated.value));

  async function requestCurrentUser(): Promise<CurrentUserBody | null> {
    const response = await getAuthMe();
    if (response.error || !response.data) return null;
    return response.data;
  }

  function fetchCurrentUser(): Promise<void> {
    loading ??= (async () => {
      for (const delay of [0, ...AUTH_RETRY_DELAYS_MS]) {
        if (delay > 0) await promiseTimeout(delay);
        try {
          const currentUser = await requestCurrentUser();
          if (currentUser) {
            user.value = currentUser;
            return;
          }
        } catch {
          // A refused connection usually means the server is still starting.
        }
      }

      user.value = null;
      unavailable.value = true;
    })().finally(() => {
      ready.value = true;
    });

    return loading;
  }

  async function logout(): Promise<void> {
    unavailable.value = false;
    await postAuthLogout();
    user.value = null;
    window.location.href = '/';
  }

  return { authEnabled, authenticated, ready, canUseApp, fetchCurrentUser, logout };
});
