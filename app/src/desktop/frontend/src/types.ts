export interface Bootstrap {
  version: string;
  libraryRoot: string;
  libraryKey?: string;
  libraryKind?: "local" | "remote" | "unknown";
  tdl: string;
  tdlRunning: boolean;
  hasSession: boolean;
  ffmpeg: string;
  chats: number;
  current: string;
  configPath: string;
  history?: string[];
}

export interface RemoteStatus {
  root: string;
  remote: boolean;
  kind: string;
  reachable: boolean;
  writable: boolean;
  freeBytes: number;
  freeKnown: boolean;
  latencyMs: number;
  cacheBytes: number;
  cacheLimitBytes: number;
  cachePath?: string;
  error?: string;
}

export interface ChatRow {
  slug: string;
  name: string;
  displayName?: string;
  groupId?: string;
  avatarColor?: string;
  avatarFile?: string;
  avatarFont?: string;
  avatarSize?: number;
  avatarInk?: string;
  avatarWeight?: number;
  type?: string;
  id?: string;
  messages: number;
  media: number;
  mediaReady?: boolean;
  images?: number;
  videos?: number;
  audio?: number;
  files?: number;
  missing: number;
  totalBytes?: number;
  imageBytes?: number;
  videoBytes?: number;
  audioBytes?: number;
  fileBytes?: number;
  firstTs?: number;
  lastTs?: number;
  updatedAt?: string;
  pages: number;
  hasSource: boolean;
  official: number;
  dir: string;
  current: boolean;
}

export interface ChatGroup {
  id: string;
  name: string;
}

export interface TaskRow {
  id: string;
  name: string;
  kind: string;
  percent: number;
  transferred: number;
  expected: number;
  speed: number;
  etaMs: number;
  elapsedMs: number;
  done: boolean;
  stalled: boolean;
}

export interface DownloadState {
  opId: string;
  slug: string;
  chat: string;
  pass: number;
  passMax: number;
  phase: string;
  state: string;
  detail: string;
  done: number;
  total: number;
  percent: number;
  bytes: number;
  totalBytes: number;
  totalBytesEstimated: boolean;
  knownBytes: number;
  knownCount: number;
  speedNow: number;
  speedAvg: number;
  speedAvgWall: number;
  speedPeak: number;
  etaMs: number;
  etaSource: string;
  elapsedMs: number;
  retryInMs: number;
  networkAttempt: number;
  networkAttemptMax: number;
  restartsUsed: number;
  deferred: number;
  stalledFileRetries: number;
  stallAfterMs: number;
  concurrent: number;
  threads: number;
  baseConcurrent: number;
  baseThreads: number;
  active: TaskRow[];
  completed: TaskRow[];
  recent: string[];
  logPath?: string;
  updatedAt: number;
}

export interface OperationState {
  opId: string;
  phase: string;
  stage: string;
  detail: string;
  current: number;
  total: number;
  unit: string;
  elapsedMs: number;
}

export interface DoneState {
  opId: string;
  ok: boolean;
  paused?: boolean;
  stopped?: boolean;
  partial?: boolean;
  error?: string;
  stage?: string;
  messages?: number;
  media?: number;
  missing?: number;
}

export interface Reply {
  id: string;
  ok: boolean;
  result?: unknown;
  error?: string;
}

export interface LoginState {
  id: string;
  kind: string;
  state: "starting" | "waiting" | "success" | "failed" | "cancelled" | "missing";
  screen: string[];
  qr?: string[];
  prompt?: string;
  message?: string;
  seq: number;
}

export interface TdlInfo {
  exe: string;
  version: string;
  sessionDir: string;
  hasSession: boolean;
  running: boolean;
  namespace: string;
}

export interface AccountProfile {
  name: string;
  firstName: string;
  lastName: string;
  username: string;
  phone: string;
  userId: number;
  avatar?: string;
  checkedAt: number;
}

export interface SessionCheck {
  state: string;
  message: string;
  detail?: string;
  code: number;
  profile?: AccountProfile;
  source?: string;
}

export interface MediaItem {
  id: string;
  name: string;
  kind: "image" | "video" | "audio" | "file";
  size: number;
  modTime: number;
  sentAt?: number;
  duration?: number;
  rel: string;
  thumb?: string;
  thumbSize?: number;
  thumbModTime?: number;
  width?: number;
  height?: number;
}

export interface MediaSummary {
  total: number;
  images: number;
  videos: number;
  audio: number;
  files: number;
  bytes: number;
  imageBytes: number;
  videoBytes: number;
  audioBytes: number;
  fileBytes: number;
}

