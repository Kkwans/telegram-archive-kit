import { memo, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { openContextMenu, type ContextMenuItem } from "./ContextMenu";
import {
  Activity,
  ArrowDownToLine,
  ArrowLeft,
  CalendarClock,
  Clock3,
  Files,
  ListChecks,
  MessagesSquare,
  ScanSearch,
  Check,
  CheckCircle2,
  ChartPie,
  ChevronLeft,
  ChevronRight,
  Copy,
  Download,
  AlertTriangle,
  Pause,
  FileJson,
  FileText,
  FolderInput,
  FolderOpen,
  GitMerge,
  Globe,
  Image as ImageIcon,
  ListTodo,
  Loader2,
  Music,
  Play,
  RefreshCw,
  Search,
  SlidersHorizontal,
  Square,
  Trash2,
  Video,
  X,
  XCircle,
} from "lucide-react";
import { call } from "./rpc";
import { openLibraryWeb } from "./OfflineViewerButton";
import { Select } from "./Select";
import { ConfirmDialog } from "./ConfirmDialog";
import { PendingMediaDialog } from "./PendingMediaDialog";
import { SyncPlans, type SyncPlanLocation } from "./SyncPlans";
import type { Bootstrap, TaskDetail, TaskInfo, TaskRow } from "./types";
import "./TaskDetails.css";
import { TaskChatButton, useTaskChatSlug } from "./TaskChatButton";
import { bytes, dateTime, dateTimePrecise, duration, rate, rateParts } from "./format";
import { buildSmoothAreaPath, buildSmoothLinePath, pickSteppedRateCeiling } from "./chartUtils";

const KIND_META: Record<string, { label: string; group: string; icon: typeof Download; tip?: string }> = {
  sync: { label: "下载", group: "download", icon: Download, tip: "下载当前聊天的媒体并重建网页" },
  "sync-all": { label: "批量下载", group: "download", icon: Download, tip: "只补全本地 result.json 中缺失的媒体，不读取 Telegram 新消息" },
  "sync-plan": { label: "计划同步", group: "download", icon: CalendarClock },
  "online-update-batch": { label: "批量在线更新", group: "download", icon: RefreshCw, tip: "从 Telegram 逐个拉取每个聊天的新消息，再下载新增和缺失媒体" },
  "import-json": { label: "导入 JSON", group: "import", icon: FileJson },
  "import-official": { label: "官方导入", group: "import", icon: FolderInput },
  "import-official-batch": { label: "批量官方导入", group: "import", icon: FolderInput },
  export: { label: "导出", group: "export", icon: FolderInput },
  refresh: { label: "重建", group: "build", icon: RefreshCw },
  "refresh-all": { label: "重建全部", group: "build", icon: RefreshCw },
  "complete-all": { label: "全库补齐", group: "build", icon: RefreshCw },
  merge: { label: "合并档案库", group: "merge", icon: GitMerge },
};

function kindMeta(kind: string) {
  return KIND_META[kind] ?? { label: kind, group: "other", icon: Activity };
}

function taskTitle(task: TaskInfo): string {
  if (task.kind === "sync") return "下载聊天";
  if (task.kind === "sync-all") return "批量下载";
  if (task.kind === "sync-plan") return task.title || "计划同步";
  if (task.kind === "refresh") return "重建网页";
  if (task.kind === "refresh-all") return "重建全部网页";
  if (task.kind === "export") return "导出聊天";
  return task.title;
}

function statusLabel(state: string): string {
  if (state === "running") return "进行中";
  if (state === "retrying") return "等待重试";
  if (state === "done") return "完成";
  if (state === "partial") return "部分完成";
  if (state === "paused") return "已暂停";
  if (state === "stopped") return "已终止";
  return "失败";
}

function fmtDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return "--";
  if (ms > 0 && ms < 1000) return "<1 秒";
  const total = Math.round(ms / 1000);
  if (total < 60) return `${total} 秒`;
  const m = Math.floor(total / 60);
  if (m < 60) return `${m} 分 ${total % 60} 秒`;
  const h = Math.floor(m / 60);
  return `${h} 小时 ${m % 60} 分`;
}

function remainingTime(ms?: number) {
  if (!ms || ms <= 0) return "估算中";
  const seconds = Math.round(ms / 1000);
  if (seconds < 3600) return fmtDuration(ms);
  const twoDigits = (n: number) => String(n).padStart(2, "0");
  return `${Math.floor(seconds / 3600)}:${twoDigits(Math.floor(seconds / 60) % 60)}:${twoDigits(seconds % 60)}`;
}

function taskElapsed(task: Pick<TaskInfo, "elapsedMs" | "finishedAt" | "startedAt">, now?: number): number {
  const measured = Math.max(0, task.elapsedMs || 0);
  if (measured > 0) return measured;
  return Math.max(0, (now ?? (task.finishedAt || task.startedAt)) - task.startedAt);
}

// A fallback wall clock is needed only until a running task reports measured
// elapsed time. Keep that timer in the cell, not in the whole task center.
const TaskElapsed = memo(function TaskElapsed({
  state, elapsedMs, startedAt, finishedAt,
}: Pick<TaskInfo, "state" | "elapsedMs" | "startedAt" | "finishedAt">) {
  const [now, setNow] = useState(Date.now);
  const needsClock = state === "running" && !(elapsedMs && elapsedMs > 0);
  useEffect(() => {
    if (!needsClock) return;
    setNow(Date.now());
    const id = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [needsClock, startedAt]);
  return <>{fmtDuration(taskElapsed({ elapsedMs, startedAt, finishedAt }, needsClock ? now : undefined))}</>;
});

function noNewMedia(task: TaskInfo | TaskDetail): boolean {
  if (task.kind === "online-update-batch" || task.state !== "done") return false;
  return kindMeta(task.kind).group === "download" && !task.total && !task.bytes && !(task.kind === "sync-plan" && task.messages);
}

function modeLabel(mode?: string): string {
  if (mode === "managed" || mode === "move") return "纳管（移动原目录）";
  if (mode === "copy") return "复制（保留原目录）";
  if (mode === "reference") return "引用（不复制文件）";
  return mode || "--";
}

function wrapPath(value: string): ReactNode[] {
  const nodes: ReactNode[] = [];
  value.split(/([\\/])/).forEach((part, i) => {
    nodes.push(part);
    if (part === "\\" || part === "/") nodes.push(<wbr key={i} />);
  });
  return nodes;
}

interface TaskInfoCard {
  label: string;
  value: string;
  mono?: boolean;
  wide?: boolean;
}

function taskInfoCards(task: TaskDetail): TaskInfoCard[] {
  const cards: TaskInfoCard[] = [];
  const add = (label: string, value: string, opts: { mono?: boolean; wide?: boolean } = {}) => {
    if (value && value !== "--") cards.push({ label, value, ...opts });
  };
  const content = [task.messages ? `${task.messages.toLocaleString()} 条消息` : "", task.media ? `${task.media.toLocaleString()} 个媒体` : ""].filter(Boolean).join(" · ");
  if (task.kind === "import-official" || task.kind === "import-official-batch") {
    add("导入方式", modeLabel(task.mode));
    if (task.totalBytes) add("数据大小", bytes(task.totalBytes));
    add("内容", content);
    if (task.filesTotal) add("复制文件", `${(task.filesDone ?? 0).toLocaleString()} / ${task.filesTotal.toLocaleString()} 个`);
    add("源目录", task.source || "", { mono: true, wide: true });
  } else if (task.kind === "export") {
    if (task.totalBytes) add("数据大小", bytes(task.totalBytes));
    add("内容", content);
    add("源档案库", task.source || "", { mono: true, wide: true });
    add("目标档案库", task.target || "", { mono: true, wide: true });
  } else if (task.kind === "refresh") {
    add("内容", content);
    add("归档目录", task.source || "", { mono: true, wide: true });
  } else if (task.kind === "refresh-all" || task.kind === "complete-all") {
    if (task.filesTotal) add("聊天", `${task.filesDone ?? 0} / ${task.filesTotal} 个`);
    add("档案库", task.target || "", { mono: true, wide: true });
  } else if (task.kind === "merge") {
    if (task.filesTotal) add("聊天", `${task.filesDone ?? 0} / ${task.filesTotal} 个`);
    add("源档案库", task.source || "", { mono: true, wide: true });
    add("目标档案库", task.target || "", { mono: true, wide: true });
  } else if (task.kind === "import-json") {
    if (task.filesTotal) add("文件", `${task.filesDone ?? 0} / ${task.filesTotal} 个`);
    add("源目录", task.source || "", { mono: true, wide: true });
  } else if (task.kind === "sync-plan") {
    add("归档结果", content);
    const downloaded = task.bytes ?? 0;
    if (downloaded > 0) add("已下载", bytes(downloaded));
    if (task.retryCount && task.retryCount > 0) {
      add("自动重试", task.maxRetries ? `第 ${task.retryCount} / ${task.maxRetries} 次` : `第 ${task.retryCount} 次`);
    }
    if (task.state === "retrying" && task.nextRetryAt) {
      add("下次重试", dateTime(task.nextRetryAt));
    }
  } else if (task.kind === "online-update-batch") {
    if (task.totalBytes) add("预计下载", bytes(task.totalBytes));
    add("内容", content);
    if (task.batch?.length) {
      const completed = task.batch.filter((item) => item.state === "done").length;
      add("聊天进度", `${completed} / ${task.batch.length} 个`);
    }
  } else if (task.detail) {
    add("任务说明", task.detail, { wide: true });
  }
  return cards;
}

function taskMediaParts(task: TaskDetail): Array<{ label: string; value: number }> {
  return [
    { label: "图片", value: task.images ?? 0 },
    { label: "视频", value: task.videos ?? 0 },
    { label: "音频", value: task.audio ?? 0 },
    { label: "文件", value: task.files ?? 0 },
  ];
}

function taskChatIdLabel(task: TaskDetail): string {
  if (task.chatId) return `Chat ID ${task.chatId}`;
  if (task.kind === "import-official" || task.kind === "export" || task.kind === "refresh") {
    return "Chat ID 未记录（在线更新后补全）";
  }
  return "";
}

const preparationSteps = [
  { label: "读取消息", icon: MessagesSquare },
  { label: "合并记录", icon: Files },
  { label: "核对媒体", icon: ScanSearch },
  { label: "生成清单", icon: ListChecks },
];

function preparingTask(task: TaskInfo) {
  return task.state === "running" && task.phase !== "building" &&
    (task.phase === "preparing" || (task.kind === "sync-plan" && !task.planKnown && task.phase !== "downloading"));
}

function PreparationPanel({ task, planName, toast }: {
  task: TaskDetail;
  planName: string;
  toast: (message: string, error?: boolean) => void;
}) {
  const planned = task.kind === "sync-plan";
  const milestone = Math.max(0, Math.min(100, task.preparePermille != null ? task.preparePermille / 10 : task.preparePercent ?? 0));
  const current = task.prepareCurrent ?? 0;
  const total = task.prepareTotal ?? 0;
  const progressLabel = `${Number(milestone.toFixed(1))}%`;
  const measured = total > 0 && current >= 0 && current <= total;
  const step = milestone >= 90 ? 3 : milestone >= 68 ? 2 : milestone >= 55 ? 1 : 0;
  const copyID = async () => {
    try {
      await navigator.clipboard.writeText(task.id);
      toast("已复制任务 ID");
    } catch {
      toast("无法复制任务 ID，请稍后再试", true);
    }
  };
  return (
    <section className="task-preparation" aria-label="任务准备进度">
      <header className="download-hero running">
        <div className="overview-head">
          <div className="download-hero-icon" data-tip="准备进度根据各阶段的处理量估算，不代表已下载的文件比例"
            style={{ background: `conic-gradient(var(--accent) ${progressLabel}, var(--surface-3) 0)` }}>
            <b>{progressLabel}</b>
          </div>
          <div className="overview-identity">
            <div className="overview-title">
              <h2>{task.chat || taskTitle(task)}</h2>
              <span className="overview-state">准备中 · 估算</span>
            </div>
            <div className="overview-meta">
              <span>{planned ? <CalendarClock size={15} /> : <Download size={15} />}
                {planned ? "计划同步" : "下载聊天"}{planned && planName && planName !== task.chat && <> · {planName}</>}
              </span>
            </div>
          </div>
          <div className="prep-clock">
            <span><Clock3 size={13} /> 已用时间</span>
            <b><TaskElapsed {...task} /></b>
          </div>
        </div>
      </header>
      <div className="prep-body">
        <div className="prep-status" role="status">
          <Loader2 className="spin" size={19} aria-hidden="true" />
          <strong>{task.detail || (planned ? "正在连接 Telegram…" : "正在核对本地媒体…")}</strong>
        </div>
        <div className="prep-track" role="progressbar" aria-label="预计准备进度" aria-valuenow={milestone}
          aria-valuemin={0} aria-valuemax={100}><i style={{ width: progressLabel }} /></div>
        {(planned || task.prepareUnit) && <div className="prep-count">
          {task.prepareUnit && <span>已处理 <b>{current.toLocaleString()}</b>{measured && ` / ${total.toLocaleString()}`} {task.prepareUnit}
            {measured && <span className="prep-measured">本步 {Math.floor(current * 1000 / total) / 10}%</span>}
          </span>}
          {planned && <span>第 {step + 1} / 4 步</span>}
        </div>}
        {planned && <ol className="prep-steps" aria-label="准备步骤">
          {preparationSteps.map(({ label, icon: StepIcon }, index) => (
            <li key={label} className={index < step ? "passed" : index === step ? "current" : ""}
              aria-current={index === step ? "step" : undefined}>
              {index < step ? <CheckCircle2 size={15} aria-label="已完成" /> : <StepIcon size={15} aria-hidden="true" />}
              {label}
            </li>
          ))}
        </ol>}
      </div>
      <dl className="prep-facts">
        <div><dt>开始时间</dt><dd>{dateTime(task.startedAt)}</dd></div>
        {task.chatId && <div><dt>聊天 ID</dt><dd>{task.chatId}</dd></div>}
        {planned && (task.messages ?? 0) > 0 && <div><dt>新增消息</dt><dd>{task.messages?.toLocaleString()} 条</dd></div>}
        <div><dt>任务 ID</dt><dd><button type="button" onClick={copyID} data-tip="复制任务 ID" aria-label="复制任务 ID">{task.id}<Copy size={13} /></button></dd></div>
      </dl>
    </section>
  );
}

const STATUS_FILTERS = [
  ["all", "全部"],
  ["running", "进行中"],
  ["done", "已完成"],
  ["partial", "部分完成"],
  ["paused", "已暂停"],
  ["stopped", "已终止"],
  ["failed", "失败"],
] as const;

function clockText(ms: number, withDate = false): string {
  const d = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, "0");
  const prefix = withDate ? `${pad(d.getMonth() + 1)}/${pad(d.getDate())} ` : "";
  return `${prefix}${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

function fileKindLabel(kind: string): string {
  const labels: Record<string, string> = {
    image: "图片", video: "视频", audio: "音频", file: "文件", voice: "语音", gif: "动图",
  };
  return labels[kind] || kind || "媒体";
}

function mediaGroup(kind: string): "image" | "video" | "audio" | "file" {
  if (kind === "image" || kind === "gif") return "image";
  if (kind === "video") return "video";
  if (kind === "audio" || kind === "voice") return "audio";
  return "file";
}

const MEDIA_GROUPS = [
  { key: "image", label: "图片", icon: ImageIcon },
  { key: "video", label: "视频", icon: Video },
  { key: "audio", label: "音频", icon: Music },
  { key: "file", label: "文件", icon: FileText },
] as const;

const SPEED_BANDS = [
  { min: 20, label: "飞速", tone: "turbo" },
  { min: 10, label: "很快", tone: "fast" },
  { min: 3, label: "较快", tone: "brisk" },
  { min: 1, label: "普通", tone: "normal" },
  { min: 0, label: "较慢", tone: "slow" },
] as const;

function SpeedValue({ value = 0, missing = "—" }: { value?: number; missing?: string }) {
  const band = value > 0 && Number.isFinite(value) ? SPEED_BANDS.find(item => value >= item.min * 1024 * 1024) : undefined;
  if (!band) return <span className="speed-reading idle">{missing}</span>;
  const parts = rateParts(value);
  return <span className={`speed-reading ${band.tone}`} data-tip={`${band.label} · ${rate(value)}`} aria-label={`${rate(value)}，${band.label}`}>
    {parts.value}<span className="speed-unit"> {parts.unit}</span>
  </span>;
}

function TransferRows({files, recent = false, paused = false}: { files: TaskRow[]; recent?: boolean; paused?: boolean }) {
  return <div className="transfer-grid" role="table" aria-label={recent ? "已完成文件" : "下载文件"}>
    <div className="transfer-header" role="row">
      <span role="columnheader">文件名称</span>
      <span role="columnheader">{recent ? "文件大小" : "已下载 / 总大小"}</span>
      <span role="columnheader">{recent ? "消息 ID" : "下载进度"}</span>
      <span role="columnheader" data-tip="较慢 < 1 · 普通 1–3 · 较快 3–10 · 很快 10–20 · 飞速 ≥ 20 MB/s">{recent ? "平均速度" : "实时速度"}</span>
      <span role="columnheader">{recent ? "用时" : "预计剩余"}</span>
    </div>
    {files.map((file, index) => {
      const kind = mediaGroup(file.kind);
      const Icon = MEDIA_GROUPS.find((group) => group.key === kind)?.icon ?? FileText;
      const stalled = !recent && !paused && file.stalled;
      const known = file.percent >= 0 && Number.isFinite(file.percent);
      const percent = known ? Math.min(100, Math.floor(file.percent * 10) / 10) : undefined;
      const actual = file.transferred > 0 ? file.transferred : file.expected;
      const elapsed = file.elapsedMs > 0 && file.elapsedMs < 1000 ? `${file.elapsedMs} ms` : file.elapsedMs > 0 ? fmtDuration(file.elapsedMs) : "未记录";
      const starting = !recent && !paused && !stalled && !file.transferred && !file.speed && !percent;
      return <div role="row" key={file.id ? `${file.id}-${file.name}` : `${file.name}-${index}`} className={`transfer-row ${stalled ? "is-stalled" : ""}`}>
        <div role="cell" className="transfer-name">
          <span className={`transfer-icon ${kind}`} data-tip={fileKindLabel(file.kind)}><Icon size={17} aria-label={fileKindLabel(file.kind)} /></span>
          <b data-tip={file.name}>{file.name || "未命名文件"}</b>
        </div>
        <div role="cell" className="transfer-size">
          {recent ? <b>{actual > 0 ? bytes(actual) : "未知"}</b> :
            <><b>{bytes(file.transferred)}</b><span>/</span><b>{file.expected > 0 ? bytes(file.expected) : "未知"}</b></>}
        </div>
        {recent ? <span role="cell" className="transfer-id">{file.id ? `#${file.id}` : "未记录"}</span> :
          <div role="cell" className="transfer-progress">
            <div role="progressbar" aria-label={file.name} aria-valuenow={starting ? undefined : percent} aria-valuemin={0} aria-valuemax={100}
              className={starting || (!known && !paused && !stalled) ? "is-pending" : undefined}>
              <i style={{ width: `${percent ?? 0}%` }} />
            </div>
            <span>{starting ? "接收中" : percent === undefined ? "未知" : percent === 0 && file.transferred > 0 ? "<0.1%" : `${percent}%`}</span>
          </div>}
        <span role="cell" className="transfer-value">
          {paused ? "已暂停" : stalled ? "传输停滞" : <SpeedValue value={file.speed} missing={recent ? "未记录" : starting ? "测速中" : "—"} />}
        </span>
        <span role="cell" className="transfer-time">
          {recent ? elapsed : paused ? "等待继续" : stalled ? "等待重试" : known && file.etaMs > 0 ? fmtDuration(file.etaMs) : "估算中"}
        </span>
      </div>;
    })}
  </div>;
}

