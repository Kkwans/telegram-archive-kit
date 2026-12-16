import { ChevronDown, Globe } from "lucide-react";
import type { PageCtx } from "./pages";
import { call } from "./rpc";
import "./OfflineViewerButton.css";

export const webThemes = {
  classic: { name: "经典版", file: "index.html", description: "Prism Archive 原版布局" },
  reader: { name: "映序", file: "reader.html", description: "完整时间线、媒体索引与跨聊天收藏" },
  gallery: { name: "拾光", file: "gallery.html", description: "专注照片与视频，按说明搜索、收藏和放映" },
};

export function OfflineViewerButton({ ctx, slug = ctx.selected, variant = "ghost" }: {
  ctx: PageCtx; slug?: string; variant?: "ghost" | "primary" | "sm primary";
}) {
  const open = (theme: string) => {
    void call("openLibrary", { slug: theme === "classic" ? slug || "" : "", theme })
      .catch((err: Error) => ctx.toast(err.message, true));
  };
  return <div className="offline-viewer">
    <button type="button" className={"btn " + variant} disabled={!ctx.boot?.libraryRoot}
      onClick={() => open("classic")} data-tip="用经典版打开本地档案库">
      <Globe size={14}/>打开档案库网页
    </button>
    <label className={"btn " + variant} data-tip="选择本地网页样式，无需启动部署">
      <ChevronDown size={14}/>
      <select aria-label="选择本地网页样式" disabled={!ctx.boot?.libraryRoot} value="" onChange={e => open(e.target.value)}>
        <option value="" disabled>打开本地网页</option>
        {Object.entries(webThemes).map(([key, entry]) => <option key={key} value={key}>
          {entry.name} · {entry.description}
        </option>)}
      </select>
    </label>
  </div>;
}
