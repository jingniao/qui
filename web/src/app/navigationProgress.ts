import { ref } from 'vue';
import { isNavigationFailure, NavigationFailureType, type Router } from 'vue-router';

// True while a page's code is still loading after a click.
export const navigating = ref(false);

export function trackNavigation(router: Router) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const stop = () => { clearTimeout(timer); navigating.value = false; };
  router.beforeEach((to, from) => {
    clearTimeout(timer);
    if (to.path !== from.path) timer = setTimeout(() => { navigating.value = true; }, 100);
  });
  router.afterEach((_to, _from, failure) => {
    // A newer navigation replaced this one and is still running.
    if (!isNavigationFailure(failure, NavigationFailureType.cancelled)) stop();
  });
  router.onError(stop);
}
