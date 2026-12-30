import { shallowReactive } from 'vue';
import { requestScope } from '../../../../app/apiClient';
import type { RevisionDiff } from '../../../system/deploymentApi';

let scope = requestScope();
let diffs = shallowReactive(new Map<string, RevisionDiff>());

// Comparisons between two saved versions, keyed "revision/base", for the signed-in account.
export function sessionDiffs() {
  if (scope !== requestScope()) { scope = requestScope(); diffs = shallowReactive(new Map()); }
  return diffs;
}