function TransferList({ files, recent = false, paused = false, concurrent = 0, onShowAll }: {
  files: TaskRow[];
  recent?: boolean;
  paused?: boolean;
  concurrent?: number;
  onShowAll?: () => void;
}) {
  const title = recent ? "最近完成" : paused ? "已暂停的下载" : "正在下载";
  const HeadingIcon = recent ? CheckCircle2 : paused ? Pause : ArrowDownToLine;
  const visible = recent ? files.slice(0, 5) : files;
  return (
    <section className={`panel transfer-list ${recent ? "is-recent" : ""} ${paused ? "is-paused" : ""}`} aria-label={title}>
      <div className="panel-head">
        <h3><HeadingIcon size={16} />{title}</h3>
        {recent ? files.length > 0 && (
          <button className="task-more-link" onClick={onShowAll}>
            全部记录 <span>{files.length.toLocaleString()}</span><ChevronRight size={13} />
          </button>
        ) : <span className="meta">{paused ? `已保留 ${files.length} 个文件的进度` : `${files.length} / ${concurrent} 个并发位`}</span>}
      </div>
      {visible.length === 0 ? <div className="download-empty">{recent ? "暂无完成记录" : "等待分配下载文件…"}</div> :
        <TransferRows files={visible} paused={paused} recent={recent} />}
    </section>
  );
}

function TaskFacts({ task, kind, result, planName, batch, toast, speedNow, percent }: {
  task: TaskDetail; kind: string; result: string; planName?: string; batch: boolean;
  speedNow: number; percent: number;
  toast: (message: string, error?: boolean) => void;
}) {
  const running = task.state === "running";
  const status = running && task.phase === "building" ? "收尾中" : statusLabel(task.state);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(task.id);
      toast("已复制任务 ID");
    } catch {
      toast("复制失败，请稍后重试", true);
    }
  };
  const total = task.batch?.length ?? 0;
  const finished = task.batch?.filter((item) => item.state === "done").length ?? 0;
  const subject = batch ? task.title : task.chat || task.title;
  const nextRetry = task.state === "retrying" ? task.nextRetryAt : undefined;
  const endLabel = nextRetry ? "下次重试" : task.state === "paused" ? "暂停时间" : "结束时间";
  const end = nextRetry || task.finishedAt;
  const summary = task.error || (running && /^(?:正在下载(?:\s*·.*)?|任务进行中)$/.test(result) ? "" : result);
  const totalBytes = task.totalBytes ?? 0;
  const scope = planName && planName !== subject ? `${kind} · ${planName}` : kind;
  const showBytes = !batch && !!(totalBytes || task.bytes);
  const hasProgress = batch ? total > 0 : showBytes || !!(task.total || task.done);
  const progress = batch ? `已完成 ${finished} / ${total} 个聊天` :
    `${(task.done ?? 0).toLocaleString()}${task.total ? " / " + task.total.toLocaleString() : ""} 个媒体`;
  const stage = task.phase === "building" ? "生成网页" : task.phase === "reconnecting" ? "重新连接" : "";
  return (
    <section className={`panel task-facts facts-${task.state}`} aria-label="任务信息">
      <div className="panel-head">
        <h3><ListTodo size={16} />任务信息</h3>
        <span className={`task-state ${task.state}`}><i />{status}</span>
        <button type="button" className="task-facts-copy" onClick={copy} aria-label="复制任务 ID" data-tip={`复制任务 ID · ${task.id}`}>
          <span>{task.id}</span><Copy size={13} />
        </button>
      </div>
      <div className="facts-context">
        <h4>{subject}</h4>
        {!batch && task.chatId && <span className="facts-id">ID {task.chatId}</span>}
        <span className="facts-origin">{planName ? <CalendarClock size={14} /> : <Download size={14} />}{scope}</span>
      </div>
      <div className="facts-body">
        <dl className="facts-timeline">
          <div><dt>开始时间</dt><dd data-tip={dateTimePrecise(task.startedAt)}>{dateTime(task.startedAt)}</dd></div>
          <div><dt>累计耗时</dt><dd><TaskElapsed {...task} /></dd></div>
          {end ? <div><dt>{endLabel}</dt><dd data-tip={dateTimePrecise(end)}>{dateTime(end)}</dd></div> :
            running && <div>
              <dt>{stage ? "当前阶段" : "预计剩余"}</dt>
              <dd>{stage || remainingTime(task.etaMs)}</dd>
            </div>}
        </dl>
        <div className="facts-transfer">
          <div className="facts-volume">
            <span>{showBytes ? <><strong>{bytes(task.bytes ?? 0)}</strong>{totalBytes > 0 && ` / ${task.totalBytesEstimated ? "约 " : ""}${bytes(totalBytes)}`}</> :
              <strong>{hasProgress ? progress : running ? "等待传输" : "未下载媒体"}</strong>}</span>
            {hasProgress && <b>{percent}%</b>}
          </div>
          {hasProgress && <div className="facts-track" aria-hidden="true"><i style={{width: `${percent}%`}} /></div>}
          <div className="facts-caption">
            {showBytes && <span>{progress}</span>}
            {batch && totalBytes > 0 && <span>预计下载 {bytes(totalBytes)}</span>}
            {planName && !!task.messages && <span>新增 {task.messages.toLocaleString()} 条消息</span>}
            {!!task.retryCount && <span>已重试 {task.retryCount} 次</span>}
          </div>
          {(!!speedNow || !!task.avgSpeed || !!task.peakSpeed) && <dl className="facts-speeds">
            {running && !stage && <div><dt>实时速度</dt><dd><SpeedValue value={speedNow} missing="0 B/s" /></dd></div>}
            <div><dt>平均速度</dt><dd><SpeedValue value={task.avgSpeed} /></dd></div>
            <div><dt>峰值速度</dt><dd><SpeedValue value={task.peakSpeed} /></dd></div>
          </dl>}
        </div>
      </div>
      {summary && <div className={`task-facts-result ${task.state}`}>
        <b>{running ? "当前进度" : task.state === "failed" ? "失败原因" : "执行结果"}</b>
        <span>{summary}</span>
      </div>}
    </section>
  );
}



const SPEED_WINDOW_PRESETS = [
  { value: 300, label: "5 分钟" },
  { value: 900, label: "15 分钟" },
  { value: 1800, label: "30 分钟" },
  { value: 3600, label: "1 小时" },
  { value: 7200, label: "2 小时" },
  { value: 0, label: "完整" },
];

type SpeedBandKind = "preparing" | "building" | "paused" | "reconnecting" | "retrying";

function bandMeta(kind: SpeedBandKind): { label: string; tipTitle: string } {
  switch (kind) {
    case "preparing":
      return { label: "准备中", tipTitle: "准备阶段（扫描 / 初始化）" };
    case "building":
      return { label: "更新网页", tipTitle: "校验媒体、生成封面与网页" };
    case "reconnecting":
      return { label: "重连网络", tipTitle: "代理切换 / 网络重连中" };
    case "retrying":
      return { label: "等待重试", tipTitle: "错误等待重试" };
    default:
      return { label: "已暂停", tipTitle: "任务暂停 / 无采样" };
  }
}


