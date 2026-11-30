import { request } from '../../app/apiClient';

export interface RetentionPolicy { allowedDays: number; blockedDays: number; hourlyDays: number; }
export interface RetentionSettings { policy: RetentionPolicy; revision: number; updatedAt: string; updatedBy: string; }
export interface BaseSettings { platformName: string; timezone: string; revision: number; updatedAt: string; updatedBy: string; }
export interface BackupPolicy { enabled: boolean; time: string; dailyKeep: number; weeklyKeep: number; monthlyKeep: number; }
export interface BackupSchedule { policy: BackupPolicy; revision: number; updatedAt: string; updatedBy: string; passwordConfigured: boolean; timezone: string; }
export interface BackupRetentionPreview {
  policy:BackupPolicy;scheduleRevision:number;timezone:string;observedAt:string;metadataOnly:boolean;executionAvailable:boolean;candidates:number;candidateBytes:number;
  categories:{kind:'daily'|'weekly'|'monthly';keep:number;existing:number;retained:number;candidates:number;candidateBytes:number;sample:{id:string;createdAt:string;fileBytes:number}[];sampleTruncated:boolean}[];
}
export interface RuntimePolicy { sessionMinutes:number; subscriptionFormat:string; subscriptionUpdateHours:number; subscriptionUaDetection:boolean; }
// The panel address one-click Agent installation defaults to. An unset value is
// host '' and port 0 for each port; the dialogs then keep the browser address
// and the Agent gRPC port the panel actually listens on. The gRPC host '' means
// "same as the panel address" and its port 0 means "the port in use".
export interface InstallEndpoint { host:string; httpPort:number; grpcHost:string; grpcPort:number; revision:number; updatedAt:string; updatedBy:string; }
// The Owner-chosen path of the administrator login page ('/login' by default).
export interface AdminEntry { path:string; revision:number; updatedAt:string; updatedBy:string; }
export interface RealityPreset { id:string; name:string; handshakeTarget:string; serverNames:string[]; transport:''|'tcp'|'xhttp'; flow:''|'xtls-rprx-vision'; sniGuard:boolean; }
export interface RealityPresets { items:RealityPreset[]; defaultId:string; revision:number; updatedAt:string; updatedBy:string; }
export interface RuntimeSettings { policy:RuntimePolicy; revision:number; updatedAt:string; updatedBy:string; }
export interface RuntimeInfo {
 generatedAt:string; startedAt:string; uptimeSeconds:number; goVersion:string; buildVersion:string; os:string; arch:string; goroutines:number; heapBytes:number; databaseBytes:number; sqliteVersion:string; journalMode:string; migration:string;
 network:{development:boolean; httpAddress:string; grpcAddress:string; tlsEnabled:boolean; minimumTLS:string; certificate:{configured:boolean;available:boolean;notBefore?:string;notAfter?:string;validNow?:boolean}};
 security:{secureCookies:boolean;httpOnlyCookies:boolean;sameSite:string;csrfRequired:boolean;passwordMinCharacters:number;passwordMaxCharacters:number;passwordAlgorithm:string;passwordIterations:number;loginAttempts:number;loginWindowMinutes:number;requestBytes:number};
}
export interface SubscriptionFormatInfo { id:string; aliases:string[]; contentType:string; fileName:string; usesRules:boolean; }
// The panel updates itself from the web UI: the panel only writes a request file
// for a root helper, so this answer carries what the card may offer. A development
// or candidate build and a panel without the helper are unsupported but still show
// the versions; a failed release lookup is the fixed code 'check_failed'.
export interface PanelUpdateRelease { version:string; publishedAt:string; url:string; }
// A pending request the helper has not answered. stalled means it has waited over ten
// minutes, so nothing is working on it and a new request may replace it.
export interface PanelUpdateRequestInfo { requestId:string; version:string; requestedAt:string; requestedBy:string; stalled:boolean; }
export type PanelUpdateStateName = 'running' | 'succeeded' | 'failed';
export type PanelUpdateCode = 'running' | 'succeeded' | 'invalid_request' | 'not_newer' | 'update_failed' | 'version_mismatch';
// interrupted marks a status left in 'running' that no live helper can still finish,
// for example an update killed by a server restart.
export interface PanelUpdateStatus { requestId:string; version:string; previousVersion:string; state:PanelUpdateStateName; code:PanelUpdateCode; startedAt:string; finishedAt:string; interrupted:boolean; }
export interface PanelUpdateInfo {
  currentVersion:string; supported:boolean; unsupportedReason:'dev_build'|'helper_missing'|null;
  latest:PanelUpdateRelease|null; latestError:'check_failed'|null; updateAvailable:boolean;
  pending:PanelUpdateRequestInfo|null; status:PanelUpdateStatus|null;
}
export const settingsAPI = {
  subscriptionFormats: () => request<{ items: SubscriptionFormatInfo[]; default: string }>("/subscription-formats"),
  runtime:()=>request<RuntimeInfo>('/system/runtime'),
  runtimePolicy:()=>request<RuntimeSettings>('/system/runtime-policy'),
  saveRuntimePolicy:(policy:RuntimePolicy,expectedRevision:number)=>request<RuntimeSettings>('/system/runtime-policy','PUT',{policy,expectedRevision}),
  backupSchedule: () => request<BackupSchedule>('/system/backup-schedule'),
  backupRetentionPreview: (policy:BackupPolicy,expectedRevision:number)=>request<BackupRetentionPreview>('/system/backup-retention-preview','POST',{policy,expectedRevision}),
  saveBackupSchedule: (policy: BackupPolicy, expectedRevision: number, password: string) => request<BackupSchedule>('/system/backup-schedule', 'PUT', { policy, expectedRevision, password }),
  base: () => request<BaseSettings>('/system/base'),
  saveBase: (platformName: string, timezone: string, expectedRevision: number) => request<BaseSettings>('/system/base', 'PUT', { platformName, timezone, expectedRevision }),
  installEndpoint: () => request<InstallEndpoint>('/system/install-endpoint'),
  saveInstallEndpoint: (host: string, httpPort: number, grpcHost: string, grpcPort: number, expectedRevision: number) => request<InstallEndpoint>('/system/install-endpoint', 'PUT', { host, httpPort, grpcHost, grpcPort, expectedRevision }),
  adminEntry: () => request<AdminEntry>('/system/admin-entry'),
  realityPresets: () => request<RealityPresets>('/system/reality-presets'),
  saveRealityPresets: (items:RealityPreset[], defaultId:string, expectedRevision:number) => request<RealityPresets>('/system/reality-presets', 'PUT', { items, defaultId, expectedRevision }),
  saveAdminEntry: (path: string, expectedRevision: number) => request<AdminEntry>('/system/admin-entry', 'PUT', { path, expectedRevision }),
  retention: () => request<RetentionSettings>('/system/access-retention'),
  saveRetention: (policy: RetentionPolicy, expectedRevision: number) => request<RetentionSettings>('/system/access-retention', 'PUT', { policy, expectedRevision }),
  panelUpdate: (refresh = false) => request<PanelUpdateInfo>(`/system/panel-update${refresh ? '?refresh=1' : ''}`),
  startPanelUpdate: (version: string) => request<{ requestId: string; version: string }>('/system/panel-update', 'POST', { version })
};