export interface MediaPage {
  items: MediaItem[];
  total: number;
  page: number;
  pageSize: number;
  version: string;
  summary: MediaSummary;
  stale: boolean;
}

export interface PendingInput {
  seq: number;
  paths?: string[];
  folders?: string[];
  source?: string;
}

export interface ExportAccount {
  name: string;
  username: string;
  userId: number;
  sourceFile: string;
}

export interface AccountInfo {
  exportAccount?: ExportAccount;
  namespace: string;
  tdlExe: string;
  tdlVersion: string;
  sessionDir: string;
  sessionFile: string;
  sessionSize: number;
  sessionModified: number;
  hasSessionFile: boolean;
  running: boolean;
}

export interface HomeStats {
  chats: number;
  messages: number;
  media: number;
  missing: number;
  pages: number;
  official: number;
  images: number;
  videos: number;
  audio: number;
  files: number;
  mediaBytes: number;
  pendingMedia?: number;
  diskFree: number;
  diskTotal: number;
  libraryBytes: number;
}

export interface TaskBatchItem {
  name: string;
  chatId?: string;
  chatType?: string;
  onlineName?: string;
  slug?: string;
  peer?: string;
  taskId?: string;
  messages?: number;
  media?: number;
  images?: number;
  videos?: number;
  audio?: number;
  files?: number;
  bytes?: number;
  status?: string;
  state?: string;
  detail?: string;
  error?: string;
  percent?: number;
  downloadedBytes?: number;
  totalBytes?: number;
  speed?: number;
  doneMedia?: number;
  totalMedia?: number;
}

export interface TaskInfo {
  id: string;
  kind: string;
  webWarning?: string;
  libraryKey?: string;
  planId?: string;
  planRunId?: string;
  title: string;
  chat?: string;
  chatId?: string;
  chatType?: string;
  slug?: string;
  mode?: string;
  source?: string;
  target?: string;
  messages?: number;
  media?: number;
  images?: number;
  videos?: number;
  audio?: number;
  files?: number;
  doneImages?: number;
  doneVideos?: number;
  doneAudio?: number;
  doneFiles?: number;
  doneStats?: boolean;
  filesDone?: number;
  filesTotal?: number;
  detail?: string;
  state: "running" | "retrying" | "done" | "failed" | "partial" | "paused" | "stopped";
  phase?: string;
  preparePercent?: number;
  preparePermille?: number;
  prepareCurrent?: number;
  prepareTotal?: number;
  prepareUnit?: string;
  percent: number;
  avgSpeed?: number;
  speedNow?: number;
  peakSpeed?: number;
  planKnown?: boolean;
  planBytes?: number;
  planMediaBytes?: Partial<Record<"image" | "video" | "audio" | "file", number>>;
  bytes?: number;
  totalBytes?: number;
  totalBytesEstimated?: boolean;
  done?: number;
  total?: number;
  etaMs?: number;
  elapsedMs?: number;
  concurrent?: number;
  threads?: number;
  stallTimeoutSeconds?: number;
  transferAdjustment?: string;
  startedAt: number;
  finishedAt?: number;
  error?: string;
  retryCount?: number;
  maxRetries?: number;
  nextRetryAt?: number;
  recordsComplete?: boolean;
  batch?: TaskBatchItem[];
}

export interface SpeedPoint {
  at: number;
  endAt?: number;
  count?: number;
  peak?: number;
  now: number;
  avg: number;
  phase?: string;
}

export interface TaskDetail extends TaskInfo {
  series?: SpeedPoint[];
  active?: TaskRow[];
  completed?: TaskRow[];
}

export interface ViewerPrefs {
  seekSeconds: number;
  longPressRate: number;
  longPressDelayMs: number;
  maxVolume: number;
  volumeStep: number;
  videoFrameAspect: string;
  speedWindowSeconds: number;
  backdrop: string;
}

export interface PickedDialog {
  seq: number;
  kind: string;
  purpose: string;
  paths?: string[];
  folder?: string;
  error?: string;
}

export interface Notice {
  seq: number;
  text?: string;
}

export interface ProxySubscriptionUsage {
  upload: number;
  download: number;
  total: number;
  expire: number;
}

export type ProxyStrategyMode = "select" | "fallback" | "url-test" | "load-balance";

export interface ProxyCustomGroup {
  id: string;
  name: string;
  type: ProxyStrategyMode;
  interval?: number;
  icon?: string;
  nodes: string[];
}

