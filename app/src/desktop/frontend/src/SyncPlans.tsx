import { TaskChatButton, TaskChatContext } from "./TaskChatButton";
import { useCallback, useContext, useDeferredValue, useEffect, useLayoutEffect, useMemo, useRef, useState, type FormEvent, type MouseEvent as ReactMouseEvent } from "react";
import { createPortal } from "react-dom";
import { AlertCircle, ArrowLeft, ArrowUpRight, CalendarCheck, CalendarClock, Check, CheckCircle2, ChevronLeft, ChevronRight, Clock, Copy, Crosshair, Database, Ellipsis, FileText, Image, ListChecks, Loader2, Megaphone, MessageCircle, Music, Pause, Pencil, Play, Plus, RefreshCw, Search, SkipForward, Square, Trash2, UsersRound, Video, X } from "lucide-react";
import { openContextMenu, type ContextMenuItem } from "./ContextMenu";
import { ConfirmDialog } from "./ConfirmDialog";
import { bytes, dateTime, duration, rate, rateParts } from "./format";
import { chatPlanOwners, matchesOnlineChatFilter, matchesOnlineChatSearch, ONLINE_CHAT_FILTERS, onlineChatOwnership, onlineChatTypeMeta, type OnlineChatFilter } from "./onlineChatFilters";
import { call } from "./rpc";
import { Select } from "./Select";
import type { Bootstrap, OnlineChat, OnlineChats, TaskInfo } from "./types";
import "./SyncPlans.css";

const WEEKDAYS = ["日", "一", "二", "三", "四", "五", "六"];
const WEEKDAY_ORDER = [1, 2, 3, 4, 5, 6, 0];
const CHAT_PAGE_SIZE = 30;
const FREQUENCY_OPTIONS = [{ value: "daily", label: "每天" }, { value: "weekly", label: "每周" }];
const SCOPE_OPTIONS = [
  { value: "30d", label: "最近 30 天" },
  { value: "now", label: "从现在开始" },
  { value: "all", label: "全部历史" },
];
const ARCHIVE_FILTERS = [
  ...ONLINE_CHAT_FILTERS.map(({ key, label }) => ({ value: key, label: key === "all" ? "全部聊天" : label })),
  { value: "owned", label: "我拥有的" },
  { value: "selected", label: "已选聊天" },
];
type ArchiveChatFilter = OnlineChatFilter | "owned" | "selected";
type ArchiveChatSort = "recent" | "name" | "name-desc" | "archived";
const ARCHIVE_SORT_OPTIONS = [
  { value: "recent", label: "最近活跃" },
  { value: "name", label: "名称 A–Z" },
  { value: "name-desc", label: "名称 Z–A" },
  { value: "archived", label: "最近归档" },
];
const MEDIA = [
  { kind: "image", label: "图片", icon: Image }, { kind: "video", label: "视频", icon: Video },
  { kind: "audio", label: "音频", icon: Music }, { kind: "file", label: "文件", icon: FileText },
] as const;

type MediaKind = typeof MEDIA[number]["kind"];
type FirstScope = "30d" | "now" | "all";
type Schedule = { frequency: "daily" | "weekly"; time: string; weekday?: number; weekdays?: number[] };
type PlanState = "idle" | "paused" | "queued" | "running" | "pausing" | "retrying" | "blocked" | "failed" | "partial" | "stopping" | "stopped" | "succeeded" | "skipping" | "skipped";

interface Target {
  peer: string;
  slug?: string;
  name?: string;
  state?: PlanState;
  cursor?: number;
  lastSuccessAt?: string;
  addedMessages?: number;
  addedMedia?: number;
  missing?: number;
  taskId?: string;
  message?: string;
  retryCount?: number;
}

interface Draft {
  id?: string;
  name: string;
  schedule: Schedule;
  targets: Target[];
  enabled: boolean;
  firstScope: FirstScope;
  mediaKinds: MediaKind[];
  includeHistory: boolean;
  maxRetries?: number;
}

interface Plan extends Draft {
  id: string;
  libraryId: string;
  libraryLabel: string;
  namespace: string;
  revision?: number;
  nextRunAt?: string;
  activeRunId?: string;
  state: PlanState;
  blockedReason?: string;
  message?: string;
}

interface PlanRun {
  id: string;
  planId: string;
  planName: string;
  trigger: string;
  state: PlanState;
  scheduledAt?: string;
  startedAt?: string;
  finishedAt?: string;
  revision?: number;
  retryAt?: string;
  message?: string;
  blockedReason?: string;
  targets?: Target[];
}

interface PlanList {
  plans?: Plan[];
  runs?: PlanRun[];
  currentLibraryId?: string;
  error?: string;
}

const STATES: Record<PlanState, { label: string; tone: string }> = {
  idle: { label: "待运行", tone: "" }, paused: { label: "已暂停", tone: "paused" },
  queued: { label: "排队中", tone: "running" }, running: { label: "运行中", tone: "running" }, pausing: { label: "正在暂停", tone: "paused" },
  retrying: { label: "等待重试", tone: "partial" }, blocked: { label: "需要处理", tone: "partial" },
  failed: { label: "失败", tone: "failed" }, partial: { label: "部分完成", tone: "partial" }, stopping: { label: "正在停止", tone: "running" }, stopped: { label: "已停止", tone: "stopped" },
  succeeded: { label: "完成", tone: "done" },
  skipping: { label: "正在跳过", tone: "paused" }, skipped: { label: "已跳过", tone: "stopped" },
};

const REASONS: Record<string, string> = {
  library: "请打开此计划绑定的档案库后重试。",
  account: "请登录此计划绑定的 Telegram 账号后重试。",
  session: "Telegram 会话不可用。请重新登录后重试。",
  remote: "远程档案库暂不可用。请重新连接后重试。",
  readOnly: "档案库不可写。请检查目录权限后重试。",
  target: "有聊天不可用。请检查 Telegram 中的访问权限或编辑计划。",
  busy: "其他任务正在使用档案库。",
  space: "档案库可用空间不足。请释放空间后重试。",
  network: "Telegram 网络连接异常。",
  floodWait: "Telegram 限流。计划会在等待结束后继续。",
  history: "无法确认聊天历史，请刷新在线聊天后重试。",
  media: "仍有媒体未能补齐，请查看任务详情后重试。",
};

const PLAN_METHOD = {
  run: "syncPlanRunNow", pause: "syncPlanPause", resume: "syncPlanResume", stop: "syncPlanStop",
  pauseRun: "syncPlanPauseRun", resumeRun: "syncPlanResumeRun", restartFull: "syncPlanRestartFull", retry: "syncPlanRetry", delete: "syncPlanDelete",
} as const;
type PlanAction = keyof typeof PLAN_METHOD;
const ACTION_MESSAGES: Record<PlanAction, string> = {
  run: "同步已加入队列", pause: "已暂停定时运行", resume: "已恢复定时运行", stop: "已请求停止本次运行",
  pauseRun: "正在暂停本轮", resumeRun: "已从断点继续本轮", restartFull: "已放弃断点并开始更新全量", retry: "重试已加入队列", delete: "已删除同步计划",
};

function draftFromPlan(plan?: Plan): Draft {
  if (!plan) return { name: "", schedule: { frequency: "daily", time: "02:00", weekday: 1 }, targets: [], enabled: true, firstScope: "all", mediaKinds: MEDIA.map(({ kind }) => kind), includeHistory: true, maxRetries: 3 };
  return { id: plan.id, name: plan.name, schedule: plan.schedule, targets: plan.targets ?? [], enabled: plan.enabled, firstScope: plan.firstScope || "30d", mediaKinds: plan.mediaKinds ?? [], includeHistory: plan.includeHistory, maxRetries: plan.maxRetries ?? 3 };
}

function scheduleText(schedule: Schedule) {
  if (schedule.frequency === "daily") return `每天 ${schedule.time}`;
  const days = schedule.weekdays ?? [schedule.weekday ?? 1];
  const names = WEEKDAY_ORDER.filter((day) => days.includes(day)).map((day) => WEEKDAYS[day]);
  return names.length ? `每周${names.join("、")} ${schedule.time}` : "请选择执行日";
}

function when(value: string | undefined, fallback: string) {
  return value && !value.startsWith("0001-") ? dateTime(value).replace(/:\d{2}$/, "") : fallback;
}

function mediaText(kinds: MediaKind[]) {
  const labels = MEDIA.filter((entry) => kinds.includes(entry.kind)).map((entry) => entry.label);
  return labels.length ? `消息 · ${labels.join("、")}` : "仅消息";
}

function Status({ state, label }: { state: PlanState; label?: string }) {
  const entry = STATES[state] ?? { label: state, tone: "" };
  return <span className={`task-state plan-status ${entry.tone}`}>{state === "running" || state === "stopping" || state === "pausing" || state === "skipping" ? <Loader2 size={12} className="spin" /> : <span className="plan-status-dot" />}{label ?? entry.label}</span>;
}

export interface SyncPlanLocation {
  planId: string;
  runId?: string;
  failedOnly?: boolean;
}

type RunAction = "retry" | "stop" | "run" | "pause-run" | "resume-run";
const RUN_ACTIONS = {
  retry: { label: "重试失败项", icon: RefreshCw },
  stop: { label: "停止本次", icon: Square },
  run: { label: "立即运行", icon: Play },
  "pause-run": { label: "暂停本轮", icon: Pause },
  "resume-run": { label: "继续本轮", icon: Play },
};

function planRunAction(plan: Plan, latest?: PlanRun): RunAction {
  if (latest?.state === "paused" && plan.activeRunId) return "resume-run";
  if (plan.activeRunId && latest?.state !== "blocked" && latest?.state !== "stopping") return "pause-run";
  if (latest && (plan.activeRunId ? latest.state === "blocked" : latest.state === "failed" || latest.state === "stopped" || latest.state === "partial")) {
    return latest.revision !== plan.revision ? "run" : "retry";
  }
  return plan.activeRunId ? "stop" : "run";
}

function PlanRunButton({ action, labelOverride, primary, disabled, onAct }: { action: RunAction; labelOverride?: string; primary?: boolean; disabled: boolean; onAct: (action: PlanAction) => void }) {
  const { label, icon: Icon } = RUN_ACTIONS[action];
  const displayLabel = labelOverride ?? (action === "retry" && !primary ? "重试" : label);
  const planAction: PlanAction = action === "pause-run" ? "pauseRun" : action === "resume-run" ? "resumeRun" : action;
  return <button type="button" className={`btn ${action === "stop" ? "stop-action" : primary && action !== "pause-run" ? "primary" : ""}`}
    data-tip={action === "retry" ? "重试最近一轮未完成的聊天" : action === "pause-run" ? "暂停当前轮次并保留断点" : action === "resume-run" ? "从当前断点继续，不重新扫描" : undefined} disabled={disabled} onClick={() => onAct(planAction)}>
    <Icon size={14} /> {displayLabel}
  </button>;
}

