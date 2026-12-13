import { portalAPI, type RoutingData, type RoutingLibrary } from './api';
import type { ClientPolicyInput, ClientPolicyProfile, ClientPolicyResult } from '../modules/routing/api';

export async function removeProfile(data: Pick<RoutingData, 'library'>, id: string) {
  const { library } = data;
  data.library = await portalAPI.saveRouting({
    ...library,
    profiles: library.profiles.filter(profile => profile.id !== id)
  });
}

export function personalEditor(data: RoutingData, subscribe: (id: string) => void) {
  function get(id: string): ClientPolicyResult {
    const row = data.library.profiles.find(p => p.id === id);
    if (!row) throw new Error('未找到个人策略，请刷新页面');
    const profile: ClientPolicyProfile = {
      ...row, description: row.description || '', updatedAt: row.updatedAt || '', createdAt: row.createdAt || '',
      updatedBy: '本人', createdBy: '本人', revision: data.library.revision, uiMetadata: row.uiMetadata || {},
      card: {mode:row.template.client.mode, mixedPort:row.template.client.mixedPort,
        groupCount:row.template.groups.length, enabledRuleCount:row.template.rules.filter(r=>r.enabled).length}
    };
    return {profile, activeProfileId:'',activeRevision:data.library.revision};
  }
  function draft(id: string, input: ClientPolicyInput, endpoints: string[], sets: RoutingLibrary['sets']) {
    const template = {...input.template, rules:[...input.template.rules].sort((a,b)=>a.priority-b.priority)};
    const row = {id, ...input, template, endpoints};
    return {revision:data.library.revision, profiles:[row], sets};
  }
  async function save(id:string, input:ClientPolicyInput, endpoints:string[], sets: RoutingLibrary['sets']) {
    const library = draft(id,input,endpoints,sets);
    const row = library.profiles[0];
    const profiles = [...data.library.profiles];
    const index = profiles.findIndex(p=>p.id===id);
    if(index<0) profiles.push(row);
    else profiles[index] = row;
    data.library = await portalAPI.saveRouting({...library,profiles});
    return get(id);
  }
  async function remove(id:string) {
    await removeProfile(data, id);
  }
  return {data, get, save, remove, subscribe,
    preview:(input:ClientPolicyInput, endpoints:string[], sets:RoutingLibrary['sets'], format:string) =>
      portalAPI.previewRouting(draft('draft',input,endpoints,sets),format)
  };
}
export type PersonalEditor = ReturnType<typeof personalEditor>;