export interface ProxyProfile {
  id: string;
  name: string;
  url?: string;
  source: string;
  updatedAt: number;
  usage: ProxySubscriptionUsage;
  nodeCount: number;
  selectedGroup?: string;
  selectedNode?: string;
  strategyMode?: ProxyStrategyMode;
  failoverInterval?: number;
  customGroups?: ProxyCustomGroup[];
  groupOrder?: string[];
  lastError?: string;
}

export interface ProxyInterface {
  name: string;
  description: string;
  index: number;
  ipv4?: string;
  hasGateway: boolean;
  physical: boolean;
  preferred: boolean;
}

export interface ProxyNode {
  name: string;
  type: string;
  delay: number;
  isGroup?: boolean;
  resolvedNode?: string;
}

export interface ProxyGroup {
  id?: string;
  name: string;
  type: string;
  strategyMode?: ProxyStrategyMode;
  now: string;
  custom?: boolean;
  interval?: number;
  icon?: string;
  nodes: ProxyNode[];
}

export interface ProxySummary {
  enabled: boolean;
  running: boolean;
  profileName?: string;
  nodeName?: string;
  effectiveNode?: string;
  strategyMode?: ProxyStrategyMode;
  delay?: number;
  interfaceName?: string;
  mixedPort?: number;
  coreInstalled: boolean;
  upBps?: number;
  downBps?: number;
  realCountryCode?: string;
  realCountry?: string;
  realCity?: string;
}

export interface ProxyStatus {
  coreInstalled: boolean;
  corePath?: string;
  coreVersion?: string;
  enabled: boolean;
  running: boolean;
  mixedPort?: number;
  interfaceMode: "auto" | "manual" | "system";
  interfaceName?: string;
  resolvedInterface?: string;
  interfaces: ProxyInterface[];
  subscriptionUseProxy: boolean;
  delayTestUrl?: string;
  delayAutoInterval?: number;
  activeProfileId?: string;
  activeProfileName?: string;
  activeNode?: string;
  effectiveNode?: string;
  activeGroup?: string;
  strategyMode: ProxyStrategyMode;
  failoverInterval: number;
  customGroups: ProxyCustomGroup[];
  groupOrder: string[];
  allNodes: ProxyNode[];
  profiles: ProxyProfile[];
  groups: ProxyGroup[];
  activeEgress?: ProxyEgress;
  lastError?: string;
}

export interface ProxyEgress {
  ok: boolean;
  ip?: string;
  country?: string;
  countryCode?: string;
  region?: string;
  city?: string;
  org?: string;
  latencyMs?: number;
  telegramMs?: number;
  interfaceName?: string;
  nodeName?: string;
  error?: string;
}

export interface ProxySpeedtestSample {
  elapsedMs: number;
  downloadBps: number;
  uploadBps: number;
  downloadedBytes: number;
  uploadedBytes: number;
  phase: "download" | "upload";
}

export interface ProxySpeedtestStatus {
  running: boolean;
  phase: "idle" | "download" | "upload" | "done" | "stopped" | "error";
  nodeName?: string;
  profileName?: string;
  maxDownloadMB: number;
  maxUploadMB: number;
  testUpload: boolean;
  threads: number;
  targetDownloadBytes: number;
  targetUploadBytes: number;
  downloadedBytes: number;
  uploadedBytes: number;
  currentDownloadBps: number;
  avgDownloadBps: number;
  peakDownloadBps: number;
  currentUploadBps: number;
  avgUploadBps: number;
  peakUploadBps: number;
  elapsedMs: number;
  startedAt?: number;
  endedAt?: number;
  error?: string;
  samples: ProxySpeedtestSample[];
}

export interface TrafficRealtimePoint {
  ts: number;
  upBps: number;
  downBps: number;
  nodeName?: string;
  multiplier: number;
}

export interface TrafficRealtimeDTO {
  windowSeconds: number;
  currentUpBps: number;
  currentDownBps: number;
  peakUpBps: number;
  peakDownBps: number;
  windowRawUp: number;
  windowRawDown: number;
  windowBilled: number;
  activeNode?: string;
  activeMultiplier: number;
  points: TrafficRealtimePoint[];
}

export interface TrafficTrendPoint {
  ts: number;
  label: string;
  rawUp: number;
  rawDown: number;
  raw: number;
  billed: number;
}