function PlanSecondaryActions({ plan, action, busy, canPreview = false, onPreview, onAct, onDelete, inline = false, includeManage = true }: {
  plan: Plan;
  action: RunAction;
  busy: boolean;
  canPreview?: boolean;
  onPreview?: () => void;
  onAct: (action: PlanAction) => void;
  onDelete: () => void;
  inline?: boolean;
  includeManage?: boolean;
}) {
  return <>
    {!plan.activeRunId && action === "retry" && <button type="button" className={inline ? "btn ghost" : undefined} disabled={busy} data-tip="不沿用上一轮失败记录，重新全量运行本计划的全部聊天" onClick={() => onAct("run")}>
      <RefreshCw size={14} /> 更新全量
    </button>}
    {plan.activeRunId && action === "resume-run" && <button type="button" className={inline ? "btn ghost" : undefined} disabled={busy} data-tip="放弃当前暂停的断点轮次，立即重新全量运行" onClick={() => onAct("restartFull")}>
      <RefreshCw size={14} /> 放弃并更新全量
    </button>}
    {!plan.activeRunId && onPreview && <button type="button" className={inline ? "btn ghost" : undefined} disabled={busy || !canPreview} data-tip="先统计全部聊天的更新增量，再勾选需要同步的聊天" onClick={onPreview}>
      <ListChecks size={14} /> 统计后同步
    </button>}
    {includeManage && <>
      {plan.activeRunId && action !== "stop" && <button type="button" className={inline ? "btn ghost" : undefined} disabled={busy || plan.state === "stopping" || plan.state === "pausing"} onClick={() => onAct("stop")}>
        <Square size={14} /> 停止本次
      </button>}
      <button type="button" className={inline ? "btn ghost" : undefined} disabled={busy} onClick={() => onAct(plan.enabled ? "pause" : "resume")}>
        {plan.enabled ? <><Pause size={14} /> 暂停计划</> : <><CalendarCheck size={14} /> 恢复计划</>}
      </button>
      <button type="button" className={inline ? "btn danger" : "danger"} disabled={busy || !!plan.activeRunId} onClick={onDelete}><Trash2 size={14} /> 删除计划</button>
    </>}
  </>;
}

function PlanMoreActions({ plan, action, busy, canPreview = false, onPreview, onAct, onEdit, onDelete, onlyManage = false }: {
  plan: Plan;
  action: RunAction;
  busy: boolean;
  canPreview?: boolean;
  onPreview?: () => void;
  onAct: (action: PlanAction) => void;
  onEdit?: () => void;
  onDelete: () => void;
  onlyManage?: boolean;
}) {
  const menu = useRef<HTMLDetailsElement>(null);
  const trigger = useRef<HTMLElement>(null);
  const run = (callback: () => void) => {
    if (menu.current) menu.current.open = false;
    trigger.current?.focus({ preventScroll: true });
    callback();
  };
  return <details className="plan-more" ref={menu}
    onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false; }}
    onKeyDown={(event) => {
      if (event.key !== "Escape" || !event.currentTarget.open) return;
      event.stopPropagation();
      event.currentTarget.open = false;
      trigger.current?.focus();
    }}>
    <summary className="btn sm ghost" ref={trigger} aria-label={`${plan.name}的更多操作`}><Ellipsis size={15} aria-hidden="true" /> 更多</summary>
    <div className="plan-more-menu">
      {onlyManage ? <>
        {plan.activeRunId && action !== "stop" && <button type="button" disabled={busy || plan.state === "stopping" || plan.state === "pausing"} onClick={() => run(() => onAct("stop"))}>
          <Square size={14} /> 停止本次
        </button>}
        <button type="button" disabled={busy} onClick={() => run(() => onAct(plan.enabled ? "pause" : "resume"))}>
          {plan.enabled ? <><Pause size={14} /> 暂停计划</> : <><CalendarCheck size={14} /> 恢复计划</>}
        </button>
        <button type="button" className="danger" disabled={busy || !!plan.activeRunId} onClick={() => run(onDelete)}><Trash2 size={14} /> 删除计划</button>
      </> : <>
        {onEdit && <button type="button" disabled={busy || !!plan.activeRunId} onClick={() => run(onEdit)}><Pencil size={14} /> 编辑计划</button>}
        <PlanSecondaryActions plan={plan} action={action} busy={busy} canPreview={canPreview} onPreview={onPreview ? () => run(onPreview) : undefined} onAct={(value) => run(() => onAct(value))} onDelete={() => run(onDelete)} />
      </>}
    </div>
  </details>;
}