function TaskSpeedChart({ task, windowSec }: { task: TaskDetail; windowSec: number }) {
  const allSamples = task.series ?? [];
  const samples = useMemo(() => {
    if (allSamples.length < 2) return allSamples;
    const lastTs = allSamples[allSamples.length - 1].at || 0;
    if (lastTs <= 0 || windowSec <= 0) return allSamples;
    const cutoff = lastTs - windowSec * 1000;
    const filtered = allSamples.filter((s) => !s.at || s.at >= cutoff);
    return filtered.length >= 2 ? filtered : allSamples.slice(-2);
  }, [allSamples, windowSec]);
  const [hover, setHover] = useState<{ kind: "sample"; index: number } | { kind: "band"; bandKind: SpeedBandKind; x: number; at: number; startAt: number; endAt: number } | null>(null);
  const ceilingRef = useRef<{ taskId: string; windowSec: number; value: number }>({ taskId: task.id, windowSec, value: 0 });
  const gradId = useMemo(() => `taskSpeedGrad-${task.id.replace(/[^a-zA-Z0-9_-]/g, "") || "cur"}`, [task.id]);

  const geometry = useMemo(() => {
    if (samples.length < 2) return null;
    let peakVal = 0;
    for (const s of samples) {
      peakVal = Math.max(peakVal, s.now, s.peak ?? 0);
      if (s.avg > peakVal) peakVal = s.avg;
    }
    const prevCeiling = ceilingRef.current.taskId === task.id && ceilingRef.current.windowSec === windowSec && ceilingRef.current.value > 0
      ? ceilingRef.current.value
      : undefined;
    const max = pickSteppedRateCeiling(peakVal, 256 * 1024, task.state === "running" ? prevCeiling : undefined);
    ceilingRef.current = { taskId: task.id, windowSec, value: max };

    const first = samples[0].at || task.startedAt;
    const last = samples[samples.length - 1].at || task.finishedAt || Date.now();
    const span = Math.max(1, last - first);

    let monotonicTime = first > 0 && last > first;
    if (monotonicTime) {
      for (let i = 1; i < samples.length; i++) {
        if (!samples[i].at || samples[i].at < samples[i - 1].at) {
          monotonicTime = false;
          break;
        }
      }
    }

    const xs = samples.map((s, i) =>
      monotonicTime ? Math.max(0, Math.min(100, ((s.at - first) / span) * 100)) : (i / (samples.length - 1)) * 100
    );
    const yOf = (val: number) => 100 - Math.min(1, Math.max(0, val / max)) * 100;

    interface PlottedPoint {
      x: number;
      nowY: number;
      peakY: number;
      avgY: number;
      now: number;
      avg: number;
      peakNow: number;
      at: number;
      startAt: number;
      endAt: number;
      count: number;
    }

    const TARGET_FULL_WIDTH_POINTS = 140;
    const segments: Array<{
      nowLine: string;
      nowArea: string;
      peakLine: string;
      avgLine: string;
      singleNow?: { x: number; y: number };
      singleAvg?: { x: number; y: number };
    }> = [];
    const bands: Array<{ kind: SpeedBandKind; x1: number; x2: number; startAt: number; endAt: number }> = [];
    const plottedPoints: PlottedPoint[] = [];

    const isNonTransferPhase = (p?: string) =>
      p === "preparing" || p === "paused" || p === "reconnecting" || p === "retrying" || p === "building";

    const downsampleRange = (s: number, e: number): PlottedPoint[] => {
      const rawLen = e - s;
      if (rawLen <= 0) return [];
      const segWidthPct = Math.max(0.5, xs[e - 1] - xs[s]);
      const targetCount = Math.max(10, Math.round((segWidthPct / 100) * TARGET_FULL_WIDTH_POINTS));
      if (rawLen <= targetCount) {
        const out: PlottedPoint[] = [];
        for (let i = s; i < e; i++) {
          const item = samples[i];
          const at = item.at || first + span * (xs[i] / 100);
          out.push({
            x: xs[i],
            nowY: yOf(item.now),
            peakY: yOf(item.peak ?? item.now),
            avgY: yOf(item.avg),
            now: item.now,
            avg: item.avg,
            peakNow: item.peak ?? item.now,
            at,
            startAt: at,
            endAt: item.endAt || at,
            count: item.count || 1,
          });
        }
        return out;
      }

      const buckets: PlottedPoint[] = [];
      let cursor = s;
      for (let b = 0; b < targetCount; b++) {
        const bStart = cursor;
        const boundary = xs[s] + (xs[e - 1] - xs[s]) * (b + 1) / targetCount;
        while (cursor < e && (b === targetCount - 1 || xs[cursor] < boundary)) cursor++;
        const bEnd = cursor;
        if (bEnd === bStart) continue;
        let sumX = 0;
        let sumNow = 0;
        let sumAvg = 0;
        let sumAt = 0;
        let peakNow = 0;
        let count = 0;
        for (let i = bStart; i < bEnd; i++) {
          const item = samples[i];
          const weight = item.count || 1;
          count += weight;
          sumX += xs[i] * weight;
          sumNow += item.now * weight;
          sumAvg += item.avg * weight;
          sumAt += (item.at || first + span * (xs[i] / 100)) * weight;
          peakNow = Math.max(peakNow, item.peak ?? item.now);
        }
        const firstAt = samples[bStart].at || first + span * (xs[bStart] / 100);
        const lastAt = samples[bEnd - 1].endAt || samples[bEnd - 1].at || first + span * (xs[bEnd - 1] / 100);
        const x = b === 0 ? xs[s] : b === targetCount - 1 ? xs[e - 1] : sumX / count;
        const at = b === 0 ? firstAt : b === targetCount - 1 ? lastAt : Math.round(sumAt / count);
        const nowVal = sumNow / count;
        const avgVal = sumAvg / count;
        buckets.push({
          x,
          nowY: yOf(nowVal),
          peakY: yOf(peakNow),
          avgY: yOf(avgVal),
          now: nowVal,
          avg: avgVal,
          peakNow,
          at,
          startAt: firstAt,
          endAt: lastAt,
          count,
        });
      }


      return buckets;
    };

    let segStart = 0;
    const pushSegment = (start: number, end: number) => {
      // Trim non-transfer phase points out of active speed curves so they render
      // as clean semantic status bands instead of flat 0 B/s lines.
      let s = start;
      while (s < end && isNonTransferPhase(samples[s].phase) && samples[s].now === 0) s++;
      let e = end;
      while (e > s && isNonTransferPhase(samples[e - 1].phase) && samples[e - 1].now === 0) e--;
      const pts = downsampleRange(s, e);
      if (!pts.length) return;
      for (const p of pts) plottedPoints.push(p);
      const sn = pts.map((p) => ({ x: p.x, y: p.nowY }));
      const sp = pts.map((p) => ({ x: p.x, y: p.peakY }));
      const sa = pts.map((p) => ({ x: p.x, y: p.avgY }));
      const hasBuckets = pts.some((p) => p.count > 1);
      if (sn.length >= 2) {
        segments.push({
          nowLine: buildSmoothLinePath(sn, 0, 100),
          nowArea: buildSmoothAreaPath(sn, 100, 0, 100),
          peakLine: hasBuckets ? buildSmoothLinePath(sp, 0, 100) : "",
          avgLine: buildSmoothLinePath(sa, 0, 100),
        });
      } else if (sn.length === 1) {
        segments.push({
          nowLine: "",
          nowArea: "",
          peakLine: "",
          avgLine: "",
          singleNow: sn[0],
          singleAvg: sa[0],
        });
      }
    };

    const pushBand = (kind: SpeedBandKind, x1: number, x2: number, startAt: number, endAt: number) => {
      if (x2 <= x1) return;
      const lastBand = bands[bands.length - 1];
      if (lastBand && lastBand.kind === kind && lastBand.x2 === x1 && lastBand.endAt === startAt) {
        lastBand.x2 = x2;
        lastBand.endAt = endAt;
        return;
      }
      bands.push({ kind, x1, x2, startAt, endAt });
    };

    // Compacted history has irregular spacing. Only recorded phases indicate a stop.
    for (let i = 1; i < samples.length; i++) {
      const prev = samples[i - 1];
      const phase = prev.phase;
      if (prev.now !== 0 || !phase || !isNonTransferPhase(phase)) continue;
      if (i - 1 > segStart) pushSegment(segStart, i - 1);
      const kind = phase === "paused" || phase === "retrying" || phase === "reconnecting" || phase === "building" ? phase : "preparing";
      pushBand(kind, xs[i - 1], xs[i], prev.at, samples[i].at);
      segStart = i;
    }
    pushSegment(segStart, samples.length);

    return {
      max,
      first,
      span,
      plottedPoints,
      segments,
      bands,
    };
  }, [samples, task.id, task.startedAt, task.finishedAt, task.state, windowSec]);

  if (!geometry) {
    return <div className="chart-empty">这个任务没有保留速度采样。</div>;
  }

  const ticks = [0, 0.25, 0.5, 0.75, 1];
  const onMove = (event: ReactPointerEvent<HTMLDivElement>) => {
    const rect = event.currentTarget.getBoundingClientRect();
    if (!rect.width) return;
    const targetX = Math.max(0, Math.min(100, ((event.clientX - rect.left) / rect.width) * 100));
    for (const band of geometry.bands) {
      const pad = Math.min(0.8, (band.x2 - band.x1) * 0.15);
      if (targetX > band.x1 + pad && targetX < band.x2 - pad) {
        const at = geometry.first + geometry.span * (targetX / 100);
        setHover({ kind: "band", bandKind: band.kind, x: targetX, at, startAt: band.startAt, endAt: band.endAt });
        return;
      }
    }
    if (!geometry.plottedPoints.length) {
      setHover(null);
      return;
    }
    let best = 0;
    let bestDiff = Infinity;
    for (let i = 0; i < geometry.plottedPoints.length; i++) {
      const diff = Math.abs(geometry.plottedPoints[i].x - targetX);
      if (diff < bestDiff) {
        bestDiff = diff;
        best = i;
      }
    }
    setHover({ kind: "sample", index: best });
  };
  const hoveringPoint = hover?.kind === "sample" && geometry.plottedPoints[hover.index] ? geometry.plottedPoints[hover.index] : null;
  const hoverX = hoveringPoint ? hoveringPoint.x : hover?.kind === "band" ? hover.x : 0;
  const hoverNowY = hoveringPoint ? hoveringPoint.nowY : 100;
  const hoverPeakY = hoveringPoint ? hoveringPoint.peakY : 100;
  const hoverAvgY = hoveringPoint ? hoveringPoint.avgY : 100;
  const hoverTime = hoveringPoint
    ? hoveringPoint.at
    : hover?.kind === "band"
      ? hover.at
      : 0;
  const crossDay = new Date(geometry.first).toDateString() !== new Date(geometry.first + geometry.span).toDateString();
  const timeLabel = (at: number) => clockText(at, crossDay);
  const hoverTitle = hoveringPoint && hoveringPoint.count > 1 && timeLabel(hoveringPoint.startAt) !== timeLabel(hoveringPoint.endAt)
    ? `${timeLabel(hoveringPoint.startAt)} – ${timeLabel(hoveringPoint.endAt)}`
    : timeLabel(hoverTime);
  const tipPosition = hoverX > 68 ? "flip" : hoverX < 28 ? "start" : "";

  return (
    <div className="speed-chart">
      <div className="speed-chart-body">
        <div className="speed-y-axis" aria-hidden="true">
          {ticks.map((f) => (
            <span key={f} style={{ top: `${(1 - f) * 100}%` }}>{rate(geometry.max * f)}</span>
          ))}
        </div>
        <div className="speed-plot" onPointerMove={onMove} onPointerLeave={() => setHover(null)}>
          {geometry.bands.map((g, idx) => {
            const widthPct = Math.max(0.25, g.x2 - g.x1);
            const showDuration = widthPct >= 18;
            const showPill = widthPct >= 8;
            const meta = bandMeta(g.kind);
            return (
              <div
                key={`status-band-${idx}`}
                className={`speed-pause-band kind-${g.kind}`}
                style={{ left: `${g.x1}%`, width: `${widthPct}%` }}
                aria-hidden="true"
              >
                {showPill && (
                  <span className={`speed-pause-pill kind-${g.kind}`}>
                    {g.kind === "preparing" ? <Loader2 size={10} /> : g.kind === "paused" ? <Pause size={10} /> : <RefreshCw size={10} />}
                    <span>{showDuration ? `${meta.label} · ${duration(g.endAt - g.startAt)}` : meta.label}</span>
                  </span>
                )}
              </div>
            );
          })}
          <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-label="历史下载速度曲线">
            <defs>
              <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="var(--accent)" stopOpacity="0.24" />
                <stop offset="100%" stopColor="var(--accent)" stopOpacity="0.01" />
              </linearGradient>
            </defs>
            {ticks.map((f) => (
              <line key={f} className="grid" x1="0" x2="100" y1={(1 - f) * 100} y2={(1 - f) * 100} vectorEffect="non-scaling-stroke" />
            ))}
            {geometry.segments.map((seg, idx) => (
              <g key={`seg-${idx}`}>
                {seg.nowArea && <path className="now-area" d={seg.nowArea} fill={`url(#${gradId})`} />}
                {seg.peakLine && <path className="peak" d={seg.peakLine} vectorEffect="non-scaling-stroke" />}
                {seg.avgLine && <path className="avg" d={seg.avgLine} vectorEffect="non-scaling-stroke" />}
                {seg.nowLine && <path className="now" d={seg.nowLine} vectorEffect="non-scaling-stroke" />}
              </g>
            ))}
          </svg>
          {geometry.segments.map((seg, idx) =>
            seg.singleNow ? (
              <div
                key={`single-${idx}`}
                className="speed-point now"
                style={{ left: `${seg.singleNow.x}%`, top: `${seg.singleNow.y}%` }}
              />
            ) : null
          )}
          <div className="speed-x-axis" aria-hidden="true">
            {ticks.map((f, index) => (
              <span
                key={f}
                className={index === 0 ? "start" : index === ticks.length - 1 ? "end" : ""}
                style={{ left: `${f * 100}%` }}
              >
                {timeLabel(geometry.first + geometry.span * f)}
              </span>
            ))}
          </div>
          {hoveringPoint && (
            <>
              <div className="speed-crosshair" style={{ left: `${hoverX}%` }} />
              {hoveringPoint.count > 1 && <div className="speed-point peak" style={{ left: `${hoverX}%`, top: `${hoverPeakY}%` }} />}
              <div className="speed-point now" style={{ left: `${hoverX}%`, top: `${hoverNowY}%` }} />
              <div className="speed-point avg" style={{ left: `${hoverX}%`, top: `${hoverAvgY}%` }} />
              <div className={`speed-tip ${tipPosition}`} style={{ left: `${hoverX}%` }}>
                <b>{hoverTitle}</b>
                <span><i className="now" /> {hoveringPoint.count > 1 ? "区间速率" : "实时"} <em>{rate(hoveringPoint.now)}</em></span>
                {hoveringPoint.count > 1 && (
                  <span><i className="peak" /> 区间峰值 <em>{rate(hoveringPoint.peakNow)}</em></span>
                )}
                <span><i className="avg" /> 平均 <em>{rate(hoveringPoint.avg)}</em></span>
              </div>
            </>
          )}
          {hover?.kind === "band" && (
            <>
              <div className="speed-crosshair" style={{ left: `${hoverX}%` }} />
              <div className={`speed-tip ${tipPosition}`} style={{ left: `${hoverX}%` }}>
                <b>{timeLabel(hoverTime)}</b>
                <span>{bandMeta(hover.bandKind).tipTitle} <em>0 B/s</em></span>
                <span className="speed-tip-muted">持续 {duration(hover.endAt - hover.startAt)}</span>
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  );
}

interface DownloadConfigDraft {
  concurrent: number;
  threads: number;
  stallTimeoutSeconds: number;
  stalledFileRetries: number;
  networkRetryMinutes: number;
  unknownRetryCount: number;
  maxRepairPasses: number;
  transferAdjustment: string;
  reconnectTimeout: string;
}

function DownloadRate({ task, speed }: { task: TaskDetail; speed: number }) {
  const fillId = useId();
  const samples = task.series?.slice(-28).map((point) => point.now) ?? [];
  const max = Math.max(1, ...samples);
  const points = samples.map((value, i) => ({
    x: i * 144 / Math.max(1, samples.length - 1),
    y: 46 - (value / max) * 40,
  }));
  return (
    <div className="overview-rate">
      <div className="overview-reading">
        <span className="overview-rate-label">实时速度</span>
        <SpeedValue value={speed} missing={samples.length < 2 ? "测速中" : "0 B/s"} />
      </div>
      {points.length > 1 && <svg viewBox="0 0 144 50" preserveAspectRatio="none" aria-hidden="true">
        <defs>
          <linearGradient id={fillId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="currentColor" stopOpacity=".24" />
            <stop offset="100%" stopColor="currentColor" stopOpacity=".015" />
          </linearGradient>
        </defs>
        <path d={buildSmoothAreaPath(points, 50, 0, 50)} fill={`url(#${fillId})`} />
        <path d={buildSmoothLinePath(points, 0, 50)} stroke="currentColor" strokeWidth="1.8" fill="none"
          vectorEffect="non-scaling-stroke" strokeLinecap="round" />
      </svg>}
    </div>
  );
}

function OverviewTime({ task, live }: { task: TaskDetail; live: boolean }) {
  if (live) return <div><dt>预计剩余</dt><dd>{remainingTime(task.etaMs)}</dd></div>;
  const retry = task.state === "retrying";
  const time = retry ? task.nextRetryAt : task.finishedAt;
  if (!time) return <div><dt>累计耗时</dt><dd><TaskElapsed {...task} /></dd></div>;
  const otherDay = dateTime(time).slice(0, 10) !== dateTime(task.startedAt).slice(0, 10);
  return <div>
    <dt>{retry ? "下次重试" : task.state === "paused" ? "暂停时间" : "结束时间"}</dt>
    <dd data-tip={dateTimePrecise(time)}>{clockText(time, otherDay)}</dd>
  </div>;
}

function DownloadOverview({ task, speed, percent, result, pausing }: {
  task: TaskDetail; speed: number; percent: number; result: string; pausing: boolean;
}) {
  const { state, phase } = task;
  const batch = task.kind === "online-update-batch";
  const running = state === "running";
  const live = running && !batch && !pausing && phase !== "building" && phase !== "reconnecting" && phase !== "retrying";
  const connecting = live && !task.bytes && task.detail?.startsWith("正在连接");
  const progress = Math.round(percent);
  const title = batch ? task.title : task.chat || taskTitle(task);
  const SourceIcon = kindMeta(task.kind).icon;
  const kind = batch ? (task.mode === "archive" ? "批量在线归档" : "批量在线更新")
    : task.kind === "sync" ? "下载聊天" : kindMeta(task.kind).label;
  const stage = pausing ? "正在暂停" : phase === "building" ? "收尾中" : phase === "reconnecting" ? "重连中"
    : phase === "retrying" ? "重试中" : batch ? "进行中" : "下载中";
  const status = {
    running: { icon: Loader2, tone: "running", label: stage, heading: batch ? "当前进度" : stage },
    paused: { icon: Pause, tone: "warning", label: "已暂停", heading: "下载进度已保留" },
    stopped: { icon: Square, tone: "stopped", label: "已终止", heading: "本轮任务已结束" },
    failed: { icon: X, tone: "failed", label: "失败", heading: "失败原因" },
    retrying: { icon: RefreshCw, tone: "warning", label: "等待重试", heading: "等待自动重试" },
    partial: { icon: AlertTriangle, tone: "warning", label: "部分完成", heading: "部分内容未完成" },
    done: { icon: Check, tone: "done", label: "已完成", heading: "任务已完成" },
  }[state];
  const Icon = status.icon;
  const description = state === "paused" ? "继续任务时将从断点恢复" :
    state === "stopped" ? task.error || "已保留下载文件和任务记录" :
    state === "retrying" && !task.error && !task.detail ? "将按计划重新尝试下载" :
    state === "done" && !task.detail && !task.error && !noNewMedia(task) ? `累计耗时 ${fmtDuration(taskElapsed(task))}` : result;
  const showProgress = !running && (batch || !!task.total || !!task.totalBytes);
  return (
    <section className={`download-hero ${status.tone}`} aria-label="任务概览">
      <div className="overview-head">
        <div className="download-hero-icon" role="progressbar" aria-label="任务进度" aria-valuenow={progress}
          style={running ? { background: `conic-gradient(var(--accent) ${percent}%, var(--surface-3) 0)` } : undefined}>
          {running ? <b>{progress}%</b> : <Icon size={34} strokeWidth={2.2} />}
        </div>
        <div className="overview-identity">
          <div className="overview-title">
            <h2 data-tip={title}>{title}</h2>
            <span className="overview-state">
              {connecting ? "连接中" : status.label}
              {showProgress && state !== "done" && ` · ${progress}%`}
            </span>
          </div>
          <div className="overview-meta">
            {title !== kind && <span><SourceIcon size={15} />{kind}</span>}
            <span data-tip={dateTimePrecise(task.startedAt)}><Clock3 size={15} />开始于 {dateTime(task.startedAt)}</span>
          </div>
          {live && !connecting && !task.bytes && task.detail && !task.detail.startsWith("正在下载") &&
            <div className="overview-detail" data-tip={task.detail}>{task.detail}</div>}
        </div>
        {live ? <DownloadRate task={task} speed={speed} /> :
          <div className="overview-note" role="status">
            <b>{status.heading}</b>
            <span data-tip={description}>{description}</span>
          </div>}
        {!running && <span className="download-hero-watermark" aria-hidden="true"><Icon size={80} strokeWidth={1.4} /></span>}
      </div>
      <dl className="overview-metrics">
        {batch ? <>
          <div><dt>预计下载</dt><dd>{task.totalBytes ? bytes(task.totalBytes) : "—"}</dd></div>
          <div><dt>已完成 / 总聊天</dt><dd>{task.batch?.filter(item => item.state === "done").length ?? 0} <small>/ {task.batch?.length ?? 0} 个</small></dd></div>
          <div><dt>消息</dt><dd>{(task.messages ?? 0).toLocaleString()} <small>条</small></dd></div>
          <div><dt>媒体</dt><dd>{(task.media ?? 0).toLocaleString()} <small>个 · 图片 {task.images ?? 0} / 视频 {task.videos ?? 0}</small></dd></div>
        </> : <>
          <div><dt>已下载 / {task.totalBytesEstimated ? "预计总大小" : "总大小"}</dt>
            <dd>{bytes(task.bytes ?? 0)} <small>/ {task.totalBytes ? bytes(task.totalBytes) : "—"}</small></dd></div>
          <div><dt>已完成 / 总媒体</dt>
            <dd>{(task.done ?? 0).toLocaleString()} <small>/ {task.total?.toLocaleString() ?? "—"} 个</small></dd></div>
          <div><dt>平均速度</dt><dd><SpeedValue value={task.avgSpeed} /></dd></div>
          <div><dt>峰值速度</dt><dd><SpeedValue value={task.peakSpeed} /></dd></div>
        </>}
        <OverviewTime task={task} live={live} />
      </dl>
    </section>
  );
}

export function TaskDetailView({ task, taskIds, sameLibrary, onBack, onOpenTask, onOpenBatchChildTask, onOpenPlans, toast, fromPlan = false, backLabel }: {
  task: TaskDetail;
  taskIds: ReadonlySet<string>;
  sameLibrary: boolean;
  onBack: () => void;
  onOpenTask: (taskId: string) => void;
  onOpenBatchChildTask?: (taskId: string) => void;
  onOpenPlans: (planId?: string, runId?: string) => void;
  toast: (msg: string, err?: boolean) => void;
  fromPlan?: boolean;
  backLabel?: string;
}) {
  const [showAll, setShowAll] = useState(false);
  const [recordPage, setRecordPage] = useState(1);
  const [speedWindowSec, setSpeedWindowSec] = useState(1800);
  const [busyAction, setBusyAction] = useState<"" | "resume" | "rebuild" | "pause" | "stop" | "config" | "pause-batch" | "resume-batch">("");
  const [pauseRequested, setPauseRequested] = useState(false);
  const [configOpen, setConfigOpen] = useState(false);
  const [pendingOpen, setPendingOpen] = useState(false);
  const [configDraft, setConfigDraft] = useState<DownloadConfigDraft>({
    concurrent: task.concurrent ?? 4, threads: task.threads ?? 4,
    stallTimeoutSeconds: 60, stalledFileRetries: 1, networkRetryMinutes: 30,
    unknownRetryCount: 2, maxRepairPasses: 3, transferAdjustment: "increase", reconnectTimeout: "60s",
  });
  const [transfer, setTransfer] = useState<DownloadConfigDraft | null>(null);
  const meta = kindMeta(task.kind);
  const planned = task.kind === "sync-plan";
  const batchTask = task.kind === "online-update-batch";
  const chatSlug = useTaskChatSlug(task);
  const batchItems = task.batch ?? [];
  const batchHasUnfinished = batchItems.some((item) => item.state !== "done");
  // Plan-sync tasks are download tasks too; only non-download records keep the
  // compact summary layout without transfer modules.
  const showTransfer = meta.group === "download" && !batchTask;
  const running = task.state === "running";
  const building = running && task.phase === "building";
  const preparing = preparingTask(task);
  const failed = task.state === "failed";
  const partial = task.state === "partial";
  const paused = task.state === "paused";
  const stopped = task.state === "stopped";
  const pausing = pauseRequested && running;
  const percent = task.state === "done" ? 100 : Math.max(0, Math.min(100, task.percent));
  const series = task.series ?? [];
  const active = task.active ?? [];
  const completed = task.completed ?? [];
  const speedNow = running && !building ? task.speedNow ?? series.at(-1)?.now ?? 0 : 0;
  const plannedCounts = [task.images ?? 0, task.videos ?? 0, task.audio ?? 0, task.files ?? 0];
  const doneCounts = [task.doneImages ?? 0, task.doneVideos ?? 0, task.doneAudio ?? 0, task.doneFiles ?? 0];
  const hasPlan = plannedCounts.some((n) => n > 0);
  // Only use recorded bytes. File counts cannot tell us how big a video or
  // document is, and old task records may not have a per-type plan.
  const records = task.recordsComplete === false ? [] : completed;
  const exactCounts = task.recordsComplete && records.length === task.done;
  const sizedTotals = MEDIA_GROUPS.map((group, index) => {
    let recordDone = 0;
    let doneSize = 0;
    for (const file of records) {
      if (mediaGroup(file.kind) !== group.key) continue;
      recordDone++;
      doneSize += file.transferred > 0 ? file.transferred : Math.max(0, file.expected);
    }
    for (const file of active) {
      if (mediaGroup(file.kind) === group.key) doneSize += Math.max(0, file.transferred);
    }
    const count = hasPlan ? plannedCounts[index] : recordDone;
    const done = Math.min(count, exactCounts || !task.doneStats ? recordDone : doneCounts[index]);
    const plannedBytes = task.planMediaBytes?.[group.key] ?? 0;
    const totalSize = plannedBytes >= doneSize ? plannedBytes : 0;
    return { ...group, count, done, totalSize, doneSize, staleTotal: plannedBytes > 0 && plannedBytes < doneSize };
  });
  const totalCount = sizedTotals.reduce((sum, item) => sum + item.count, 0);
  const planSuffix = task.chat ? ` · ${task.chat}` : "";
  const planName = planned && planSuffix && task.title.endsWith(planSuffix)
    ? task.title.slice(0, -planSuffix.length)
    : task.title;
  const pageSize = 10;
  const recordPages = Math.max(1, Math.ceil(completed.length / pageSize));
  const safePage = Math.min(recordPage, recordPages);
  const pageRecords = completed.slice((safePage - 1) * pageSize, safePage * pageSize);
  const defaultResult = {
    running: "任务进行中", paused: "任务已暂停", stopped: "任务已终止", done: "任务完成",
    failed: "任务失败", partial: "部分媒体未能下载", retrying: "等待自动重试",
  }[task.state];
  const result = pausing ? "正在安全暂停，当前文件结束后会保留进度…" : task.error ||
    (noNewMedia(task) ? "同步完成，本次没有产生媒体下载" : task.detail || defaultResult);
  const currentSettings = running ? transfer : null;
  const concurrent = task.concurrent || currentSettings?.concurrent;
  const threads = task.threads || currentSettings?.threads;
  const stallSeconds = task.stallTimeoutSeconds || currentSettings?.stallTimeoutSeconds;
  const adjustment = task.transferAdjustment || currentSettings?.transferAdjustment || "";
  const retryLabel: Record<string, string> = {
    increase: "逐步增加线程",
    "increase-both": "线程与并发递增",
    decrease: "逐步降低线程",
    keep: "保持当前配置",
  };

  useEffect(() => {
    if (!running) return;
    const controller = new AbortController();
    call<Partial<DownloadConfigDraft>>("getSettings", undefined, controller.signal)
      .then((settings) => {
        if (controller.signal.aborted) return;
        setTransfer({
          concurrent: task.concurrent ?? settings.concurrent ?? 4,
          threads: task.threads ?? settings.threads ?? 4,
          stallTimeoutSeconds: settings.stallTimeoutSeconds ?? 60,
          stalledFileRetries: settings.stalledFileRetries ?? 1,
          networkRetryMinutes: settings.networkRetryMinutes ?? 30,
          unknownRetryCount: settings.unknownRetryCount ?? 2,
          maxRepairPasses: settings.maxRepairPasses ?? 3,
          transferAdjustment: settings.transferAdjustment ?? "increase",
          reconnectTimeout: settings.reconnectTimeout ?? "60s",
        });
      })
      .catch(() => undefined);
    return () => controller.abort();
  }, [running, task.id, task.concurrent, task.threads]);

  const openConfig = () => {
    const base = transfer ?? configDraft;
    setConfigDraft({ ...base, concurrent: concurrent || base.concurrent, threads: threads || base.threads });
    setConfigOpen(true);
  };

  const setConfigField = <K extends keyof DownloadConfigDraft>(key: K, value: DownloadConfigDraft[K]) => {
    setConfigDraft((draft) => ({ ...draft, [key]: value }));
  };

  const applyConfig = async () => {
    if (busyAction) return;
    setBusyAction("config");
    try {
      const nextTask = await call<string>("setDownloadConfig", configDraft);
      setTransfer(configDraft);
      setConfigOpen(false);
      if (nextTask) {
        toast("下载配置已更新，正在按新配置继续");
        onOpenTask(nextTask);
      } else {
        toast("下载配置已保存");
      }
    } catch (e) {
      toast((e as Error).message, true);
    } finally {
      setBusyAction("");
    }
  };

  useEffect(() => {
    if (pauseRequested && task.state !== "running") setPauseRequested(false);
  }, [pauseRequested, task.state]);

  useEffect(() => {
    if (!pauseRequested) return;
    const timer = window.setTimeout(() => setPauseRequested(false), 10000);
    return () => window.clearTimeout(timer);
  }, [pauseRequested]);

  const pause = async () => {
    if (busyAction || pausing) return;
    setBusyAction("pause");
    setPauseRequested(true);
    toast("正在安全暂停，已完成文件会保留");
    try {
      await call("pause");
    } catch (e) {
      setPauseRequested(false);
      toast((e as Error).message, true);
    } finally {
      setBusyAction("");
    }
  };

  const resume = async () => {
    if (!chatSlug || busyAction) return;
    setBusyAction("resume");
    try {
      const nextTask = await call<string>("startOneClick", { libraryKey: task.libraryKey, slug: chatSlug });
      toast("已继续下载，已完成文件和进度会保留");
      onOpenTask(nextTask || task.id);
    } catch (e) {
      toast((e as Error).message, true);
    } finally {
      setBusyAction("");
    }
  };

  const pauseBatch = async () => {
    if (busyAction) return;
    setBusyAction("pause-batch");
    try {
      await call("pauseBatchTask", { id: task.id });
      toast("批量更新已暂停，退出软件后仍可继续");
      onOpenTask(task.id);
    } catch (e) {
      toast((e as Error).message, true);
    } finally {
      setBusyAction("");
    }
  };

  const resumeBatch = async () => {
    if (busyAction) return;
    setBusyAction("resume-batch");
    try {
      const paused = task.state === "paused";
      const nextTask = await call<string>(paused ? "resumeOnlineUpdateBatch" : "retryOnlineUpdateBatch", { id: task.id });
      toast(paused ? "已继续批量更新，未完成的聊天会接着处理" : "已创建新的批量更新任务，仅包含未完成的聊天");
      onOpenTask(nextTask || task.id);
    } catch (e) {
      toast((e as Error).message, true);
    } finally {
      setBusyAction("");
    }
  };

  const rebuild = async () => {
    if (!chatSlug || busyAction) return;
    setBusyAction("rebuild");
    try {
      await call("startRefreshWeb", { libraryKey: task.libraryKey, slug: chatSlug });
      toast("重建任务已加入任务中心，将补齐封面与网页");
    } catch (e) {
      toast((e as Error).message, true);
    } finally {
      setBusyAction("");
    }
  };

  const stop = async () => {
    if (busyAction) return;
    setBusyAction("stop");
    try {
      await call("stopTask", { id: task.id });
      toast("已请求终止，已下载文件会保留");
      onOpenTask(task.id);
    } catch (e) {
      toast((e as Error).message, true);
    } finally {
      setBusyAction("");
    }
  };

  return (
    <>
      <div className="page-head download-detail-head">
        <button className="btn" onClick={onBack}>
          <ArrowLeft size={14} /> {backLabel || (fromPlan ? "返回同步计划" : "返回任务中心")}
        </button>
        <div className="actions">
          {sameLibrary && !batchTask && <TaskChatButton slug={task.slug} chatId={task.chatId} name={task.chat} libraryKey={task.libraryKey} chatType={task.chatType} />}
          {!planned && !batchTask && task.kind !== "sync-all" && running && !building && !pausing && (
            <button className="btn ghost" onClick={openConfig}>
              <SlidersHorizontal size={13} /> 下载配置
            </button>
          )}
          {sameLibrary && !building && !batchTask && chatSlug && (!planned || !running) && (
            <button className="btn ghost" disabled={!!busyAction} onClick={() => void rebuild()} data-tip="重新生成数据、网页与缺失的视频封面">
              {busyAction === "rebuild" ? <Loader2 size={13} className="spin" /> : <RefreshCw size={13} />}
              重建网页
            </button>
          )}
          {sameLibrary && !batchTask && chatSlug && (
            <button
              className="btn ghost"
              onClick={() => openLibraryWeb(chatSlug, { libraryKey: task.libraryKey }).catch((e: Error) => toast(e.message, true))}
            >
              <Globe size={13} /> 打开档案库网页
            </button>
          )}
          {!planned && (running || paused || (partial && !batchTask)) && (
            <button className="btn stop-action" disabled={!!busyAction} onClick={() => void stop()}>
              {busyAction === "stop" ? <Loader2 size={13} className="spin" /> : <Square size={13} />}
              {batchTask ? "结束批量更新" : "结束任务"}
            </button>
          )}
          {sameLibrary && !planned && chatSlug && (failed || partial || paused) && (
            <button className="btn primary" disabled={!!busyAction} onClick={() => void resume()}>
              {busyAction === "resume" ? <Loader2 size={13} className="spin" /> : <Play size={13} />}
              继续下载
            </button>
          )}
          {sameLibrary && batchTask && (paused || ((failed || stopped || partial) && batchHasUnfinished)) && (
            <button className="btn primary" disabled={!!busyAction} onClick={() => void resumeBatch()}>
              {busyAction === "resume-batch" ? <Loader2 size={13} className="spin" /> : <Play size={13} />}
              {paused ? "继续更新" : "重试未完成"}
            </button>
          )}
          {batchTask && running && (
            <button className="btn warn" disabled={!!busyAction} onClick={() => void pauseBatch()}>
              {busyAction === "pause-batch" ? <Loader2 size={13} className="spin" /> : <Pause size={13} />}
              暂停更新
            </button>
          )}
          {!planned && !batchTask && task.kind !== "sync-all" && running && !building && (pausing ? (
            <button className="btn warn" disabled>
              <Loader2 size={13} className="spin" /> 正在暂停…
            </button>
          ) : (
            <button className="btn warn" disabled={!!busyAction} onClick={() => void pause()}>
              {busyAction === "pause" ? <Loader2 size={13} className="spin" /> : <Pause size={13} />}
              暂停
            </button>
          ))}
          {planned && <button className="btn primary" onClick={() => onOpenPlans(task.planId, task.planRunId)}><CalendarClock size={13} /> 查看同步计划</button>}
        </div>
      </div>

      {preparing ? <PreparationPanel task={task} planName={planName} toast={toast} /> :
        <DownloadOverview task={task} speed={speedNow} percent={percent} result={result} pausing={pausing} />}

      {!sameLibrary && <div className="task-info-error" role="status">请切换回任务所属档案库后查看聊天或继续下载。</div>}
      {!running && task.webWarning && !result.includes(task.webWarning) && <div className="task-info-error" role="status">
        <AlertTriangle size={14} /><span>{task.webWarning}</span>
      </div>}

      {task.kind === "sync-all" && !!task.batch?.length && <section className="panel task-batch-panel">
        <div className="panel-head"><h3><Download size={14} /> 下载聊天</h3><span className="meta">{task.batch.length} 个聊天</span></div>
        <table className="table task-files-table task-batch-table">
          <thead><tr><th>聊天</th><th>状态</th><th className="center">详情</th></tr></thead>
          <tbody>{task.batch.map((item) => <tr key={item.slug}>
            <td>{item.name}</td>
            <td data-tip={item.error}>{stopped && !item.state ? "未执行" : item.status}{item.error && item.state === "done" && " · 封面待补齐"}</td>
            <td className="center">{sameLibrary && <TaskChatButton compact slug={item.slug} name={item.name} chatId={item.chatId} chatType={item.chatType} peer={item.peer} />}</td>
          </tr>)}</tbody>
        </table>
      </section>}


      {batchTask && !!batchItems.length && <section className="panel task-batch-panel">
        <div className="panel-head">
          <h3><RefreshCw size={14} /> 更新聊天</h3>
          <span className="meta">{batchItems.length} 个聊天 · 点击任一行查看单聊下载详情</span>
        </div>
        <div className="batch-table-scroll">
        <table className="table task-files-table task-batch-table online-batch-table">
          <thead><tr>
            <th className="batch-col-chat">聊天</th>
            <th className="batch-col-new center">消息</th>
            <th className="batch-col-media center">媒体</th>
            <th className="batch-col-image center"><span className="batch-th image"><ImageIcon size={11} /> 图片</span></th>
            <th className="batch-col-video center"><span className="batch-th video"><Video size={11} /> 视频</span></th>
            <th className="batch-col-audio center"><span className="batch-th audio"><Music size={11} /> 音频</span></th>
            <th className="batch-col-file center"><span className="batch-th file"><FileText size={11} /> 文件</span></th>
            <th className="batch-col-size">大小</th>
            <th className="batch-col-progress">下载进度</th>
            <th className="batch-col-status center">状态</th>
            <th className="batch-col-open" aria-label="打开详情" />
          </tr></thead>
          <tbody>{batchItems.map((item, index) => {
            const percent = item.state === "done" ? 100 : Math.max(0, Math.min(100, item.percent ?? 0));
            const total = item.totalBytes || item.bytes || 0;
            const downloaded = item.downloadedBytes || (item.state === "done" ? total : 0);
            const childId = item.taskId && taskIds.has(item.taskId) ? item.taskId : undefined;
            const open = () => { if (childId) (onOpenBatchChildTask ?? onOpenTask)(childId); };
            const hue = (index * 47) % 360;
            const displayState = item.state === "running" && (task.state === "paused" || task.state === "stopped") ? task.state : item.state;
            const displayStatus = item.state === "running" && task.state === "paused"
              ? "已暂停"
              : item.state === "running" && task.state === "stopped"
                ? "已终止"
                : (item.status || "等待更新");
            return (
              <tr
                key={`${item.slug || item.name}-${index}`}
                className={childId ? "batch-row-open" : ""}
                tabIndex={childId ? 0 : undefined}
                onClick={open}
                onKeyDown={(event) => {
                  if (event.target !== event.currentTarget) return;
                  if (event.key === "Enter" || event.key === " ") {
                    event.preventDefault();
                    open();
                  }
                }}
                data-tip={childId ? "打开该聊天的下载任务详情" : item.taskId ? "子任务详情已不可用" : undefined}
              >
                <td className="batch-col-chat">
                  <span className="batch-chat">
                    <span className="batch-avatar" style={{ background: `linear-gradient(135deg, hsl(${hue} 52% 54%), hsl(${(hue + 38) % 360} 56% 40%))` }}>
                      {Array.from(item.name || "?")[0]}
                    </span>
                    <span className="batch-chat-text">
                      <b data-tip={item.name}>{item.name}</b>
                      {item.onlineName && item.onlineName !== item.name && <small>在线：{item.onlineName}</small>}
                    </span>
                    {sameLibrary && <TaskChatButton compact slug={item.slug} name={item.name} chatId={item.chatId} chatType={item.chatType} peer={item.peer} />}
                  </span>
                </td>
                <td className="batch-col-new center">{(item.messages ?? 0).toLocaleString()}</td>
                <td className="batch-col-media center strong">{(item.media ?? 0).toLocaleString()}</td>
                <td className="batch-col-image center">{(item.images ?? 0).toLocaleString()}</td>
                <td className="batch-col-video center">{(item.videos ?? 0).toLocaleString()}</td>
                <td className="batch-col-audio center">{(item.audio ?? 0).toLocaleString()}</td>
                <td className="batch-col-file center">{(item.files ?? 0).toLocaleString()}</td>
                <td className="batch-col-size"><b>{total > 0 ? bytes(total) : "—"}</b></td>
                <td className="batch-col-progress">
                  {item.state === "running" || percent > 0 || item.state === "done" ? (
                    <div className={`batch-progress ${displayState || ""}`}>
                      <div className="batch-progress-top">
                        <div className="mini"><i className={displayState || ""} style={{ width: `${item.state === "running" ? Math.max(1, percent) : percent}%` }} /></div>
                        <span>{percent}%</span>
                      </div>
                      <small>
                        {downloaded > 0 ? bytes(downloaded) : ""}{total > 0 ? ` / ${bytes(total)}` : ""}
                        {item.speed ? <> · <SpeedValue value={item.speed} /></> : null}
                        {item.totalMedia ? ` · ${item.doneMedia ?? 0}/${item.totalMedia} 个` : ""}
                      </small>
                    </div>
                  ) : <span className="muted">—</span>}
                </td>
                <td className="batch-col-status center">
                  <span className={`batch-status ${displayState || ""}`}>{displayStatus}</span>
                  {item.error
                    ? <small className="bad" data-tip={item.error}>{item.error}</small>
                    : item.state !== "running" && item.state !== "done" && item.detail
                      ? <small data-tip={item.detail}>{item.detail}</small>
                      : null}
                </td>
                <td className="batch-col-open">{childId ? <ChevronRight size={14} /> : null}</td>
              </tr>
            );
          })}</tbody>
        </table>
        </div>
      </section>}

      {showTransfer && !preparing && (totalCount > 0 || running || !!task.total) && (
        <div className="download-breakdown">
          {totalCount > 0 && <section className="panel download-media-panel">
            <div className="download-media-panel-head">
              <h3><ChartPie size={17} />本次媒体构成</h3>
              {sameLibrary && chatSlug && !chatSlug.startsWith("online:") && (() => {
                const remainCount = Math.max(0, (task.total ?? 0) - (task.done ?? 0));
                const showAlert = partial || failed;
                return (
                  <button
                    type="button"
                    className={`btn sm ghost${showAlert ? " pending-media-trigger" : ""}`}
                    data-tip={showAlert ? "查看未完成媒体并管理永久跳过列表" : "管理永久跳过列表"}
                    onClick={() => setPendingOpen(true)}
                  >
                    {showAlert ? <AlertTriangle size={13} /> : <ListTodo size={13} />}
                    {showAlert ? (remainCount > 0 ? `未完成 (${remainCount})` : "未完成") : "跳过管理"}
                  </button>
                );
              })()}
            </div>
            <div className="overview-grid">
              {sizedTotals.map(({ key, icon: Icon, label, done, count, doneSize, totalSize, staleTotal }) => {
                const size = doneSize > 0 ? bytes(doneSize) : count > 0 && !done && !task.bytes ? "0 B" : "—";
                const total = totalSize > 0 ? bytes(totalSize) : "—";
                const sizeText = staleTotal && doneSize > 0
                  ? `${size}（历史记录）`
                  : count || doneSize ? (totalSize > 0 ? `${size} / ${total}` : size) : "—";
                return <div className={`download-media-card ${key}`} key={key}>
                  <span className="download-media-icon"><Icon size={17} /></span>
                  <div>
                    <div className="overview-count">{label} <b>{done.toLocaleString()}</b> <span>/ {count.toLocaleString()}</span></div>
                    <div className="overview-size" data-tip={staleTotal ? "旧版任务重试时仅保留了剩余分母，已显示累计完成大小" : `已下载 ${size} · 总大小 ${total}`}>
                      {sizeText}
                    </div>
                  </div>
                </div>;
              })}
            </div>
          </section>}
          <section className="panel download-config-panel">
            <h3><SlidersHorizontal size={17} />下载配置</h3>
            <dl className="overview-grid">
              <div><dt>并发文件</dt><dd>{concurrent ? `${concurrent} 个` : "未记录"}</dd></div>
              <div><dt>单文件线程</dt><dd>{threads ? `${threads} 条` : "未记录"}</dd></div>
              <div><dt>卡住判定</dt><dd>{stallSeconds ? `${stallSeconds} 秒` : "未记录"}</dd></div>
              <div><dt>重试策略</dt><dd>{retryLabel[adjustment] ?? "未记录"}</dd></div>
            </dl>
          </section>
        </div>
      )}

      {(running || (paused && active.length > 0)) && showTransfer && !preparing && !building && (
        <TransferList files={active} paused={paused} concurrent={concurrent} />
      )}

      {showTransfer && !preparing && <TransferList files={completed} recent
        onShowAll={() => { setRecordPage(1); setShowAll(true); }} />}

      {showTransfer && !preparing && <section className="panel">
        <div className="panel-head task-speed-head">
          <h3><Activity size={14} /> 速度曲线</h3>
          <div className="task-speed-head-right">
            <span className="chart-legend">
              <i className="now" /> 实时
              {(task.series?.length ?? 0) > 140 && (
                <>
                  <i className="peak" /> 峰值
                </>
              )}
              <i className="avg" /> 平均
            </span>
            <div className="proxy-seg task-speed-window" role="radiogroup" aria-label="速度曲线时间窗口">
              {SPEED_WINDOW_PRESETS.map((w) => (
                <button
                  key={w.value}
                  type="button"
                  role="radio"
                  aria-checked={speedWindowSec === w.value}
                  className={speedWindowSec === w.value ? "on" : ""}
                  onClick={() => setSpeedWindowSec(w.value)}
                >
                  {w.label}
                </button>
              ))}
            </div>
          </div>
        </div>
        <TaskSpeedChart task={task} windowSec={speedWindowSec} />
      </section>}

      {!preparing && <TaskFacts task={task} kind={meta.label} planName={planned ? planName : undefined}
        result={result} batch={batchTask || task.kind === "sync-all"} toast={toast}
        speedNow={speedNow} percent={percent} />}

      {configOpen && createPortal(
        <div className="modal-backdrop" role="presentation" onMouseDown={(e) => { if (e.target === e.currentTarget && !busyAction) setConfigOpen(false); }}>
          <div className="modal download-config-modal" role="dialog" aria-modal="true" aria-labelledby="download-config-title">
            <div className="task-modal-head">
              <div>
                <h2 id="download-config-title">调整下载配置</h2>
                <p className="modal-sub">保存后当前任务会短暂停下，再从已完成文件继续，配置立即生效。</p>
              </div>
              <button className="icon-btn" aria-label="关闭下载配置" disabled={!!busyAction} onClick={() => setConfigOpen(false)}>
                <X size={15} />
              </button>
            </div>
            <div className="download-config-form">
              <label>
                <span>并发文件任务</span>
                <small>同时下载多少个媒体文件（1–8）</small>
                <input type="number" min={1} max={8} value={configDraft.concurrent}
                  onChange={(e) => setConfigField("concurrent", Math.max(1, Math.min(8, Number(e.target.value) || 1)))} />
              </label>
              <label>
                <span>单文件线程</span>
                <small>一个文件内部的并行分片数（1–16）</small>
                <input type="number" min={1} max={16} value={configDraft.threads}
                  onChange={(e) => setConfigField("threads", Math.max(1, Math.min(16, Number(e.target.value) || 1)))} />
              </label>
              <label>
                <span>卡住判定（秒）</span>
                <small>多久没有真实进度就暂缓文件（30–600）</small>
                <input type="number" min={30} max={600} value={configDraft.stallTimeoutSeconds}
                  onChange={(e) => setConfigField("stallTimeoutSeconds", Math.max(30, Math.min(600, Number(e.target.value) || 30)))} />
              </label>
              <label>
                <span>疑难文件重试</span>
                <small>反复卡住的文件最多重试几次（1–10）</small>
                <input type="number" min={1} max={10} value={configDraft.stalledFileRetries}
                  onChange={(e) => setConfigField("stalledFileRetries", Math.max(1, Math.min(10, Number(e.target.value) || 1)))} />
              </label>
              <label>
                <span>网络恢复窗口（分钟）</span>
                <small>断网后持续尝试多长时间（1–180）</small>
                <input type="number" min={1} max={180} value={configDraft.networkRetryMinutes}
                  onChange={(e) => setConfigField("networkRetryMinutes", Math.max(1, Math.min(180, Number(e.target.value) || 1)))} />
              </label>
              <label>
                <span>未知错误重试</span>
                <small>非网络错误的自动重试次数（0–10）</small>
                <input type="number" min={0} max={10} value={configDraft.unknownRetryCount}
                  onChange={(e) => setConfigField("unknownRetryCount", Math.max(0, Math.min(10, Number(e.target.value) || 0)))} />
              </label>
              <label>
                <span>最大修复轮数</span>
                <small>一次同步中最多补漏几轮（1–10）</small>
                <input type="number" min={1} max={10} value={configDraft.maxRepairPasses}
                  onChange={(e) => setConfigField("maxRepairPasses", Math.max(1, Math.min(10, Number(e.target.value) || 1)))} />
              </label>
              <label>
                <span>重连超时</span>
                <small>tdl 连接重建等待，例如 5m</small>
                <input type="text" value={configDraft.reconnectTimeout}
                  onChange={(e) => setConfigField("reconnectTimeout", e.target.value)} />
              </label>
              <div className="download-strategy-field wide">
                <span>重试传输策略</span>
                <small>反复卡住时如何调整并发参数</small>
                <div className="download-strategy-options">
                  {[
                    ["increase", "逐步增加线程（推荐）"],
                    ["increase-both", "线程和并发一起增加（试验）"],
                    ["decrease", "逐步降低线程"],
                    ["keep", "保持原配置"],
                  ].map(([value, label]) => (
                    <button
                      type="button"
                      key={value}
                      className={configDraft.transferAdjustment === value ? "on" : ""}
                      onClick={() => setConfigField("transferAdjustment", value)}
                    >
                      {label}
                    </button>
                  ))}
                </div>
              </div>
            </div>
            <div className="download-config-note">
              <SlidersHorizontal size={14} />
              <span>保存后会短暂停下并按新配置从已完成文件继续；暂停时间不计入任务耗时。</span>
            </div>
            <div className="modal-actions">
              <button className="btn ghost" disabled={!!busyAction} onClick={() => setConfigOpen(false)}>取消</button>
              <button className="btn primary" disabled={!!busyAction} onClick={() => void applyConfig()}>
                {busyAction === "config" ? <Loader2 size={13} className="spin" /> : <Check size={13} />}
                {busyAction === "config" ? "正在应用…" : "保存并立即生效"}
              </button>
            </div>
          </div>
        </div>,
        document.body
      )}

      {pendingOpen && chatSlug && !chatSlug.startsWith("online:") && (
        <PendingMediaDialog
          slug={chatSlug}
          chatName={task.chat || chatSlug}
          taskId={task.id}
          libraryKey={task.libraryKey}
          onClose={() => setPendingOpen(false)}
          toast={toast}
        />
      )}
      {showAll && createPortal(
        <div className="modal-backdrop" role="presentation" onMouseDown={(e) => { if (e.target === e.currentTarget) setShowAll(false); }}>
          <div className="modal task-records-modal" role="dialog" aria-modal="true" aria-labelledby="task-records-title">
            <div className="task-modal-head">
              <div>
                <h2 id="task-records-title">全部下载记录</h2>
                <p className="modal-sub">{taskTitle(task)} · {completed.length} 个媒体</p>
              </div>
              <button className="icon-btn" aria-label="关闭下载记录" onClick={() => setShowAll(false)}>
                <X size={15} />
              </button>
            </div>
            <div className="task-records-scroll transfer-list is-recent">
              {completed.length > 0 ? (
                <TransferRows files={pageRecords} recent />
              ) : (
                <div className="download-empty"><CheckCircle2 size={14} /> 没有可显示的文件记录。</div>
              )}
            </div>
            <div className="task-records-footer">
              <span>共 {completed.length} 条 · 第 {safePage}/{recordPages} 页</span>
              <div className="task-records-pager">
                <button className="icon-btn" aria-label="上一页" disabled={safePage <= 1} onClick={() => setRecordPage((page) => Math.max(1, page - 1))}>
                  <ChevronLeft size={14} />
                </button>
                <button className="icon-btn" aria-label="下一页" disabled={safePage >= recordPages} onClick={() => setRecordPage((page) => Math.min(recordPages, page + 1))}>
                  <ChevronRight size={14} />
                </button>
              </div>
              <button className="btn ghost" onClick={() => setShowAll(false)}>关闭</button>
            </div>
          </div>
        </div>,
        document.body
      )}
    </>
  );
}

export function TasksPage({
  tasks,
  boot,
  tab,
  onTabChange,
  planLocation,
  onPlanNavigate,
  onAccount,
  onLibrary,
  onRemote,
  restorePlanFocus,
  onPlanFocusHandled,
  focusTaskId = "",
  onFocusHandled,
  onRefresh,
  onClear,
  onDelete,
  toast,
}: {
  tasks: TaskInfo[];
  boot: Bootstrap | null;
  tab: "records" | "plans";
  onTabChange: (tab: "records" | "plans") => void;
  planLocation: SyncPlanLocation | null;
  onPlanNavigate: (location: SyncPlanLocation | null) => void;
  onAccount: () => void;
  onLibrary: () => void;
  onRemote: () => void;
  restorePlanFocus: boolean;
  onPlanFocusHandled: () => void;
  focusTaskId?: string;
  onFocusHandled?: () => void;
  onRefresh: () => void;
  onClear: () => void;
  onDelete: (ids: string[]) => void;
  toast: (msg: string, err?: boolean) => void;
}) {
  const [filter, setFilter] = useState("all");
  const [kind, setKind] = useState("all");
  const [query, setQuery] = useState("");
  const [active, setActive] = useState<TaskDetail | null>(null);
  const [activeParent, setActiveParent] = useState<TaskDetail | null>(null);
  const [activeFromPlan, setActiveFromPlan] = useState(false);
  const [modalTask, setModalTask] = useState<TaskDetail | null>(null);
  const [modalFromPlan, setModalFromPlan] = useState(false);
  const [selectionVersion, setSelectionVersion] = useState(0);
  const selection = useRef(0);
  const [clearConfirm, setClearConfirm] = useState(false);
  const modalRef = useRef<HTMLDialogElement>(null);
  const planTaskModalRef = useRef<HTMLDivElement>(null);
  const closeModal = () => { selection.current++; setModalTask(null); };

  useLayoutEffect(() => {
    if (!modalTask) return;
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const nativeDialog = modalFromPlan ? null : modalRef.current;
    const dialog = nativeDialog ?? planTaskModalRef.current;
    const focusable = () => Array.from(dialog?.querySelectorAll<HTMLElement>('button:not(:disabled), a[href], input:not(:disabled), [tabindex="0"]') ?? []).filter((element) => element.getClientRects().length > 0);
    const root = modalFromPlan ? document.getElementById("root") : null;
    const priorInert = root?.inert ?? false;
    if (root) root.inert = true;
    nativeDialog?.showModal();
    const focusClose = () => focusable()[0]?.focus({ preventScroll: true });
    const focusWhenReady = () => {
      if (!document.body.classList.contains("glass-ready") || document.body.classList.contains("glass-capturing")) return;
      observer?.disconnect();
      focusClose();
    };
    const observer = modalFromPlan ? new MutationObserver(focusWhenReady) : null;
    if (observer) {
      observer.observe(document.body, { attributes: true, attributeFilter: ["class"] });
      focusWhenReady();
    } else focusClose();
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        selection.current++;
        setModalTask(null);
      } else if (event.key === "Tab") {
        const items = focusable();
        const first = items[0];
        const last = items[items.length - 1];
        if (!first) { event.preventDefault(); dialog?.focus(); }
        else if (event.shiftKey && (document.activeElement === first || !dialog?.contains(document.activeElement))) { event.preventDefault(); last.focus(); }
        else if (!event.shiftKey && (document.activeElement === last || !dialog?.contains(document.activeElement))) { event.preventDefault(); first.focus(); }
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      observer?.disconnect();
      nativeDialog?.close();
      if (root) root.inert = priorInert;
      if (previous?.isConnected) previous.focus({ preventScroll: true });
    };
  }, [modalTask?.id, modalFromPlan]);

  useEffect(() => () => { selection.current++; }, []);

  const visible = useMemo(
    () =>
      tasks.filter((t) => {
        if (filter !== "all") {
          if (filter === "running") {
            if (t.state !== "running" && t.state !== "retrying") return false;
          } else if (t.state !== filter) {
            return false;
          }
        }
        if (kind !== "all" && t.kind !== kind) return false;
        const q = query.trim().toLowerCase();
        if (q && !`${taskTitle(t)} ${t.chat ?? ""} ${t.chatId ?? ""} ${t.detail ?? ""} ${t.error ?? ""}`.toLowerCase().includes(q)) return false;
        return true;
      }),
    [tasks, filter, kind, query]
  );
  const running = tasks.filter((t) => t.state === "running" || t.state === "retrying").length;
  const failed = tasks.filter((t) => t.state === "failed").length;
  const done = tasks.filter((t) => t.state === "done").length;

  const loadTask = async (taskID: string, fromPlan = false, parent: TaskDetail | null = null) => {
    const version = ++selection.current;
    const known = tasks.find((task) => task.id === taskID);
    const show = (detail: TaskDetail) => {
      setSelectionVersion(version);
      if (kindMeta(detail.kind).group === "download") {
        setModalTask(null);
        setActiveFromPlan(fromPlan);
        setActiveParent(parent);
        setActive(detail);
      } else {
        setActive(null);
        setActiveParent(null);
        setModalFromPlan(fromPlan);
        setModalTask(detail);
      }
    };
    try {
      const detail = await call<TaskDetail>("taskDetail", { id: taskID });
      if (version === selection.current) show(detail);
    } catch (e) {
      if (version !== selection.current) return;
      if ((e as Error).message === "任务不存在") {
        onDelete([taskID]);
        setSelectionVersion(version);
        toast("该任务记录已清理，列表已更新");
        return;
      }
      if (known) show({ ...known, series: [] });
      toast((e as Error).message, true);
    }
  };

  const openTask = (task: TaskInfo) => void loadTask(task.id);

  useEffect(() => {
    if (!focusTaskId) return;
    onTabChange("records");
    void loadTask(focusTaskId);
    onFocusHandled?.();
    // The focus id is a one-shot navigation intent from another page.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [focusTaskId]);

  const clearAll = () => {
    call("clearAllTasks")
      .then(() => {
        onClear();
        setClearConfirm(false);
        toast("已清理任务记录，进行中和等待重试的任务已保留");
      })
      .catch((e: Error) => toast(e.message, true));
  };

  const removeRecord = (task: TaskInfo) => {
    if (task.state === "running") {
      toast("进行中的任务不能删除记录，请先暂停或结束任务", true);
      return;
    }
    call("deleteTask", { id: task.id })
      .then(() => {
        onDelete([task.id]);
        toast("已删除任务记录，下载文件未受影响");
      })
      .catch((e: Error) => toast(e.message, true));
  };

  useEffect(() => {
    document.querySelector<HTMLElement>(".scroll")?.scrollTo({ top: 0 });
  }, [active?.id]);

  // Instant sync whenever the global task list poll observes a state or progress
  // transition (e.g. clicking "继续本轮" on a Sync Plan while viewing a paused task).
  const liveSummary = active ? tasks.find((t) => t.id === active.id) : undefined;
  useEffect(() => {
    if (!active || !liveSummary) return;
    if (
      liveSummary.state === active.state &&
      liveSummary.slug === active.slug && liveSummary.chatId === active.chatId && liveSummary.chatType === active.chatType &&
      liveSummary.done === active.done &&
      liveSummary.detail === active.detail &&
      liveSummary.retryCount === active.retryCount
    ) {
      return;
    }
    let cancelled = false;
    const version = selection.current;
    call<TaskDetail>("taskDetail", { id: active.id })
      .then((detail) => {
        if (!cancelled && selection.current === version) {
          setActive((current) => current && current.id === detail.id ? detail : current);
        }
      })
      .catch(() => { /* Next scheduled poll will catch up. */ });
    return () => { cancelled = true; };
  }, [active?.id, active?.state, active?.done, active?.detail, active?.retryCount, active?.slug, active?.chatId, active?.chatType,
    liveSummary?.slug, liveSummary?.chatId, liveSummary?.chatType, liveSummary?.state, liveSummary?.done, liveSummary?.detail, liveSummary?.retryCount]);

  useEffect(() => {
    if (!active) return;
    const live =
      active.state === "running" ||
      active.state === "paused" ||
      active.state === "retrying" ||
      (active.kind === "online-update-batch" && active.state === "stopped");
    if (!live) return;
    let cancelled = false;
    let timer: number;
    const poll = async () => {
      try {
        const detail = await call<TaskDetail>("taskDetail", { id: active.id });
        if (!cancelled && selection.current === selectionVersion) setActive((current) => current && current.id === detail.id ? detail : current);
      } catch { /* Keep the current snapshot until the next poll. */ }
      if (!cancelled && selection.current === selectionVersion) timer = window.setTimeout(poll, active.state === "running" ? 1000 : 1500);
    };
    timer = window.setTimeout(poll, active.state === "running" ? 1000 : 800);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [active?.id, active?.state, active?.kind, selectionVersion]);

  useEffect(() => {
    if (!modalTask) return;
    const modalLive = modalTask.state === "running" || modalTask.state === "paused" || modalTask.state === "retrying";
    if (!modalLive) return;
    let cancelled = false;
    let timer: number;
    const poll = async () => {
      try {
        const detail = await call<TaskDetail>("taskDetail", { id: modalTask.id });
        if (!cancelled && selection.current === selectionVersion) setModalTask((current) => current && current.id === detail.id ? detail : current);
      } catch { /* Keep the current snapshot until the next poll. */ }
      if (!cancelled && selection.current === selectionVersion) timer = window.setTimeout(poll, modalTask.state === "running" ? 800 : 1500);
    };
    timer = window.setTimeout(poll, 800);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [modalTask?.id, modalTask?.state, selectionVersion]);

  if (active) {
    return <TaskDetailView key={active.id} task={active} taskIds={new Set(tasks.map((item) => item.id))}
      sameLibrary={!active.libraryKey || active.libraryKey === boot?.libraryKey}
      fromPlan={activeFromPlan}
      backLabel={activeParent ? "返回批量任务" : undefined}
      onBack={() => {
        selection.current++;
        const parent = activeParent;
        setActive(null);
        setActiveParent(null);
        if (parent) void loadTask(parent.id);
      }}
      onOpenTask={(taskID) => void loadTask(taskID, false, activeParent)}
      onOpenBatchChildTask={(taskID) => void loadTask(taskID, false, active)}
      onOpenPlans={(planId, runId) => {
        selection.current++;
        setActive(null);
        setActiveParent(null);
        onTabChange("plans");
        onPlanNavigate(planId ? { planId, runId } : null);
      }}
      toast={toast} />;
  }

  const modalMeta = modalTask ? kindMeta(modalTask.kind) : null;
  const ModalIcon = modalMeta?.icon;
  const modalPercent = modalTask ? (modalTask.state === "done" ? 100 : Math.max(0, Math.min(100, modalTask.percent))) : 0;
  const modalChat = modalTask?.chat?.trim() || "";
  const modalSameLibrary = Boolean(modalTask && (!modalTask.libraryKey || modalTask.libraryKey === boot?.libraryKey));
  const modalChatSlug = useTaskChatSlug({
    libraryKey: modalTask?.libraryKey,
    slug: modalTask?.slug,
    chatId: modalTask?.chatId,
    chatType: modalTask?.chatType,
  });
  const modalOpenWeb = () => {
    if (!modalChatSlug || modalChatSlug.startsWith("online:")) return;
    void openLibraryWeb(modalChatSlug, { libraryKey: modalTask?.libraryKey }).catch((e: Error) => toast(e.message, true));
  };
  const modalHeading = modalTask ? (modalChat || taskTitle(modalTask)) : "";
  const modalCards = modalTask ? taskInfoCards(modalTask) : [];
  const modalMedia = modalTask ? taskMediaParts(modalTask) : [];
  const modalShowMedia = Boolean(modalTask && ((modalTask.media ?? 0) > 0 || modalMedia.some((part) => part.value > 0)));
  const modalChatLabel = modalTask ? taskChatIdLabel(modalTask) : "";
  const modalShowError = Boolean(modalTask?.error) && (modalTask?.state === "failed" || modalTask?.state === "partial");
  const modalContents = modalTask && <>
    <div className="task-modal-head task-info-head">
      <div className="task-info-heading">
        <div className="task-info-title-row">
          <h2 id="task-modal-title">{modalHeading}</h2>
          {modalMeta && (
            <span className={`kind-chip group-${modalMeta.group}`} data-tip={modalMeta.tip}>
              {ModalIcon && <ModalIcon size={11} />} {modalMeta.label}
            </span>
          )}
        </div>
        <div className="task-info-sub">
          <span className={`task-state ${modalTask.state}`}>
            {modalTask.state === "running" ? <Loader2 size={12} className="spin" /> : modalTask.state === "retrying" ? <RefreshCw size={12} /> : modalTask.state === "done" ? <CheckCircle2 size={12} /> : modalTask.state === "partial" ? <AlertTriangle size={12} /> : modalTask.state === "paused" ? <Pause size={12} /> : modalTask.state === "stopped" ? <Square size={12} /> : <XCircle size={12} />}
            {statusLabel(modalTask.state)}
          </span>
          {modalChatLabel && <span className="mono">{modalChatLabel}</span>}
          {modalTask.mode && <span className="task-info-mode">{modeLabel(modalTask.mode)}</span>}
          {modalChat && modalChat !== modalHeading && <b>{modalChat}</b>}
        </div>
      </div>
      <button className="icon-btn" aria-label="关闭任务详情" onClick={closeModal}>
        <X size={15} />
      </button>
    </div>

    <div className={`task-info-progress-card ${modalTask.state}`}>
      <div className="task-info-percent">
        <b>{modalPercent}</b><em>%</em>
      </div>
      <div className="task-info-progress-main">
        <div className="task-info-detail">{modalTask.detail || statusLabel(modalTask.state)}</div>
        <div className="task-info-bar">
          <i className={modalTask.state} style={{ width: `${modalTask.state === "running" ? Math.max(1, modalPercent) : modalPercent}%` }} />
        </div>
        <div className="task-info-times">
          <span>开始 <b>{dateTime(modalTask.startedAt)}</b></span>
          <span>结束 <b>{modalTask.finishedAt ? dateTime(modalTask.finishedAt) : modalTask.state === "running" ? "进行中" : "—"}</b></span>
          <span>耗时 <b><TaskElapsed state={modalTask.state} elapsedMs={modalTask.elapsedMs} startedAt={modalTask.startedAt} finishedAt={modalTask.finishedAt} /></b></span>
        </div>
      </div>
    </div>

    {(modalCards.length > 0 || modalShowMedia) && (
      <div className="task-info-grid">
        {modalCards.map((card) => (
          <div key={card.label} className={`task-info-card ${card.wide ? "wide" : ""}`}>
            <span>{card.label}</span>
            <b className={card.mono ? "mono" : ""}>{card.mono ? wrapPath(card.value) : card.value}</b>
          </div>
        ))}
        {modalShowMedia && (
          <div className="task-info-card wide task-media-card">
            <span>媒体构成</span>
            <div className="task-media-grid">
              {modalMedia.map((part) => (
                <div key={part.label}>
                  <em>{part.label}</em>
                  <b>{part.value.toLocaleString()}</b>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
    )}

    {modalShowError && (
      <div className="task-info-error" role="alert">
        <AlertTriangle size={14} />
        <span>{modalTask.error}</span>
      </div>
    )}

    {modalTask.kind === "import-official-batch" && !!modalTask.batch?.length && <div className="task-import-chats">{modalTask.batch.map((item, index) => (
      <div className="batch-chat" key={index}>
        <span className="batch-chat-text"><b>{item.name}</b></span>
        <small>{item.status}</small>
        {(!modalTask.libraryKey || modalTask.libraryKey === boot?.libraryKey) && <TaskChatButton compact slug={item.slug} name={item.name} chatId={item.chatId} chatType={item.chatType} peer={item.peer} beforeOpen={closeModal} />}
      </div>
    ))}</div>}
    <div className="modal-actions">
      {modalSameLibrary && modalChatSlug && !modalChatSlug.startsWith("online:") && (
        <button type="button" className="btn ghost" data-tip="在浏览器中打开档案库网页并定位到此聊天" onClick={modalOpenWeb}>
          <Globe size={13} /> 打开档案库网页
        </button>
      )}
      {modalSameLibrary && <TaskChatButton slug={modalTask.slug} chatId={modalTask.chatId} name={modalTask.chat} libraryKey={modalTask.libraryKey} chatType={modalTask.chatType} beforeOpen={closeModal} />}
      <button className="btn ghost" onClick={closeModal}><X size={12} /> 关闭</button>
    </div>
  </>;

  return (
    <div className="task-center-workspace">
      <div className="page-head">
        <div className="task-center-tabs" role="tablist" aria-label="任务中心" onKeyDown={(e) => {
          if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) return;
          e.preventDefault();
          const next = e.key === "Home" ? "records" : e.key === "End" ? "plans" : tab === "records" ? "plans" : "records";
          onTabChange(next);
          e.currentTarget.querySelector<HTMLButtonElement>(`#task-tab-${next}`)?.focus();
        }}>
          <button id="task-tab-records" role="tab" type="button" aria-controls="task-records" aria-selected={tab === "records"} tabIndex={tab === "records" ? 0 : -1} className={tab === "records" ? "on" : ""} onClick={() => onTabChange("records")}><ListTodo size={15} /> 任务记录</button>
          <button id="task-tab-plans" role="tab" type="button" aria-controls="task-plans" aria-selected={tab === "plans"} tabIndex={tab === "plans" ? 0 : -1} className={tab === "plans" ? "on" : ""} onClick={() => onTabChange("plans")}><CalendarClock size={15} /> 同步计划</button>
        </div>
        {tab === "records" && <div className="task-record-actions actions">
          <button className="btn ghost" onClick={onRefresh}><RefreshCw size={13} /> 刷新状态</button>
          <button className="btn danger" disabled={tasks.every((t) => t.state === "running")} onClick={() => setClearConfirm(true)}><Trash2 size={13} /> 全部删除</button>
        </div>}
      </div>

      {tab === "plans" ? (
        <div id="task-plans" role="tabpanel" aria-labelledby="task-tab-plans" className="task-center-content">
          <SyncPlans boot={boot} tasks={tasks} location={planLocation} onNavigate={onPlanNavigate} onAccount={onAccount} onLibrary={onLibrary}
            onRemote={onRemote} onOpenTask={(id) => void loadTask(id, true)} restoreRecoveryFocus={restorePlanFocus}
            onRecoveryFocusHandled={onPlanFocusHandled} toast={toast} />
        </div>
      ) : <div id="task-records" role="tabpanel" aria-labelledby="task-tab-records" className="task-center-content">

      <section className="stat-grid task-record-stats" aria-label="任务概况">
        <div className="stat"><span>进行中</span><div><b className={running > 0 ? "accent" : ""}>{running}</b><em>个</em></div></div>
        <div className="stat"><span>已完成</span><div><b>{done}</b><em>个</em></div></div>
        <div className="stat"><span>失败</span><div><b className={failed > 0 ? "warn" : ""}>{failed}</b><em>个</em></div></div>
        <div className="stat"><span>全部任务</span><div><b>{tasks.length}</b><em>条</em></div></div>
      </section>

      <section className="panel task-records-panel">
      <div className="task-toolbar">
        <div className="tabs-pill" role="group" aria-label="任务状态筛选">
          {STATUS_FILTERS.map(([key, label]) => (
            <button key={key} aria-pressed={filter === key} className={filter === key ? "on" : ""} onClick={() => setFilter(key)}>{label}</button>
          ))}
        </div>
        <div className="task-kind-select">
          <Select
            ariaLabel="任务类型筛选"
            value={kind}
            onChange={setKind}
            options={[{ value: "all", label: "全部类型" }, ...Object.entries(KIND_META).map(([value, meta]) => ({ value, label: meta.label }))]}
          />
        </div>
        <label className="task-search">
          <Search size={13} />
          <input type="search" value={query} placeholder="搜索任务或聊天…" onChange={(e) => setQuery(e.target.value)} aria-label="搜索任务或聊天" />
        </label>
        <span className="spacer" />
        <span className="muted task-record-count" aria-live="polite">{visible.length} 条</span>
      </div>

      <div className="task-table-scroll">
        {visible.length === 0 ? (
          <div className="task-empty large">
            <ListTodo size={30} />
            <p>{tasks.length ? "没有符合条件的任务" : "还没有任务记录"}</p>
            <span>{tasks.length ? "试试其他状态、任务类型或关键词。" : "下载、导入、导出、同步计划等任务会在这里留下记录。"}</span>
            {tasks.length > 0 && <button className="btn ghost" onClick={() => { setFilter("all"); setKind("all"); setQuery(""); }}>清除筛选</button>}
          </div>
        ) : (
          <table className="table task-table">
            <colgroup><col className="task-state-track" /><col className="task-kind-track" /><col className="task-title-track" /><col className="task-chat-track" /><col className="task-time-track" /><col className="task-duration-track" /><col className="task-progress-track" /><col className="task-actions-track" /></colgroup>
            <thead>
              <tr>
                <th className="task-col-state">状态</th>
                <th className="task-col-kind">类型</th>
                <th>任务</th>
                <th>聊天</th>
                <th>开始时间</th>
                <th>耗时</th>
                <th>进度</th>
                <th className="task-col-actions">操作</th>
              </tr>
            </thead>
            <tbody>
              {visible.map((t) => {
                const meta = kindMeta(t.kind);
                const Icon = meta.icon;
                return (
                  <tr
                    key={t.id}
                    tabIndex={0}
                    onClick={() => void openTask(t)}
                    onKeyDown={(e) => {
                      if (e.target !== e.currentTarget) return;
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        void openTask(t);
                      }
                    }}
                    onContextMenu={(e) => {
                      const canDelete = t.state !== "running" && t.state !== "retrying";
                      const items: ContextMenuItem[] = [
                        { type: "label", label: taskTitle(t) },
                        {
                          label: "查看任务详情",
                          icon: <Activity size={14} />,
                          onSelect: () => void openTask(t),
                        },
                        {
                          label: "复制任务 ID",
                          icon: <Copy size={14} />,
                          onSelect: () => {
                            navigator.clipboard?.writeText(t.id).then(() => toast("已复制任务 ID")).catch(() => undefined);
                          },
                        },
                        { type: "divider" },
                        {
                          label: "删除任务记录",
                          icon: <Trash2 size={14} />,
                          danger: true,
                          disabled: !canDelete,
                          onSelect: () => removeRecord(t),
                        },
                      ];
                      openContextMenu(e, items);
                    }}
                    data-tip="点击查看任务详情"
                  >
                    <td className="task-col-state">
                      <span className={`task-state ${t.state}`}>
                        {t.state === "running" ? <Loader2 size={12} className="spin" /> : t.state === "retrying" ? <RefreshCw size={12} /> : t.state === "done" ? <CheckCircle2 size={12} /> : t.state === "partial" ? <AlertTriangle size={12} /> : t.state === "paused" ? <Pause size={12} /> : t.state === "stopped" ? <Square size={12} /> : <XCircle size={12} />}
                        {t.state === "retrying" && t.retryCount ? `重试 ${t.retryCount}${t.maxRetries ? `/${t.maxRetries}` : ""}` : statusLabel(t.state)}
                      </span>
                    </td>
                    <td className="task-col-kind">
                      <span className={`kind-chip group-${meta.group}`} data-tip={meta.tip}><Icon size={11} /> {t.kind === "online-update-batch" && t.mode === "archive" ? "批量在线归档" : meta.label}</span>
                    </td>
                    <td className="task-main">
                      <div className="task-title-line">
                        <b data-tip={taskTitle(t)}>
                          <button className="task-title-btn" onClick={(e) => { e.stopPropagation(); void openTask(t); }}>
                            {taskTitle(t)}
                          </button>
                        </b>
                        {t.state === "done" && noNewMedia(t) && <span className="task-note">无新增</span>}
                        {(t.retryCount ?? 0) > 0 && t.state !== "retrying" && (
                          <span className="task-note" data-tip="本次任务内部自动重试次数">
                            重试 {t.retryCount}{t.maxRetries ? `/${t.maxRetries}` : ""}
                          </span>
                        )}
                      </div>
                      {(t.error || t.detail) && <span className={t.error && (t.state === "failed" || t.state === "partial") ? "err" : ""} data-tip={t.error || t.detail}>{t.error || t.detail}</span>}
                    </td>
                    <td className="task-chat" data-tip={t.chat || undefined}>{t.kind === "import-official-batch" || t.kind === "online-update-batch" ? "-" : t.chat || "—"}</td>
                    <td className="muted task-started"><time>{dateTime(t.startedAt)}</time></td>
                    <td className="task-duration"><TaskElapsed state={t.state} elapsedMs={t.elapsedMs} startedAt={t.startedAt} finishedAt={t.finishedAt} /></td>
                    <td>
                      <div className="task-progress">
                        <div className="mini"><i className={t.state} style={{ width: `${preparingTask(t) ? t.preparePercent ?? 0 : t.state === "done" ? 100 : Math.max(t.state === "running" ? 1 : 0, Math.min(100, t.percent))}%` }} /></div>
                        <span>{preparingTask(t) ? "准备中" : t.state === "running" && t.phase === "building" ? "收尾中" : t.state === "done" ? "100%" : `${t.percent}%`}</span>
                      </div>
                    </td>
                    <td className="task-col-actions">
                      <button
                        className="icon-btn danger"
                        data-tip={t.state === "running" || t.state === "retrying" ? "进行中或等待重试的任务不能删除记录" : "删除任务记录（不删除下载文件）"}
                        aria-label={`删除任务记录 ${t.title}`}
                        disabled={t.state === "running" || t.state === "retrying"}
                        onClick={(e) => { e.stopPropagation(); removeRecord(t); }}
                      >
                        <Trash2 size={13} />
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </div>
      </section>

      </div>}

      {modalTask && createPortal(modalFromPlan ? (
        <div className="modal-backdrop" role="presentation" onMouseDown={(event) => {
          if (event.target === event.currentTarget) closeModal();
        }}>
          <div ref={planTaskModalRef} className="modal task-modal task-info-modal plan-task-modal"
            role="dialog" aria-modal="true" aria-labelledby="task-modal-title">
            {modalContents}
          </div>
        </div>
      ) : (
        <dialog ref={modalRef} className="task-modal task-info-modal" aria-modal="true" aria-labelledby="task-modal-title"
          onCancel={(event) => { event.preventDefault(); closeModal(); }}
          onMouseDown={(event) => {
            if (event.target !== event.currentTarget) return;
            const rect = event.currentTarget.getBoundingClientRect();
            if (event.clientX < rect.left || event.clientX > rect.right ||
                event.clientY < rect.top || event.clientY > rect.bottom) closeModal();
          }}>
          {modalContents}
        </dialog>
      ), document.body)}

      <ConfirmDialog
        open={clearConfirm}
        title="删除全部任务记录？"
        message="将删除已完成、部分完成、失败、暂停和已终止的任务记录，保留进行中和等待重试的任务。已下载文件和档案库内容不受影响。"
        confirmLabel="全部删除"
        danger
        onConfirm={clearAll}
        onCancel={() => setClearConfirm(false)}
      />
    </div>
  );
}