export interface TrafficProfileStat {
  profileId: string;
  profileName: string;
  rawUp: number;
  rawDown: number;
  rawTotal: number;
  billedTotal: number;
  nodeCount: number;
  sharePct: number;
}

export interface TrafficGroupStat {
  groupName: string;
  profileName: string;
  rawUp: number;
  rawDown: number;
  rawTotal: number;
  billedTotal: number;
  nodeCount: number;
  sharePct: number;
}

export interface TrafficNodeStat {
  nodeName: string;
  profileId: string;
  profileName: string;
  groupName: string;
  multiplier: number;
  rawUp: number;
  rawDown: number;
  rawTotal: number;
  billedUp: number;
  billedDown: number;
  billedTotal: number;
  sharePct: number;
  lastSeen: number;
}

export interface TrafficSummaryDTO {
  preset: string;
  startTs: number;
  endTs: number;
  rawUp: number;
  rawDown: number;
  rawTotal: number;
  billedUp: number;
  billedDown: number;
  billedTotal: number;
  savedBytes: number;
  avgMultiplier: number;
  activeProfiles: number;
  activeNodes: number;
  topNode?: string;
  topNodeShare?: number;
  trend: TrafficTrendPoint[];
  byProfile: TrafficProfileStat[];
  byGroup: TrafficGroupStat[];
  byNode: TrafficNodeStat[];
  profiles: string[];
  groups: string[];
}

export interface DesktopState {
  chats: ChatRow[];
  download?: DownloadState;
  operation?: OperationState;
  done?: DoneState;
  login?: LoginState;
  pending?: PendingInput;
  notice?: Notice;
  dialog?: PickedDialog;
  nav?: { seq: number; page: string };
  proxy?: ProxySummary;
  tasks: TaskInfo[];
  running: boolean;
}

export interface OnlineChat {
  peer: string;
  id: number;
  type: string;
  name: string;
  username?: string;
  hasPhoto: boolean;
  avatar?: string;
  lastMessage?: string;
  lastKind?: string;
  lastMessageId?: number;
  lastDate?: number;
  unread?: number;
  pinned?: boolean;
  archived?: boolean;
  isOwner?: boolean;
  contact?: boolean;
  muted?: boolean;
  localSlug?: string;
  localMessages?: number;
  localMedia?: number;
  localUpdatedAt?: string;
  archivedLocally?: boolean;
}

export interface OnlineFolder {
  id: number;
  title: string;
  emoticon?: string;
  peers: string[];
}

export interface OnlineChats {
  chats: OnlineChat[];
  folders?: OnlineFolder[];
  fetchedAt: number;
  accountKey?: string;
  source?: string;
  error?: string;
}

export interface OnlineExportProgress {
  active: boolean;
  stage?: string;
  detail?: string;
  percent: number;
  messages: number;
  media: number;
}

export interface OnlineExportPreview {
  peer: string;
  chat: string;
  token?: string;
  existed: boolean;
  localSlug?: string;
  upToDate?: boolean;
  backfillOnly?: boolean;
  messages: number;
  service: number;
  images: number;
  videos: number;
  audio: number;
  files: number;
  other: number;
  media: number;
  bytes: number;
  localMessages?: number;
  localMedia?: number;
  localUpdatedAt?: string;
  localMissing?: number;
  missingBytes?: number;
  freeBytes?: number;
  spaceNeedBytes?: number;
  spaceShort?: boolean;
  chats?: number;
}

export interface BackfillPreview {
  slug: string;
  chat: string;
  messages: number;
  media: number;
  missing: number;
  knownCount: number;
  knownBytes: number;
  images: number;
  videos: number;
  audio: number;
  files: number;
  other: number;
  freeBytes: number;
  spaceShort: boolean;
}

export interface BulkPreview {
  chats: number;
  missing: number;
  knownBytes: number;
  images: number;
  videos: number;
  audio: number;
  files: number;
  other: number;
  freeBytes: number;
  spaceShort: boolean;
}

export interface OnlineExportResult {
  slug: string;
  chat: string;
  taskId: string;
  messages: number;
  media: number;
  existed: boolean;
  upToDate?: boolean;
}

export interface RemoteTools {
  rclone: boolean;
  winFsp: boolean;
  sshfs: boolean;
  winget: boolean;
  powerShell: boolean;
  openSSH: boolean;
  sshAliases?: string[];
  rcloneRemotes?: string[];
}

export type ToastKind = "success" | "error" | "warning" | "info";

export interface ToastAction {
  label: string;
  run: () => void;
}