export function SyncPlans({ boot, tasks, location, onNavigate, onAccount, onLibrary, onRemote, onOpenTask, restoreRecoveryFocus, onRecoveryFocusHandled, toast }: {
  boot: Bootstrap | null;
  tasks: TaskInfo[];
  location: SyncPlanLocation | null;
  onNavigate: (location: SyncPlanLocation | null) => void;
  onAccount: () => void;
  onLibrary: () => void;
  onRemote: () => void;
  onOpenTask: (id: string) => void;
  restoreRecoveryFocus: boolean;
  onRecoveryFocusHandled: () => void;
  toast: (message: string, error?: boolean) => void;
}) {
  const [data, setData] = useState<PlanList | null>(null);
  const [error, setError] = useState("");
  const [editor, setEditor] = useState<Plan | "new" | null>(null);
  const [previewPlan, setPreviewPlan] = useState<Plan | null>(null);
  const [busy, setBusy] = useState("");
  const [confirmDelete, setConfirmDelete] = useState<Plan | null>(null);
  const request = useRef(0);
  const mutation = useRef(false);
  const createButton = useRef<HTMLButtonElement>(null);

  const read = useCallback(async (signal?: AbortSignal) => {
    if (mutation.current) return;
    const seq = ++request.current;
    try {
      const result = await call<PlanList>("syncPlanList", undefined, signal);
      if (seq !== request.current || signal?.aborted) return;
      setData(result);
      setError("");
    } catch (e) {
      if (seq === request.current && !signal?.aborted) setError((e as Error).message);
    }
  }, []);

  const hasActiveRun = Boolean(data?.runs?.some((r) => ["running", "queued", "retrying", "pausing", "stopping"].includes(r.state)));
  const hasActiveRunRef = useRef(hasActiveRun);
  hasActiveRunRef.current = hasActiveRun;

  useEffect(() => {
    const controller = new AbortController();
    let timer = 0;
    const poll = async () => {
      if (!document.hidden) await read(controller.signal);
      if (!controller.signal.aborted) timer = window.setTimeout(poll, hasActiveRunRef.current ? 1400 : 4000);
    };
    void poll();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [read]);

  const mutate = async (key: string, method: string, params: unknown) => {
    if (mutation.current) return false;
    mutation.current = true;
    request.current++;
    setBusy(key);
    try {
      setData(await call<PlanList>(method, params));
      setError("");
      return true;
    } finally {
      mutation.current = false;
      setBusy("");
    }
  };

  const act = async (plan: Plan, action: PlanAction) => {
    try {
      if (!await mutate(`${plan.id}:${action}`, PLAN_METHOD[action], { id: plan.id })) return;
      if (action === "delete" && location?.planId === plan.id) onNavigate(null);
      toast(ACTION_MESSAGES[action]);
    } catch (e) {
      toast((e as Error).message, true);
    }
  };

  const skipTarget = async (plan: Plan, target: Target) => {
    try {
      if (!await mutate(`${plan.id}:skip:${target.peer}`, "syncPlanSkipTarget", { id: plan.id, peer: target.peer })) return;
      const label = target.name || target.peer;
      toast(target.state === "running" ? `正在跳过「${label}」，将自动继续下一个聊天` : `已跳过「${label}」`);
    } catch (e) {
      toast((e as Error).message, true);
    }
  };

  const closeEditor = () => {
    setEditor(null);
    requestAnimationFrame(() => {
      const origin = typeof editor === "object" ? editor?.id : undefined;
      const editButton = origin ? document.getElementById(`sync-plan-edit-${origin}`) : createButton.current;
      (editButton instanceof HTMLButtonElement && !editButton.disabled ? editButton : document.getElementById("sync-plan-heading"))?.focus({ preventScroll: true });
    });
  };

  const save = async (draft: Draft, runNow: boolean) => {
    const plan = { ...draft, name: draft.name.trim(), targets: draft.targets.map(({ peer, slug, name }) => ({ peer, slug, name })) };
    if (!await mutate("save", "syncPlanSave", { plan, runNow })) return;
    closeEditor();
    toast(runNow ? "已保存计划，同步已加入队列" : "已保存同步计划");
  };

  const runsByPlan = useMemo(() => {
    const map = new Map<string, PlanRun[]>();
    for (const run of data?.runs ?? []) {
      const list = map.get(run.planId);
      if (list) list.push(run);
      else map.set(run.planId, [run]);
    }
    return map;
  }, [data?.runs]);

  const plans = data?.plans ?? [];
  const selectedPlan = plans.find((plan) => plan.id === location?.planId);
  useEffect(() => {
    if (!restoreRecoveryFocus || !data) return;
    const target = document.getElementById("sync-plan-recovery") ?? document.getElementById("sync-plan-heading");
    target?.focus();
    onRecoveryFocusHandled();
  }, [restoreRecoveryFocus, data, onRecoveryFocusHandled]);

  const openPlan = (plan: Plan) => {
    onNavigate({ planId: plan.id });
    document.querySelector(".scroll")?.scrollTo({ top: 0 });
    requestAnimationFrame(() => document.getElementById("sync-plan-heading")?.focus({ preventScroll: true }));
  };
  const closePlan = () => {
    onNavigate(null);
    requestAnimationFrame(() => (document.getElementById(`sync-plan-open-${location?.planId}`) ?? createButton.current)?.focus());
  };
  const errorNotice = (error || data?.error) && <div className="plan-inline-notice" role="alert"><AlertCircle size={15} /><span>{error || data?.error}</span><button type="button" className="btn sm ghost" onClick={() => void read()}><RefreshCw size={12} /> 重新读取</button></div>;
  const deletion = <ConfirmDialog compact open={!!confirmDelete} title={`删除计划「${confirmDelete?.name ?? ""}」？`} message="将停止定时运行。已归档的消息、媒体和任务记录会保留。" confirmLabel="删除计划" danger onCancel={() => setConfirmDelete(null)} onConfirm={() => { const plan = confirmDelete; setConfirmDelete(null); if (plan) void act(plan, "delete"); }} />;
  const previewDialog = previewPlan && <PlanPreviewDialog
    plan={previewPlan}
    onClose={() => setPreviewPlan(null)}
    onStarted={async (peers, previews) => {
      const targetPlan = previewPlan;
      if (!await mutate(`${targetPlan.id}:preview-run`, "syncPlanRunNow", { id: targetPlan.id, peers, previews })) return false;
      setPreviewPlan(null);
      onNavigate({ planId: targetPlan.id });
      toast(`同步已加入队列（${peers.length} 个聊天）`);
      return true;
    }}
  />;

  const openChatDetail = useContext(TaskChatContext);
  if (editor) return <PlanEditor plan={editor === "new" ? undefined : editor} plans={plans} boot={boot} currentLibraryId={data?.currentLibraryId} saving={busy === "save"} onAccount={onAccount} onCancel={closeEditor} onSave={save} />;
  if (location) return <section className="plan-subpage">
    {errorNotice}
    {selectedPlan ? <TaskChatContext.Provider value={selectedPlan.libraryId === data?.currentLibraryId ? openChatDetail : null}>
      <PlanDetails plan={selectedPlan} runs={runsByPlan.get(selectedPlan.id) ?? []} tasks={tasks} location={location} busy={!!busy}
      canPreview={selectedPlan.libraryId === data?.currentLibraryId && !!boot?.hasSession}
      onPreview={() => setPreviewPlan(selectedPlan)}
      onNavigate={onNavigate} onBack={closePlan} onEdit={() => setEditor(selectedPlan)} onAct={(action) => void act(selectedPlan, action)}
      onSkipTarget={(target) => void skipTarget(selectedPlan, target)}
      onDelete={() => setConfirmDelete(selectedPlan)} onAccount={onAccount} onLibrary={onLibrary} onRemote={onRemote} onOpenTask={onOpenTask} /></TaskChatContext.Provider> : <>
      <header className="plan-detail-title-line"><button type="button" className="icon-btn plan-page-back" onClick={closePlan} aria-label="返回同步计划" data-tip="返回同步计划"><ArrowLeft size={17} /></button><h1 id="sync-plan-heading" tabIndex={-1}>同步计划</h1></header>
      {data ? <div className="panel task-empty"><p>该同步计划已不存在。</p></div> :
        !error && <div className="panel plan-loading" role="status" aria-label="正在读取同步计划"><div><span className="skeleton-line w-160" /><span className="skeleton-line w-80" /></div></div>}
    </>}
    {deletion}
    {previewDialog}
  </section>;

  return <>
    <div className="plan-toolbar">
      {data && <p>{plans.length} 个计划 <span aria-hidden="true">·</span> {plans.filter((plan) => plan.enabled).length} 个已启用</p>}
      <button ref={createButton} type="button" className="btn primary" disabled={!boot?.libraryRoot || !!busy} onClick={() => setEditor("new")}><Plus size={15} /> 新建计划</button>
    </div>
    {errorNotice}
    {!data && !error && <div className="panel plan-loading" role="status" aria-label="正在读取同步计划">{[0, 1, 2].map((i) => <div key={i}><span className="skeleton-line w-160" /><span className="skeleton-line w-80" /></div>)}</div>}
    {data && (plans.length ? <section className="panel plan-list" aria-label="同步计划">
      <div className="plan-list-heading" aria-hidden="true"><span>计划 / 同步频率</span><span>状态</span><span>下次运行</span><span>最近运行</span><span>操作</span></div>
      {plans.map((plan) => {
        const latest = runsByPlan.get(plan.id)?.[0];
        const action = planRunAction(plan, latest);
        return <article className="plan-item" key={plan.id}>
          <div className="plan-row">
            <button id={`sync-plan-open-${plan.id}`} type="button" className="plan-row-title" onClick={() => openPlan(plan)}>
              <span className="plan-row-icon"><CalendarClock size={17} /></span>
              <span className="plan-row-name"><b data-tip={plan.name}>{plan.name}</b><span className="plan-row-meta" data-tip={plan.libraryLabel}>{plan.targets?.length ?? 0} 个聊天 · {scheduleText(plan.schedule)}{plan.libraryLabel && ` · ${plan.libraryLabel}`}</span></span>
            </button>
            <Status state={plan.state} />
            <div className="plan-row-time plan-next-run"><span className="plan-time-label">下次运行</span><b>{plan.enabled ? when(plan.nextRunAt, "待排程") : "已暂停"}</b></div>
            <div className="plan-row-time plan-last-run"><span className="plan-time-label">最近运行</span><b>{when(latest?.startedAt || latest?.scheduledAt, latest ? "等待开始" : "尚未运行")}</b>{latest && latest.state !== plan.state && <span className="plan-last-result">{STATES[latest.state]?.label ?? latest.state}</span>}</div>
            <div className="plan-row-actions">
              <PlanRunButton action={action} labelOverride={action === "retry" ? "重试" : undefined} disabled={!!busy || plan.state === "stopping" || plan.state === "pausing"} onAct={(value) => void act(plan, value)} />
              <PlanMoreActions plan={plan} action={action} busy={!!busy}
                canPreview={plan.libraryId === data?.currentLibraryId && !!boot?.hasSession}
                onPreview={() => setPreviewPlan(plan)}
                onAct={(value) => void act(plan, value)}
                onEdit={() => { onNavigate({ planId: plan.id }); setEditor(plan); }} onDelete={() => setConfirmDelete(plan)} />
            </div>
          </div>
        </article>;
      })}
    </section> : <section className="panel task-empty large">
      <CalendarClock size={28} /><p>还没有同步计划</p><span>选择聊天、同步内容与运行时间，让 TAK 按计划归档。</span>
    </section>)}
    {deletion}
    {previewDialog}
  </>;
}

function runTrigger(run: PlanRun) {
  return run.trigger === "manual" ? "手动运行" : run.trigger === "retry" ? "重试" : "定时运行";
}

function runDate(run: PlanRun) {
  return when(run.startedAt || run.scheduledAt, "等待开始");
}

function PlanDetails({ plan, runs, tasks, location, busy, canPreview, onPreview, onNavigate, onBack, onEdit, onAct, onSkipTarget, onDelete, onAccount, onLibrary, onRemote, onOpenTask }: {
  plan: Plan;
  runs: PlanRun[];
  tasks: TaskInfo[];
  location: SyncPlanLocation;
  busy: boolean;
  canPreview: boolean;
  onPreview: () => void;
  onNavigate: (location: SyncPlanLocation) => void;
  onBack: () => void;
  onEdit: () => void;
  onAct: (action: PlanAction) => void;
  onSkipTarget: (target: Target) => void;
  onDelete: () => void;
  onAccount: () => void;
  onLibrary: () => void;
  onRemote: () => void;
  onOpenTask: (id: string) => void;
}) {
  const latest = runs[0];
  const mediaKinds = plan.mediaKinds ?? [];
  const historyMediaStatus = mediaKinds.length === 0 ? "不适用" : plan.includeHistory ? "已开启" : "未开启";
  const failedOnly = !!runs.length && !!location.failedOnly;
  const isAttentionRun = (item?: PlanRun) => item?.state === "failed" || item?.state === "partial";
  const visible = failedOnly ? runs.filter(isAttentionRun) : runs;
  const run = visible.find((item) => item.id === location.runId) ?? visible[0];
  const action = planRunAction(plan, latest);
  const currentReason = plan.blockedReason !== latest?.blockedReason ? plan.blockedReason : undefined;
  const recoveryFor = (reason?: string) => reason === "remote" ? { label: "重连档案库", open: onRemote } :
    reason === "library" ? { label: "前往档案管理", open: onLibrary } :
    reason === "account" || reason === "session" ? { label: "重新登录", open: onAccount } : null;
  const currentRecovery = recoveryFor(currentReason);
  const recovery = run && run.id === latest?.id && !currentRecovery ? recoveryFor(run.blockedReason) : null;
  const message = run?.message || REASONS[run?.blockedReason || ""];
  const targets = useMemo(() => run?.targets ?? [], [run]);
  const taskById = useMemo(() => new Map(tasks.map((task) => [task.id, task])), [tasks]);
  const runTasks = useMemo(() => tasks.filter((task) => task.kind === "sync-plan" && task.planRunId === run?.id), [tasks, run?.id]);
  const targetTasks = useMemo(() => targets.map((target) => target.taskId ? taskById.get(target.taskId) : undefined).filter((task): task is TaskInfo => !!task), [targets, taskById]);
  const speedNow = runTasks.reduce((sum, task) => sum + (task.state === "running" ? task.speedNow ?? 0 : 0), 0);
  const downloadedBytes = runTasks.reduce((sum, task) => sum + (task.bytes ?? 0), 0);
  const activeElapsedMs = runTasks.reduce((sum, task) => sum + (task.elapsedMs ?? 0), 0);
  const avgSpeed = activeElapsedMs > 0 ? downloadedBytes * 1000 / activeElapsedMs : 0;
  const totalBytes = targetTasks.reduce((sum, task) => sum + (task.planBytes || task.totalBytes || 0), 0);
  const mediaTotals = MEDIA.map(({ kind }) => targetTasks.reduce((sum, task) => sum + (kind === "image" ? task.images ?? 0 : kind === "video" ? task.videos ?? 0 : kind === "audio" ? task.audio ?? 0 : task.files ?? 0), 0));
  const [speedSamples, setSpeedSamples] = useState<number[]>([]);
  useEffect(() => setSpeedSamples([]), [run?.id]);
  useEffect(() => {
    if (run?.state !== "running") return;
    setSpeedSamples((current) => [...current.slice(-39), speedNow]);
  }, [run?.id, run?.state, speedNow]);
  const sparkValues = speedSamples.length > 1 ? speedSamples : [0, speedNow];
  const sparkMax = Math.max(1, ...sparkValues);
  const sparkPoints = sparkValues.map((value, index) => `${(index / Math.max(1, sparkValues.length - 1) * 100).toFixed(2)},${(26 - Math.min(1, value / sparkMax) * 24).toFixed(2)}`).join(" ");
  const speedParts = rateParts(speedNow);
  const failedCount = targets.filter((target) => target.state === "failed").length;
  const partialCount = targets.filter((target) => target.state === "partial").length;
  const elapsed = run?.startedAt && run.finishedAt ? Date.parse(run.finishedAt) - Date.parse(run.startedAt) : 0;
  const activeRun = useMemo(() => (plan.activeRunId ? runs.find((item) => item.id === plan.activeRunId) : undefined), [runs, plan.activeRunId]);
  const activeTarget = useMemo(() => {
    const pool = activeRun?.targets ?? targets;
    return pool.find((t) => t.state === "running" || t.state === "pausing" || t.state === "skipping")
      ?? pool.find((t) => t.state === "retrying" || t.state === "blocked");
  }, [activeRun, targets]);
  const [highlightedPeer, setHighlightedPeer] = useState("");
  const pendingLocatePeer = useRef<string>("");
  const highlightTimer = useRef<number>(0);
  useEffect(() => () => window.clearTimeout(highlightTimer.current), []);

  const flashTargetRow = useCallback((peer: string) => {
    const scrollToPeer = () => {
      const selectorPeer = typeof CSS !== "undefined" && CSS.escape ? CSS.escape(peer) : peer.replace(/"/g, '\\"');
      const row = document.querySelector<HTMLTableRowElement>(`#task-plans .plan-targets tr[data-peer="${selectorPeer}"]`);
      if (row) row.scrollIntoView({ behavior: "smooth", block: "center" });
      return Boolean(row);
    };
    const found = scrollToPeer();
    setHighlightedPeer("");
    requestAnimationFrame(() => {
      setHighlightedPeer(peer);
      if (!found) requestAnimationFrame(scrollToPeer);
    });
    window.clearTimeout(highlightTimer.current);
    highlightTimer.current = window.setTimeout(() => setHighlightedPeer(""), 2000);
    return true;
  }, []);

  useEffect(() => {
    if (!pendingLocatePeer.current) return;
    if (flashTargetRow(pendingLocatePeer.current)) {
      pendingLocatePeer.current = "";
    }
  }, [run?.id, targets, flashTargetRow]);

  const locateCurrentTarget = () => {
    if (!activeTarget) return;
    if (activeRun && run?.id !== activeRun.id) {
      pendingLocatePeer.current = activeTarget.peer;
      onNavigate({ ...location, failedOnly: false, runId: activeRun.id });
      return;
    }
    if (!flashTargetRow(activeTarget.peer)) {
      pendingLocatePeer.current = activeTarget.peer;
    }
  };
  const selectRun = (runId: string) => onNavigate({ ...location, runId });
  const filterRuns = (failedOnly: boolean) => {
    const next = failedOnly && !isAttentionRun(run) ? runs.find(isAttentionRun) : run;
    onNavigate({ ...location, failedOnly, runId: next?.id ?? location.runId });
  };

  return <>
    <div className="plan-detail-toolbar" role="group" aria-label="计划操作">
      <button type="button" className="btn ghost plan-detail-back" onClick={onBack}><ArrowLeft size={15} /> 返回同步计划</button>
      <div className="plan-row-actions plan-detail-actions">
        <button id={`sync-plan-edit-${plan.id}`} type="button" className="btn" disabled={busy || !!plan.activeRunId} onClick={onEdit}><Pencil size={14} /> 编辑计划</button>
        <PlanSecondaryActions plan={plan} action={action} busy={busy} canPreview={canPreview} onPreview={onPreview} onAct={onAct} onDelete={onDelete} inline includeManage={false} />
        <PlanMoreActions plan={plan} action={action} busy={busy} onAct={onAct} onDelete={onDelete} onlyManage />
        <PlanRunButton primary action={action} labelOverride={action === "retry" && latest?.state === "partial" ? "重试未完成" : undefined} disabled={busy || plan.state === "stopping" || plan.state === "pausing"} onAct={onAct} />
      </div>
    </div>
    <header className="panel plan-detail-heading">
      <div className="plan-detail-title-line">
        <h1 id="sync-plan-heading" tabIndex={-1}>{plan.name}</h1>
      </div>
      <dl className="plan-detail-meta">
        <div>
          <dt><Database size={15} aria-hidden="true" />目标档案库</dt>
          <dd className="plan-detail-library" data-tip={plan.libraryLabel}>{plan.libraryLabel || "档案库"}</dd>
          <dd>{plan.targets?.length ?? 0} 个聊天</dd>
        </div>
        <div>
          <dt><CalendarClock size={15} aria-hidden="true" />运行时间</dt>
          <dd>{scheduleText(plan.schedule)}</dd>
          <dd>{plan.enabled ? `下次运行 ${when(plan.nextRunAt, "待排程")}` : "定时运行已暂停"}</dd>
        </div>
        <div>
          <dt><MessageCircle size={15} aria-hidden="true" />同步内容</dt>
          <dd>{mediaText(mediaKinds)}</dd>
          <dd>历史媒体补齐 · {historyMediaStatus}</dd>
        </div>
      </dl>
    </header>
    {currentReason && <div className="plan-inline-notice plan-run-notice is-warn" role="status">
      <AlertCircle size={16} /><span>{plan.message || REASONS[currentReason]}</span>
      {currentRecovery && <button id="sync-plan-recovery" type="button" className="btn sm ghost" onClick={() => { if (run) selectRun(run.id); currentRecovery.open(); }}>{currentRecovery.label} <ArrowUpRight size={13} /></button>}
    </div>}
    {activeRun && activeTarget && (
      <div className="plan-active-banner" role="status" aria-live="polite">
        <Loader2 size={14} className={activeTarget.state === "running" ? "spin" : ""} />
        <span>
          正在执行：<b>{activeTarget.name || activeTarget.peer}</b>
          {activeTarget.state === "retrying" ? "（等待重试）" : activeTarget.state === "blocked" ? "（等待处理）" : ""}
        </span>
        <button type="button" className="btn sm ghost plan-locate-btn" onClick={locateCurrentTarget}>
          <Crosshair size={13} /> 定位当前任务
        </button>
      </div>
    )}
    <div className="plan-history-heading"><h2>运行历史</h2>{!!runs.length && <span aria-live="polite">{failedOnly ? `${visible.length} / ` : ""}{runs.length} 轮</span>}</div>
    {runs.length ? <div className="plan-history">
      <aside className="panel plan-run-nav" aria-label="运行记录">
        <h3>运行记录</h3>
        <div className="plan-run-filter" role="group" aria-label="筛选运行记录">
          <button type="button" aria-pressed={!failedOnly} onClick={() => filterRuns(false)}>全部运行</button>
          <button type="button" aria-pressed={failedOnly} onClick={() => filterRuns(true)}>需关注</button>
        </div>
        <div className="plan-run-options">
          {visible.map((item) => <button key={item.id} type="button" className="plan-run-option" aria-pressed={run?.id === item.id} onClick={() => selectRun(item.id)}>
            <time>{runDate(item)}</time><span><small>{runTrigger(item)}{item === latest && " · 最新"}</small><Status state={item.state} /></span>
          </button>)}
        </div>
        {!!run && <div className="plan-run-compact"><Select ariaLabel="选择运行记录" options={visible.map((item) => ({ value: item.id, label: `${runDate(item)} · ${STATES[item.state]?.label ?? item.state}` }))} value={run.id} onChange={selectRun} /></div>}
      </aside>
      {run ? <section className="panel plan-run-result" aria-label="本轮运行结果">
        <header><div><h3>本轮运行结果</h3><p><time>{runDate(run)}</time> · {runTrigger(run)}{elapsed > 0 && ` · 耗时 ${duration(elapsed).replace(/h/g, " 小时").replace(/m/g, " 分").replace(/s/g, " 秒")}`}</p></div>
          <Status state={run.state} label={run.state === "failed" && failedCount ? `${failedCount} 个聊天失败` : run.state === "partial" && partialCount ? `${partialCount} 个聊天部分完成` : undefined} />
        </header>
        {(recovery || run.retryAt || (message && (run.state === "failed" || run.state === "blocked" || run.state === "retrying"))) && (
          <div className={`plan-inline-notice plan-run-notice${run.state === "failed" ? " is-failed" : run.state === "blocked" || run.state === "retrying" || run.state === "partial" ? " is-warn" : ""}`} role="status">
            <AlertCircle size={16} /><span>{message}{run.retryAt && ` 下次重试 ${when(run.retryAt, "待排程")}。`}</span>
            {recovery && <button id="sync-plan-recovery" type="button" className="btn sm ghost" onClick={() => { selectRun(run.id); recovery.open(); }}>{recovery.label} <ArrowUpRight size={13} /></button>}
          </div>
        )}
        {!!targets.length && <>
          <dl className="plan-run-totals four" aria-label="本轮汇总">
            {([{ field: "addedMessages", label: "新增消息", unit: "条" }, { field: "addedMedia", label: "新增媒体", unit: "个" }] as const).map(({ field, label, unit }) => {
              const total = targets.reduce((sum, target) => sum + (target[field] ?? 0), 0);
              return <div key={field}><dt>{label}</dt><dd>{total.toLocaleString()} <span>{unit}</span></dd></div>;
            })}
            <div data-tip="仅统计已创建任务的聊天；未开始的聊天尚未扫描"><dt>已规划大小</dt><dd>{totalBytes > 0 ? bytes(totalBytes) : "—"}<span>{targetTasks.length}/{targets.length} 个聊天</span></dd></div>
            <div><dt>剩余缺失</dt><dd className={targets.reduce((sum, target) => sum + (target.missing ?? 0), 0) > 0 ? "warn" : undefined}>{targets.reduce((sum, target) => sum + (target.missing ?? 0), 0).toLocaleString()} <span>个</span></dd></div>
          </dl>
          {targetTasks.length > 0 && <>
            <div className="plan-run-media" aria-label="本轮媒体构成" data-tip={targetTasks.length < targets.length ? "部分聊天任务记录已清理，媒体与大小仅统计可用的最新任务" : undefined}>
              {MEDIA.map(({ kind, label, icon: Icon }, index) => <div key={kind}><span className={`plan-media-icon ${kind}`}><Icon size={14} /></span><span>{label}</span><b>{mediaTotals[index].toLocaleString()}</b><small>个</small></div>)}
            </div>
          </>}
          {runTasks.length > 0 && <div className="plan-run-speed-grid" aria-label="本轮下载速度">
            <div className={`plan-speed-card ${run.state === "running" ? "running" : ""}`}>
              <span className="download-meter-label"><i />实时速度</span>
              <div className="download-meter-value"><b>{speedParts.value}</b><em>{speedParts.unit}</em></div>
              <svg className="download-meter-spark" viewBox="0 0 100 28" preserveAspectRatio="none" aria-hidden="true"><polygon points={`0,28 ${sparkPoints} 100,28`} /><polyline points={sparkPoints} vectorEffect="non-scaling-stroke" /></svg>
            </div>
            <div className="plan-speed-card average"><span>平均速度</span><b>{rate(avgSpeed)}</b><small>累计 {bytes(downloadedBytes)} · 活跃 {duration(activeElapsedMs)}</small></div>
          </div>}
        </>}
        {targets.length ? (
          <TargetSection
            targets={targets}
            tasks={taskById}
            maxRetries={plan.maxRetries ?? 3}
            highlightedPeer={highlightedPeer}
            activeTarget={activeTarget}
            onLocateActive={locateCurrentTarget}
            isRetryRun={run.trigger === "retry"}
            runStartedAt={run.startedAt}
            canSkipRun={Boolean(run && run.id === plan.activeRunId && run.state !== "stopping" && run.state !== "stopped" && run.state !== "succeeded" && run.state !== "failed" && run.state !== "partial")}
            busy={busy}
            onSkipTarget={onSkipTarget}
            onOpenTask={(id) => { selectRun(run.id); onOpenTask(id); }}
          />
        ) : <p className="plan-run-empty muted">本轮还没有逐聊天结果。</p>}
      </section> : <div className="panel plan-run-empty task-empty"><p>没有失败或部分完成的运行记录</p><button type="button" className="btn sm" onClick={() => filterRuns(false)}>查看全部结果</button></div>}
    </div> : <>
      <div className="panel task-empty"><p>计划尚未运行</p><span>运行后可在这里查看逐聊天结果与任务详情。</span></div>
      <TargetTable targets={plan.targets ?? []} tasks={taskById} onOpenTask={onOpenTask} />
    </>}
  </>;
}

function isSkippableTargetState(state?: PlanState): boolean {
  return state === "queued" || state === "running" || state === "retrying" || state === "blocked" || state === "paused";
}

type TargetViewFilter = "current" | "done" | "skipped" | "all";

function isInheritedDoneTarget(t: Target, isRetryRun: boolean, runStartMs: number): boolean {
  if (!isRetryRun || t.state !== "succeeded") return false;
  if (!runStartMs || Number.isNaN(runStartMs)) return true;
  if (!t.lastSuccessAt) return false;
  const doneMs = Date.parse(t.lastSuccessAt);
  return !Number.isNaN(doneMs) && doneMs < runStartMs;
}

function TargetSection({
  targets,
  tasks,
  maxRetries = 3,
  highlightedPeer = "",
  activeTarget,
  onLocateActive,
  isRetryRun = false,
  runStartedAt,
  canSkipRun = false,
  busy = false,
  onSkipTarget,
  onOpenTask,
}: {
  targets: Target[];
  tasks: Map<string, TaskInfo>;
  maxRetries?: number;
  highlightedPeer?: string;
  activeTarget?: Target;
  onLocateActive?: () => void;
  isRetryRun?: boolean;
  runStartedAt?: string;
  canSkipRun?: boolean;
  busy?: boolean;
  onSkipTarget?: (target: Target) => void;
  onOpenTask: (id: string) => void;
}) {
  const runStartMs = runStartedAt ? Date.parse(runStartedAt) : 0;
  const inheritedDoneTargets = targets.filter((t) => isInheritedDoneTarget(t, isRetryRun, runStartMs));
  const skippedTargets = targets.filter((t) => t.state === "skipped");
  const currentTargets = targets.filter((t) => t.state !== "skipped" && !isInheritedDoneTarget(t, isRetryRun, runStartMs));
  const hasGroups = inheritedDoneTargets.length > 0 || skippedTargets.length > 0;
  const [view, setView] = useState<TargetViewFilter>("current");

  // Auto-switch away from empty/hidden view when locate points into another bucket or bucket disappears.
  const effectiveView: TargetViewFilter = !hasGroups
    ? "all"
    : view === "done" && inheritedDoneTargets.length === 0
      ? "current"
      : view === "skipped" && skippedTargets.length === 0
        ? "current"
        : view;

  const locateBucketOf = (peer: string): TargetViewFilter | null =>
    currentTargets.some((t) => t.peer === peer)
      ? "current"
      : inheritedDoneTargets.some((t) => t.peer === peer)
        ? "done"
        : skippedTargets.some((t) => t.peer === peer)
          ? "skipped"
          : null;

  const locatedBucket = highlightedPeer ? locateBucketOf(highlightedPeer) : null;
  const activeView: TargetViewFilter = locatedBucket && effectiveView !== "all" && effectiveView !== locatedBucket
    ? locatedBucket
    : effectiveView;

  const handleLocate = () => {
    if (activeTarget) {
      const bucket = locateBucketOf(activeTarget.peer);
      if (bucket && view !== "all" && view !== bucket) setView(bucket);
    }
    onLocateActive?.();
  };

  useEffect(() => {
    if (!highlightedPeer) return;
    const selectorPeer = typeof CSS !== "undefined" && CSS.escape ? CSS.escape(highlightedPeer) : highlightedPeer.replace(/"/g, '\\"');
    const row = document.querySelector<HTMLTableRowElement>(`#task-plans .plan-targets tr[data-peer="${selectorPeer}"]`);
    row?.scrollIntoView({ behavior: "smooth", block: "center" });
  }, [highlightedPeer, activeView]);

  const visibleTargets = activeView === "current"
    ? currentTargets
    : activeView === "done"
      ? inheritedDoneTargets
      : activeView === "skipped"
        ? skippedTargets
        : targets;

  const summaryText = hasGroups && activeView === "current"
    ? `${currentTargets.length.toLocaleString()} / ${targets.length.toLocaleString()} 个聊天`
    : `${visibleTargets.length.toLocaleString()} 个聊天`;

  return <>
    <div className="plan-results-heading">
      <div className="plan-results-heading-left">
        <h4>聊天结果</h4>
        <span>{summaryText}</span>
      </div>
      <div className="plan-results-heading-right">
        {hasGroups && (
          <div className="plan-target-filter" role="tablist" aria-label="筛选聊天结果">
            <button type="button" role="tab" aria-selected={activeView === "current"} onClick={() => setView("current")}>
              本轮 <span>{currentTargets.length}</span>
            </button>
            {inheritedDoneTargets.length > 0 && (
              <button type="button" role="tab" aria-selected={activeView === "done"} onClick={() => setView("done")}>
                已完成 <span>{inheritedDoneTargets.length}</span>
              </button>
            )}
            {skippedTargets.length > 0 && (
              <button type="button" role="tab" aria-selected={activeView === "skipped"} onClick={() => setView("skipped")}>
                已跳过 <span>{skippedTargets.length}</span>
              </button>
            )}
            <button type="button" role="tab" aria-selected={activeView === "all"} onClick={() => setView("all")}>
              全部 <span>{targets.length}</span>
            </button>
          </div>
        )}
        {activeTarget && onLocateActive && (
          <button type="button" className="btn sm ghost plan-locate-btn" onClick={handleLocate} data-tip={`滚动并高亮「${activeTarget.name || activeTarget.peer}」`}>
            <Crosshair size={13} /> 定位当前任务
          </button>
        )}
      </div>
    </div>
    {visibleTargets.length > 0 ? (
      <TargetTable
        targets={visibleTargets}
        tasks={tasks}
        maxRetries={maxRetries}
        highlightedPeer={highlightedPeer}
        canSkipRun={canSkipRun}
        busy={busy}
        onSkipTarget={onSkipTarget}
        onOpenTask={onOpenTask}
      />
    ) : (
      <div className="plan-targets-empty muted">
        本轮没有待处理聊天{inheritedDoneTargets.length > 0 || skippedTargets.length > 0 ? "，可切换上方标签查看其他记录。" : "。"}
      </div>
    )}
  </>;
}

function TargetTable({
  targets,
  tasks,
  maxRetries = 3,
  highlightedPeer = "",
  canSkipRun = false,
  busy = false,
  onSkipTarget,
  onOpenTask,
}: {
  targets: Target[];
  tasks: Map<string, TaskInfo>;
  maxRetries?: number;
  highlightedPeer?: string;
  canSkipRun?: boolean;
  busy?: boolean;
  onSkipTarget?: (target: Target) => void;
  onOpenTask: (id: string) => void;
}) {
  if (!targets.length) return null;
  const showActions = canSkipRun && Boolean(onSkipTarget);
  const renderRow = (target: Target) => {
    const task = target.taskId ? tasks.get(target.taskId) : undefined;
    const taskBytes = task?.planBytes || task?.totalBytes || 0;
    const canOpen = !!task;
    const open = () => { if (canOpen && target.taskId) onOpenTask(target.taskId); };
    const counts = [task?.images ?? 0, task?.videos ?? 0, task?.audio ?? 0, task?.files ?? 0];
    const canSkipThis = showActions && isSkippableTargetState(target.state);
    const statusText = target.state === "retrying" && target.retryCount
      ? `重试 ${target.retryCount}/${maxRetries}`
      : undefined;
    const isAbnormalState = target.state === "failed" || target.state === "partial" || target.state === "blocked" || target.state === "retrying" || target.state === "skipped";
    const reasonText = (target.message || task?.error || "").trim();
    const reasonHeading = target.state === "failed"
      ? "失败原因"
      : target.state === "partial"
        ? "待补齐原因"
        : target.state === "retrying"
          ? "重试原因"
          : target.state === "blocked"
            ? "等待原因"
            : target.state === "skipped"
              ? "跳过原因"
              : undefined;
    const statusTip = isAbnormalState
      ? (reasonText || (target.state === "failed" ? "同步执行失败，未记录详细错误" : undefined))
      : undefined;
    const rowTip = [statusTip, canOpen ? "点击查看该聊天的任务详情" :
      target.taskId ? "任务详情已不可用，仍可查看本轮同步结果" : ""].filter(Boolean).join("\n") || undefined;
    const rowClass = [canOpen ? "plan-target-open" : "", highlightedPeer === target.peer ? "plan-target-locate" : "", target.state === "skipped" ? "plan-target-skipped" : ""].filter(Boolean).join(" ") || undefined;
    return <tr key={target.peer} data-peer={target.peer} className={rowClass} tabIndex={canOpen ? 0 : undefined} aria-label={canOpen ? `查看 ${target.name || target.peer} 的任务详情` : undefined} onClick={open} onKeyDown={(event) => {
      if (event.target !== event.currentTarget || !canOpen || event.key !== "Enter" && event.key !== " ") return;
      event.preventDefault(); open();
    }} onContextMenu={(e) => {
      const items: ContextMenuItem[] = [
        { type: "label", label: target.name || target.peer },
        ...(canOpen ? [{
          label: "查看任务详情",
          icon: <ArrowUpRight size={14} />,
          onSelect: open,
        }] : []),
        ...(canSkipThis ? [{
          label: target.state === "running" ? "中止并跳过此聊天" : "本轮跳过此聊天",
          icon: <SkipForward size={14} />,
          onSelect: () => onSkipTarget?.(target),
        }] : []),
        { type: "divider" },
        {
          label: "复制聊天名称",
          icon: <Copy size={14} />,
          onSelect: () => void navigator.clipboard?.writeText(target.name || target.peer),
        },
        ...(reasonText ? [{
          label: "复制失败 / 状态原因",
          icon: <Copy size={14} />,
          onSelect: () => void navigator.clipboard?.writeText(reasonText),
        }] : []),
      ];
      openContextMenu(e, items);
    }} data-tip={rowTip} data-tip-heading={statusTip ? reasonHeading : undefined}>
      <td><div className="plan-target-name"><b data-tip={statusTip} data-tip-heading={statusTip ? reasonHeading : undefined}>{target.name || target.peer}</b>
        <TaskChatButton compact slug={task?.slug || target.slug} name={target.name} peer={target.peer} chatId={task?.chatId} chatType={task?.chatType} />
      </div></td>
      <td className="num">{target.addedMedia?.toLocaleString() ?? "—"}</td>
      <td>{task ? <div className="plan-target-media">{MEDIA.map(({ kind, label, icon: Icon }, index) => <span key={kind} title={`${label} ${counts[index]}`}><Icon size={12} className={`plan-media-icon ${kind}`} />{counts[index].toLocaleString()}</span>)}</div> : <span className="muted">—</span>}</td>
      <td className="num">{taskBytes > 0 ? bytes(taskBytes) : "—"}</td>
      <td className={`num ${target.missing ? "warn" : ""}`}>{target.missing?.toLocaleString() ?? "—"}</td>
      <td className="num">{task?.elapsedMs ? duration(task.elapsedMs) : "—"}</td>
      <td>{when(target.lastSuccessAt, "—")}</td>
      <td data-tip={statusTip} data-tip-heading={statusTip ? reasonHeading : undefined}>{target.state ? <Status state={target.state} label={statusText} /> : "—"}</td>
      {showActions && (
        <td className="plan-target-action-cell" onClick={(e) => e.stopPropagation()}>
          {canSkipThis ? (
            <button
              type="button"
              className="btn sm ghost plan-skip-btn"
              disabled={busy}
              data-tip={target.state === "running" ? "中止当前聊天同步并继续下一个聊天" : "本轮跳过此聊天"}
              onClick={(e) => { e.stopPropagation(); onSkipTarget?.(target); }}
            >
              <SkipForward size={12} /> 跳过
            </button>
          ) : (
            <span className="muted">—</span>
          )}
        </td>
      )}
    </tr>;
  };
  return <div className="plan-targets" tabIndex={0} aria-label="逐聊天归档结果"><table className="table">
    <thead><tr><th scope="col">聊天</th><th scope="col" className="num">新增媒体</th><th scope="col">媒体构成</th><th scope="col" className="num">计划大小</th><th scope="col" className="num">缺失</th><th scope="col" className="num">耗时</th><th scope="col">完成时间</th><th scope="col">状态</th>{showActions && <th scope="col">操作</th>}</tr></thead>
    <tbody>
      {targets.map(renderRow)}
    </tbody>
  </table></div>;
}

function PlanEditor({ plan, plans, boot, currentLibraryId, saving, onAccount, onCancel, onSave }: {
  plan?: Plan;
  plans: Plan[];
  boot: Bootstrap | null;
  currentLibraryId?: string;
  saving: boolean;
  onAccount: () => void;
  onCancel: () => void;
  onSave: (draft: Draft, run: boolean) => Promise<void>;
}) {
  const [draft, setDraft] = useState(() => draftFromPlan(plan));
  const [mediaEnabled, setMediaEnabled] = useState(() => !plan || !!plan.mediaKinds?.length);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<ArchiveChatFilter>(plan ? "selected" : "all");
  const [anchorPeer, setAnchorPeer] = useState("");
  const [folderId, setFolderId] = useState<number | null>(null);
  const [sort, setSort] = useState<ArchiveChatSort>("recent");
  const [chatPage, setChatPage] = useState(1);
  const chatList = useRef<HTMLDivElement>(null);
  const [online, setOnline] = useState<OnlineChats | null>(null);
  const [loading, setLoading] = useState(false);
  const [chatError, setChatError] = useState("");
  const [error, setError] = useState("");
  const [refreshSeq, setRefreshSeq] = useState(0);
  const [saveAndRun, setSaveAndRun] = useState(false);
  const [schedulePreview, setSchedulePreview] = useState<{ key: string; nextRunAt?: string; error?: string } | null>(null);
  const [initialLibrary] = useState(() => ({ key: boot?.libraryKey, root: boot?.libraryRoot }));
  const queryValue = useDeferredValue(query.trim().toLowerCase());
  const hasSession = !!boot?.hasSession;
  const libraryChanged = !plan && (boot?.libraryKey !== initialLibrary.key || boot?.libraryRoot !== initialLibrary.root);
  const boundLibraryOpen = !plan || plan.libraryId === currentLibraryId;
  const canFetchChats = hasSession && boundLibraryOpen && !libraryChanged;
  const libraryLabel = plan?.libraryLabel || initialLibrary.root || "尚未打开档案库";
  const selected = useMemo(() => new Set(draft.targets.map(({ peer }) => peer)), [draft.targets]);
  const planOwners = useMemo(() => chatPlanOwners(plans), [plans]);
  const { frequency, time, weekday, weekdays } = draft.schedule;
  const validTime = /^\d{2}:\d{2}$/.test(time);
  const selectedDays = useMemo(() => weekdays ?? [weekday ?? 1], [weekdays, weekday]);
  const previewDays = frequency === "weekly" ? selectedDays : undefined;
  const validDays = frequency === "daily" || selectedDays.length > 0;
  const previewKey = `${frequency}/${time}/${previewDays?.join(",") ?? ""}`;
  const preview = schedulePreview?.key === previewKey ? schedulePreview : null;

  useEffect(() => {
    if (!draft.enabled || !validTime || !validDays) return;
    const controller = new AbortController();
    const { signal } = controller;
    const timer = window.setTimeout(() => {
      void call<{ nextRunAt: string }>("syncPlanPreviewSchedule", { schedule: { frequency, time, weekdays: previewDays } }, signal).then((result) => {
        if (!signal.aborted) setSchedulePreview({ key: previewKey, nextRunAt: result.nextRunAt });
      }).catch((e: Error) => {
        if (!signal.aborted) setSchedulePreview({ key: previewKey, error: e.message });
      });
    }, 220);
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [draft.enabled, frequency, time, previewDays, validTime, validDays, previewKey]);

  useEffect(() => {
    if (!canFetchChats) { setOnline(null); setLoading(false); setChatError(""); return; }
    const controller = new AbortController();
    const { signal } = controller;
    const force = refreshSeq > 0;
    setLoading(true);
    setChatError("");
    void (async () => {
      // Only the backend can associate a namespace with the current session and library.
      const snapshot = await call<OnlineChats | null>("onlineChatsCached", undefined, signal).catch(() => null);
      if (signal.aborted) return;
      setOnline(snapshot);
      if (snapshot?.chats.length && !force) {
        setLoading(false);
        return;
      }
      try {
        const next = await call<OnlineChats>("onlineChats", { timeout: 35 }, signal);
        if (signal.aborted) return;
        setOnline(next);
        if (next.error) setChatError(next.error);
      } catch (e) {
        if (!signal.aborted) setChatError((e as Error).message);
      } finally {
        if (!signal.aborted) setLoading(false);
      }
    })();
    return () => controller.abort();
  }, [canFetchChats, refreshSeq, boot?.libraryKey]);

  const allChats = useMemo<Array<Omit<OnlineChat, "id" | "hasPhoto"> & { id?: number }>>(() => {
    const chats = online?.chats ?? [];
    const known = new Set(chats.map((chat) => chat.peer));
    return [...chats, ...draft.targets.filter((target) => !known.has(target.peer)).map((target) => ({ peer: target.peer, name: target.name || target.peer, type: "", username: "", localSlug: target.slug }))];
  }, [online?.chats, draft.targets]);
  const activeFolder = online?.folders?.find((folder) => folder.id === folderId);
  const folderPeers = useMemo(() => activeFolder ? new Set(activeFolder.peers) : null, [activeFolder]);
  const filterOptions = useMemo(() => [
    ...ARCHIVE_FILTERS,
    ...(online?.folders ?? []).map((folder) => ({ value: `folder:${folder.id}`, label: `分组 · ${folder.title}` })),
  ], [online?.folders]);
  const visible = useMemo(() => {
    const filtered = allChats.filter((chat) =>
      (folderPeers ? folderPeers.has(chat.peer) : filter === "selected" ? selected.has(chat.peer) : filter === "owned" ? onlineChatOwnership(chat) === "owned" : matchesOnlineChatFilter(chat, filter)) &&
      matchesOnlineChatSearch(chat, queryValue)
    );
    const byName = (a: (typeof allChats)[number], b: (typeof allChats)[number]) => a.name.localeCompare(b.name, "zh-CN", { numeric: true });
    if (sort === "name") return filtered.sort(byName);
    if (sort === "name-desc") return filtered.sort((a, b) => byName(b, a));
    if (sort === "archived") return filtered.sort((a, b) => (Date.parse(b.localUpdatedAt || "") || 0) - (Date.parse(a.localUpdatedAt || "") || 0));
    return filtered.sort((a, b) => (b.lastDate || 0) - (a.lastDate || 0));
  }, [allChats, selected, filter, folderPeers, queryValue, sort]);
  const pages = Math.max(1, Math.ceil(visible.length / CHAT_PAGE_SIZE));
  const page = Math.min(chatPage, pages);
  const firstChat = (page - 1) * CHAT_PAGE_SIZE;
  const pageChats = visible.slice(firstChat, firstChat + CHAT_PAGE_SIZE);
  const filtered = !!query || filter !== "all" || !!activeFolder;
  useLayoutEffect(() => {
    if (chatList.current) chatList.current.scrollTop = 0;
  }, [page, queryValue, filter, activeFolder?.id, sort]);

  const changeFilter = (value: string) => {
    setFolderId(online?.folders?.find((folder) => value === `folder:${folder.id}`)?.id ?? null);
    setFilter((ARCHIVE_FILTERS.find((option) => option.value === value)?.value ?? "all") as ArchiveChatFilter);
    setChatPage(1);
  };

  useEffect(() => setAnchorPeer(""), [queryValue, filter, activeFolder?.id, sort]);

  const set = <K extends keyof Draft>(key: K, value: Draft[K]) => setDraft((prev) => ({ ...prev, [key]: value }));
  const setChatsSelected = (chats: Array<(typeof allChats)[number]>, checked: boolean) => setDraft((prev) => {
    const peers = new Set(chats.map((chat) => chat.peer));
    const existing = new Set(prev.targets.map(({ peer }) => peer));
    const additions = checked ? chats.filter((chat) => !existing.has(chat.peer)).map((chat) => ({ peer: chat.peer, slug: chat.localSlug, name: chat.name })) : [];
    return { ...prev, targets: checked ? [...prev.targets, ...additions] : prev.targets.filter(({ peer }) => !peers.has(peer)) };
  });
  const chooseChat = (chat: (typeof allChats)[number], event: ReactMouseEvent<HTMLButtonElement>) => {
    let chats = [chat];
    let checked = !selected.has(chat.peer);
    if (event.shiftKey && anchorPeer) {
      const anchor = visible.findIndex((item) => item.peer === anchorPeer);
      const current = visible.findIndex((item) => item.peer === chat.peer);
      if (anchor >= 0 && current >= 0) chats = visible.slice(Math.min(anchor, current), Math.max(anchor, current) + 1);
    }
    setChatsSelected(chats, checked);
    setAnchorPeer(chat.peer);
  };
  const visibleSelected = visible.filter((chat) => selected.has(chat.peer)).length;
  const allVisibleSelected = visible.length > 0 && visibleSelected === visible.length;
  const toggleAllVisible = () => setChatsSelected(visible, !allVisibleSelected);
  const canSave = !libraryChanged && !!draft.name.trim() && validTime && validDays && draft.targets.length > 0 && (!mediaEnabled || draft.mediaKinds.length > 0) && (!!plan || hasSession);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!canSave || saving) return;
    const submitter = (event.nativeEvent as SubmitEvent).submitter;
    const run = submitter?.getAttribute("value") === "run";
    setError("");
    setSaveAndRun(run);
    try {
      await onSave({ ...draft, schedule: { frequency, time, weekdays: previewDays }, mediaKinds: mediaEnabled ? draft.mediaKinds : [], includeHistory: mediaEnabled && draft.includeHistory }, run);
    } catch (e) {
      setError((e as Error).message);
    }
  };

  return <form className="plan-editor plan-subpage" onSubmit={(event) => void submit(event)}>
    <header className="plan-editor-title">
      <button type="button" className="icon-btn plan-editor-back" aria-label={plan ? "返回计划详情" : "返回同步计划"} data-tip={plan ? "返回计划详情" : "返回同步计划"} disabled={saving} onClick={onCancel}><ArrowLeft size={17} /></button>
      <h1>{plan ? "编辑同步计划" : "新建同步计划"}</h1>
    </header>
    <fieldset className="plan-editor-fields" disabled={saving}>
      <div className="panel plan-editor-identity">
        <label className="field plan-name-field"><span>计划名称</span><input type="text" autoFocus={!plan} required value={draft.name} maxLength={80} onChange={(event) => set("name", event.target.value)} placeholder="例如：每日频道归档" /></label>
        <div className="field plan-editor-library"><span>目标档案库</span><div className="plan-library-value"><Database size={14} /><b data-tip={libraryLabel}>{libraryLabel}</b></div></div>
      </div>
      {(!hasSession || libraryChanged || !boundLibraryOpen || chatError) && <div className="plan-editor-notices">
        {!hasSession && <div className="plan-inline-notice" role="status"><AlertCircle size={15} /><span>登录 Telegram 后可读取聊天列表。</span><button type="button" className="btn sm ghost" onClick={onAccount}>前往登录 <ArrowUpRight size={12} /></button></div>}
        {libraryChanged && <div className="plan-inline-notice" role="alert"><AlertCircle size={15} /><span>编辑期间切换了档案库。请返回后为当前档案库新建计划。</span></div>}
        {!boundLibraryOpen && <div className="plan-inline-notice" role="status"><AlertCircle size={15} /><span>打开此计划绑定的档案库后，可添加聊天。</span></div>}
        {chatError && <div className="plan-inline-notice" role="alert"><AlertCircle size={15} /><span>{chatError}</span></div>}
      </div>}
      <div className="plan-editor-grid">
        <section className="panel plan-form-panel plan-chat-panel">
          <div className="plan-form-section">
            <div className="plan-field-heading"><h2>归档对象</h2><span className="plan-selected-count" aria-live="polite">已选 <b>{draft.targets.length}</b> 个</span></div>
            <div className="plan-chat-toolbar">
              <label className="task-search"><Search size={14} /><input type="search" aria-label="搜索聊天" placeholder="搜索名称、用户名或 ID" value={query} onChange={(event) => { setQuery(event.target.value); setChatPage(1); }} /></label>
              <Select value={activeFolder ? `folder:${activeFolder.id}` : filter} options={filterOptions} ariaLabel="筛选归档对象" onChange={changeFilter} disabled={saving} />
              <button type="button" className="btn sm ghost plan-select-all" aria-pressed={allVisibleSelected} disabled={!visible.length} onClick={toggleAllVisible}><ListChecks size={14} />{allVisibleSelected ? "取消全选" : "全选"}</button>
              <button type="button" className="icon-btn" aria-label="刷新聊天" data-tip="刷新聊天" disabled={!canFetchChats || loading} onClick={() => setRefreshSeq((value) => value + 1)}><RefreshCw size={14} className={loading ? "spin" : ""} /></button>
            </div>
            <div className="plan-chat-list" aria-label="可选择的聊天" ref={chatList}>
              {loading && !visible.length ? <div className="plan-loading plan-chat-skeleton" role="status" aria-label="正在读取聊天">{[0, 1, 2, 3, 4].map((i) => <div key={i}><span className="plan-chat-symbol skeleton-block" /><span className="plan-chat-identity"><span className="skeleton-line w-160" /><span className="skeleton-line w-80" /></span></div>)}</div> : pageChats.length ? pageChats.map((chat) => {
                const checked = selected.has(chat.peer);
                const ChatIcon = chat.type === "channel" ? Megaphone : chat.type === "group" ? UsersRound : MessageCircle;
                return <button className="plan-chat-option" type="button" key={chat.peer} aria-pressed={checked} onMouseDown={(e) => { if (e.shiftKey) e.preventDefault(); }} onClick={(event) => chooseChat(chat, event)}>
                  <span className="plan-chat-symbol"><ChatIcon size={15} /></span>
                  <span className="plan-chat-identity"><b data-tip={chat.name}>{chat.name}</b><span className="plan-chat-subline"><span className="plan-chat-username">{onlineChatTypeMeta(chat.type).label}{chat.username ? ` · @${chat.username}` : ""}</span></span></span>
                  <span className="plan-chat-flags">
                    {(chat.archivedLocally || chat.localSlug) && <span className="plan-chat-local"><CheckCircle2 size={12} /> 已归档</span>}
                    {(planOwners[chat.peer]?.length ?? 0) > 0 && <span className="plan-chat-owners" data-tip={`归属计划：${planOwners[chat.peer].join("、")}`}>计划 · {planOwners[chat.peer].join("、")}</span>}
                  </span>
                  <span className="plan-chat-selected" aria-hidden="true">{checked && <><Check size={12} />已选</>}</span>
                </button>;
              }) : <p className="plan-chat-empty">{!hasSession ? "登录后选择要同步的聊天。" : filter === "selected" ? "没有符合条件的已选聊天。" : "没有找到符合条件的聊天。"}</p>}
            </div>
            <div className="plan-chat-list-footer">
              <span className="plan-chat-result-count" aria-live="polite">{loading && !online ? "正在读取聊天…" : pages > 1 ? `${firstChat + 1}–${firstChat + pageChats.length} / ${visible.length.toLocaleString()} 个聊天` : `${visible.length} 个结果`}</span>
              <div className="plan-chat-list-actions">
                <div className="plan-chat-sort"><Select value={sort} options={ARCHIVE_SORT_OPTIONS} ariaLabel="聊天排序" disabled={saving} onChange={(value) => { setSort(value as ArchiveChatSort); setChatPage(1); }} /></div>
                {filtered && <button type="button" className="btn sm ghost" onClick={() => { setQuery(""); changeFilter("all"); }}>清除筛选</button>}
                {pages > 1 && <div className="plan-chat-pagination" aria-label="聊天列表分页">
                  <button type="button" className="icon-btn" aria-label="上一页聊天" data-tip="上一页聊天" disabled={page <= 1} onClick={() => setChatPage(page - 1)}><ChevronLeft size={15} /></button>
                  <span aria-label={`第 ${page} 页，共 ${pages} 页`}>{page} / {pages}</span>
                  <button type="button" className="icon-btn" aria-label="下一页聊天" data-tip="下一页聊天" disabled={page >= pages} onClick={() => setChatPage(page + 1)}><ChevronRight size={15} /></button>
                </div>}
              </div>
            </div>
          </div>
        </section>
        <section className="panel plan-form-panel plan-settings-panel">
          <div className="plan-form-section plan-schedule-section">
            <div className="plan-field-heading"><h2>运行时间</h2></div>
            <div className="plan-schedule-fields">
              <div className="field"><span>重复</span><Select ariaLabel="重复频率" value={frequency} options={FREQUENCY_OPTIONS} disabled={saving} onChange={(value) => set("schedule", { ...draft.schedule, frequency: value as Schedule["frequency"] })} /></div>
              <label className="field"><span>时间</span><input type="time" required value={time} onChange={(event) => set("schedule", { ...draft.schedule, time: event.target.value })} /></label>
            </div>
            <div className="field plan-weekdays">
              <span id="plan-weekday-label">执行日</span>
              {frequency === "daily" ? <div className="plan-daily-days">周一至周日</div> : <div role="group" aria-labelledby="plan-weekday-label">
                {WEEKDAY_ORDER.map((day) => {
                  const checked = selectedDays.includes(day);
                  return <button type="button" className="btn sm plan-pick" key={day} aria-label={`星期${WEEKDAYS[day]}`} aria-pressed={checked}
                    onClick={() => set("schedule", { ...draft.schedule, weekdays: WEEKDAY_ORDER.filter((item) => item === day ? !checked : selectedDays.includes(item)) })}>周{WEEKDAYS[day]}</button>;
                })}
              </div>}
            </div>
            <div className="plan-schedule-preview" aria-live="polite">
              <span><Clock size={14} /> 下次运行</span>
              <b data-tip={preview?.error}>{!validDays ? "至少选择一个执行日" : !draft.enabled ? "计划已暂停" : !validTime ? "请选择时间" : preview?.error ? "暂时无法计算" : preview?.nextRunAt ? when(preview.nextRunAt, "待排程") : "正在计算…"}</b>
              <small>本机时间</small>
            </div>
          </div>
          <div className="plan-form-section plan-content-section">
            <div className="plan-field-heading"><h2 id="plan-content-heading">同步内容</h2></div>
            <div className="plan-content-choice" role="radiogroup" aria-labelledby="plan-content-heading">
              <label className="plan-content-option">
                <input type="radio" name="plan-content" value="messages" checked={!mediaEnabled} onChange={() => setMediaEnabled(false)} />
                <span><b>仅消息</b><small>保存聊天消息</small></span>
              </label>
              <label className="plan-content-option">
                <input type="radio" name="plan-content" value="media" checked={mediaEnabled} onChange={() => setMediaEnabled(true)} />
                <span><b>消息与媒体</b><small>同时下载所选媒体</small></span>
              </label>
            </div>
            {mediaEnabled && <>
              <div className="plan-media-options" role="group" aria-label="媒体类型">{MEDIA.map(({ kind, label, icon: Icon }) => {
                const checked = draft.mediaKinds.includes(kind);
                return <button className="btn sm plan-pick plan-media-option" type="button" aria-pressed={checked} key={kind}
                  onClick={() => set("mediaKinds", checked ? draft.mediaKinds.filter((entry) => entry !== kind) : [...draft.mediaKinds, kind])}>
                  <span><Icon size={14} /> {label}</span>
                </button>;
              })}</div>
              {draft.mediaKinds.length === 0 && <p className="plan-field-hint" role="status">请选择至少一种媒体类型。</p>}
              <label className="plan-history-toggle">
                <span>补齐所选类型的历史缺失媒体</span>
                <span className={`switch ${draft.includeHistory && draft.mediaKinds.length > 0 ? "on" : ""}`}>
                  <input type="checkbox" role="switch" disabled={draft.mediaKinds.length === 0} checked={draft.includeHistory && draft.mediaKinds.length > 0} onChange={(event) => set("includeHistory", event.target.checked)} /><i />
                </span>
              </label>
            </>}
            <div className="plan-retry-limit">
              <span>每个聊天的自动重试上限</span>
              <Select ariaLabel="每个聊天的自动重试上限" value={String(draft.maxRetries ?? 3)} disabled={saving}
                options={Array.from({ length: 11 }, (_, count) => ({ value: String(count), label: count === 0 ? "不自动重试" : `${count} 次` }))}
                onChange={(value) => set("maxRetries", Number(value))} />
            </div>
          </div>
        </section>
      </div>
      <section className="panel plan-scope-section" aria-labelledby="plan-scope-heading">
        <div><h2 id="plan-scope-heading">首次归档范围</h2><p>仅用于未归档的聊天。已有归档从上次位置继续。</p></div>
        <Select ariaLabel="首次归档范围" value={draft.firstScope} options={SCOPE_OPTIONS} disabled={saving} onChange={(scope) => set("firstScope", scope as FirstScope)} />
      </section>
    </fieldset>
    <footer className="panel plan-editor-footer">
      {error && <div className="plan-inline-notice" role="alert"><AlertCircle size={15} /><span>{error}</span></div>}
      <div className="plan-editor-summary"><b>已选 {draft.targets.length} 个聊天</b><span>{scheduleText(draft.schedule)} · {mediaText(mediaEnabled ? draft.mediaKinds : [])}</span></div>
      <div className="plan-row-actions">
        <button type="button" className="btn ghost" disabled={saving} onClick={onCancel}>取消</button>
        <button type="submit" className="btn" value="save" disabled={saving || !canSave}>{saving && !saveAndRun && <Loader2 size={13} className="spin" />} 保存计划</button>
        <button type="submit" className="btn primary" value="run" disabled={saving || !canSave || !hasSession}>{saving && saveAndRun ? <Loader2 size={13} className="spin" /> : <Play size={13} />} 保存并运行</button>
      </div>
    </footer>
  </form>;
}

interface PlanPreviewResult {
  token?: string;
  peer: string;
  name: string;
  slug?: string;
  addedMessages: number;
  addedMedia: number;
  images: number;
  videos: number;
  audio: number;
  files: number;
  bytes: number;
  missing: number;
  upToDate: boolean;
}

interface PlanPreviewRow {
  target: Target;
  status: "pending" | "checking" | "ready" | "up-to-date" | "failed";
  selected: boolean;
  preview?: PlanPreviewResult;
  error?: string;
}

function PlanPreviewDialog({ plan, onClose, onStarted }: {
  plan: Plan;
  onClose: () => void;
  onStarted: (peers: string[], previews: Record<string, string>) => Promise<boolean>;
}) {
  const [rows, setRows] = useState<PlanPreviewRow[]>(() =>
    (plan.targets ?? []).map((target) => ({ target, status: "pending", selected: false }))
  );
  const [scanIndex, setScanIndex] = useState(0);
  const [scanTotal, setScanTotal] = useState(() => (plan.targets ?? []).length);
  const [scanning, setScanning] = useState(true);
  const [starting, setStarting] = useState(false);
  const [query, setQuery] = useState("");
  const [onlyUpdates, setOnlyUpdates] = useState(false);
  const [error, setError] = useState("");
  const alive = useRef(true);
  const started = useRef(false);
  const scanGen = useRef(0);
  const openerRef = useRef<HTMLElement | null>(null);
  const closeBtnRef = useRef<HTMLButtonElement>(null);
  const tokenMap = useRef(new Map<string, string>());

  useEffect(() => {
    openerRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    requestAnimationFrame(() => closeBtnRef.current?.focus({ preventScroll: true }));
    return () => {
      openerRef.current?.focus({ preventScroll: true });
    };
  }, []);

  const discardTokens = (tokens?: string[]) => {
    const list = tokens ?? Array.from(tokenMap.current.values());
    if (!tokens) tokenMap.current.clear();
    if (list.length > 0) {
      void call("syncPlanPreviewDiscard", { tokens: list }).catch(() => undefined);
    }
  };

  useEffect(() => () => {
    alive.current = false;
    scanGen.current++;
    if (!started.current) {
      void call("syncPlanPreviewCancel").catch(() => undefined);
      discardTokens();
    }
  }, []);

  const close = useCallback(() => {
    if (starting) return;
    alive.current = false;
    scanGen.current++;
    void call("syncPlanPreviewCancel").catch(() => undefined);
    if (!started.current) discardTokens();
    onClose();
  }, [starting, onClose]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      close();
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [close]);

  const scanTargets = useCallback(async (list: Target[]) => {
    const gen = ++scanGen.current;
    setScanning(true);
    setScanIndex(0);
    setScanTotal(list.length);
    for (let i = 0; i < list.length; i++) {
      if (!alive.current || scanGen.current !== gen) return;
      const target = list[i];
      setRows((cur) => cur.map((r) => r.target.peer === target.peer ? { ...r, status: "checking", error: undefined } : r));
      try {
        const preview = await call<PlanPreviewResult>("syncPlanPreviewTarget", { id: plan.id, peer: target.peer });
        if (!alive.current || scanGen.current !== gen) {
          if (preview.token) discardTokens([preview.token]);
          return;
        }
        const prevToken = tokenMap.current.get(target.peer);
        if (prevToken && prevToken !== preview.token) discardTokens([prevToken]);
        if (preview.token) tokenMap.current.set(target.peer, preview.token);
        else tokenMap.current.delete(target.peer);
        const ready = !preview.upToDate;
        setRows((cur) => cur.map((r) => r.target.peer === target.peer ? {
          ...r, status: ready ? "ready" : "up-to-date", selected: ready, preview, error: undefined,
        } : r));
      } catch (err) {
        if (!alive.current || scanGen.current !== gen) return;
        setRows((cur) => cur.map((r) => r.target.peer === target.peer ? {
          ...r, status: "failed", selected: false, error: (err as Error).message,
        } : r));
      }
      if (scanGen.current === gen) setScanIndex(i + 1);
    }
    if (alive.current && scanGen.current === gen) setScanning(false);
  }, [plan.id]);

  useEffect(() => {
    void scanTargets(plan.targets ?? []);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const retryFailed = () => {
    if (scanning || starting) return;
    const failedTargets = rows.filter((r) => r.status === "failed").map((r) => r.target);
    if (!failedTargets.length) return;
    setError("");
    void scanTargets(failedTargets);
  };

  const selectedRows = rows.filter((r) => r.selected);
  const readyCount = rows.filter((r) => r.status === "ready").length;
  const scannedCount = rows.filter((r) => r.status !== "pending" && r.status !== "checking").length;
  const upToDateCount = rows.filter((r) => r.status === "up-to-date").length;
  const failedCount = rows.filter((r) => r.status === "failed").length;
  const selectedFailedCount = selectedRows.filter((r) => r.status === "failed").length;
  const q = query.trim().toLowerCase();
  const visibleRows = rows.filter((r) => {
    if (onlyUpdates && r.status !== "ready" && r.status !== "failed") return false;
    if (!q) return true;
    const name = (r.target.name || "").toLowerCase();
    const peer = r.target.peer.toLowerCase();
    return name.includes(q) || peer.includes(q);
  });
  const totals = selectedRows.reduce((acc, r) => {
    const p = r.preview;
    if (!p) return acc;
    acc.messages += p.addedMessages;
    acc.media += p.addedMedia;
    acc.images += p.images;
    acc.videos += p.videos;
    acc.audio += p.audio;
    acc.files += p.files;
    acc.bytes += p.bytes;
    acc.missing += p.missing;
    return acc;
  }, { messages: 0, media: 0, images: 0, videos: 0, audio: 0, files: 0, bytes: 0, missing: 0 });
  const scanPercent = scanTotal ? Math.round(scanIndex * 100 / scanTotal) : 100;

  const toggleRow = (peer: string) => {
    if (starting) return;
    setRows((cur) => cur.map((r) => r.target.peer === peer && r.status !== "pending" && r.status !== "checking"
      ? { ...r, selected: !r.selected } : r));
  };
  const selectAllReady = () => {
    if (starting) return;
    setRows((cur) => cur.map((r) => ({ ...r, selected: r.status === "ready" })));
  };
  const clearAll = () => {
    if (starting) return;
    setRows((cur) => cur.map((r) => ({ ...r, selected: false })));
  };

  const start = async () => {
    if (starting || selectedRows.length === 0) return;
    setStarting(true);
    setError("");
    if (scanning) {
      scanGen.current++;
      setScanning(false);
      await call("syncPlanPreviewCancel").catch(() => undefined);
    }
    try {
      const peers = selectedRows.map((r) => r.target.peer);
      const previews: Record<string, string> = {};
      for (const r of selectedRows) {
        if (r.preview?.token) previews[r.target.peer] = r.preview.token;
      }
      const ok = await onStarted(peers, previews);
      if (ok) {
        started.current = true;
        tokenMap.current.clear();
      } else {
        setStarting(false);
      }
    } catch (err) {
      setStarting(false);
      setError((err as Error).message);
    }
  };

  return createPortal(
    <div className="modal-backdrop" role="presentation" onMouseDown={(e) => { if (e.target === e.currentTarget) close(); }}>
      <div className="modal export-preview-modal all-update-modal plan-preview-modal" role="dialog" aria-modal="true" aria-labelledby="plan-preview-title">
        <div className="export-preview-head">
          <span className="online-avatar" style={{ background: "linear-gradient(135deg, #5a7bff, #7c5cff)" }}><ListChecks size={18} /></span>
          <div className="export-preview-head-text">
            <span className="export-preview-kicker">统计后同步</span>
            <h2 id="plan-preview-title">{plan.name}</h2>
            <p>先逐个统计全部聊天的更新增量，再按勾选结果执行同步。取消勾选的聊天本轮会直接跳过，原有的「立即运行」方式不受影响。</p>
          </div>
          <button ref={closeBtnRef} type="button" className="icon-btn" aria-label="关闭统计弹窗" disabled={starting} onClick={close}><X size={15} /></button>
        </div>

        <div className="all-update-progress" role="progressbar" aria-label="增量统计进度" aria-valuemin={0} aria-valuemax={100} aria-valuenow={scanning ? scanPercent : 100}>
          <div><i style={{ width: `${scanning ? Math.max(2, scanPercent) : 100}%` }} /></div>
          <span>{scanning ? `统计中 ${scanIndex} / ${scanTotal}（已完成 ${scannedCount} / ${rows.length}）` : `统计完成 · ${readyCount} 个有更新`}</span>
        </div>

        <div className="all-update-summary">
          <div className="all-update-summary-main">
            <span>已选待同步</span>
            <b>{selectedRows.length}<em> / {rows.length}</em></b>
            <small>{scanning ? `已统计 ${scannedCount} / ${rows.length}` : `${upToDateCount} 个已最新${failedCount ? ` · ${failedCount} 个统计失败` : ""}`}</small>
          </div>
          <div><span>新增消息</span><b>{totals.messages.toLocaleString()}</b><small>来自已选聊天</small></div>
          <div><span>新增媒体</span><b>{totals.media.toLocaleString()}</b><small>{totals.missing > 0 ? `另有历史缺失 ${totals.missing.toLocaleString()} 个` : "按计划类型统计"}</small></div>
          <div><span>预计大小</span><b>{totals.bytes > 0 ? bytes(totals.bytes) : "—"}</b><small>仅含已知大小</small></div>
        </div>

        <div className="all-update-types" aria-label="媒体构成">
          <span><Image size={13} /> 图片 <b>{totals.images.toLocaleString()}</b></span>
          <span><Video size={13} /> 视频 <b>{totals.videos.toLocaleString()}</b></span>
          <span><Music size={13} /> 音频 <b>{totals.audio.toLocaleString()}</b></span>
          <span><FileText size={13} /> 文件 <b>{totals.files.toLocaleString()}</b></span>
          <div className="plan-preview-select-actions">
            {!scanning && failedCount > 0 && (
              <button type="button" className="btn sm" disabled={starting} onClick={retryFailed}>
                <RefreshCw size={12} /> 重新统计失败项（{failedCount}）
              </button>
            )}
            <button type="button" className="btn sm ghost" disabled={starting || readyCount === 0} onClick={selectAllReady}>全选待更新</button>
            <button type="button" className="btn sm ghost" disabled={starting || selectedRows.length === 0} onClick={clearAll}>全不选</button>
          </div>
        </div>

        <div className="plan-preview-toolbar">
          <label className="task-search">
            <Search size={13} />
            <input type="search" aria-label="筛选统计结果" placeholder="搜索聊天名称或 ID" value={query} onChange={(e) => setQuery(e.target.value)} />
          </label>
          <button type="button" className={`btn sm ${onlyUpdates ? "primary" : "ghost"}`} aria-pressed={onlyUpdates} onClick={() => setOnlyUpdates((v) => !v)}>
            只看有更新 / 失败
          </button>
        </div>

        {selectedFailedCount > 0 && (
          <div className="plan-inline-notice is-warn" role="status">
            <AlertCircle size={15} />
            <span>已勾选 {selectedFailedCount} 个统计失败的聊天，开始同步后将退回实时在线扫描。</span>
          </div>
        )}
        {error && <div className="plan-inline-notice is-failed" role="alert"><AlertCircle size={15} /><span>{error}</span></div>}

        <div className="all-update-table">
          <div className="all-update-scroll">
            <table className="table plan-preview-table">
              <colgroup>
                <col className="plan-preview-col-check" />
                <col className="plan-preview-col-chat" />
                <col className="plan-preview-col-num" />
                <col className="plan-preview-col-num" />
                <col className="plan-preview-col-num" />
                <col className="plan-preview-col-size" />
                <col className="plan-preview-col-status" />
              </colgroup>
              <thead>
                <tr>
                  <th className="plan-preview-check" scope="col">同步</th>
                  <th scope="col">聊天</th>
                  <th scope="col" className="num">新增消息</th>
                  <th scope="col" className="num">新增媒体</th>
                  <th scope="col" className="num">历史缺失</th>
                  <th scope="col" className="num">预计大小</th>
                  <th scope="col">状态</th>
                </tr>
              </thead>
              <tbody>
                {visibleRows.length ? visibleRows.map((row) => {
                  const canToggle = row.status !== "pending" && row.status !== "checking";
                  const p = row.preview;
                  const label = row.target.name || row.target.peer;
                  const stateLabel = row.status === "pending" ? "等待统计"
                    : row.status === "checking" ? "统计中…"
                    : row.status === "ready" ? (row.selected ? "待同步" : "已跳过")
                    : row.status === "up-to-date" ? "已是最新"
                    : "统计失败";
                  const stateTone = row.status === "ready" ? (row.selected ? "running" : "stopped")
                    : row.status === "up-to-date" ? "done"
                    : row.status === "failed" ? "failed"
                    : row.status === "checking" ? "running" : "";
                  return <tr key={row.target.peer} className={canToggle && !row.selected ? "plan-preview-row-skipped" : undefined} data-tip={row.error || undefined}>
                    <td className="plan-preview-check">
                      <input type="checkbox" aria-label={`同步 ${label}`} checked={row.selected} disabled={!canToggle || starting} onChange={() => toggleRow(row.target.peer)} />
                    </td>
                    <td className="plan-preview-chat-cell" data-tip={label}><b>{label}</b></td>
                    <td className="num">{p ? p.addedMessages.toLocaleString() : "—"}</td>
                    <td className="num">{p ? p.addedMedia.toLocaleString() : "—"}</td>
                    <td className={`num ${p?.missing ? "warn" : ""}`}>{p ? p.missing.toLocaleString() : "—"}</td>
                    <td className="num">{p && p.bytes > 0 ? bytes(p.bytes) : "—"}</td>
                    <td><span className={`task-state plan-status ${stateTone}`}>{row.status === "checking" ? <Loader2 size={12} className="spin" /> : <span className="plan-status-dot" />}{stateLabel}</span></td>
                  </tr>;
                }) : (
                  <tr>
                    <td colSpan={7} className="plan-preview-empty">没有符合筛选条件的聊天</td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </div>

        <div className="modal-actions">
          <button type="button" className="btn ghost" disabled={starting} onClick={close}>取消</button>
          <button type="button" className="btn primary" disabled={starting || selectedRows.length === 0} onClick={() => void start()}>
            {starting ? <Loader2 size={14} className="spin" /> : <Play size={14} />}
            {scanning ? `停止统计并开始（已选 ${selectedRows.length} 个）` : `开始同步（${selectedRows.length} 个聊天）`}
          </button>
        </div>
      </div>
    </div>,
    document.body
  );
}
