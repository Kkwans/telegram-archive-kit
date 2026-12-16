import { createContext, useContext } from "react";
import { MessagesSquare } from "lucide-react";

export const TaskChatContext = createContext<((slug: string, id?: string) => void) | null>(null);

export function TaskChatButton({ slug, chatId, name, compact, beforeOpen }: {
  slug?: string;
  chatId?: string;
  name?: string;
  compact?: boolean;
  beforeOpen?: () => void;
}) {
  const open = useContext(TaskChatContext);
  if (!slug || !open) return null;
  const label = name ? `查看「${name}」的聊天详情` : "查看聊天详情";
  return (
    <button type="button" className={compact ? "icon-btn task-chat-link" : "btn ghost"}
      aria-label={label} data-tip={label} onClick={(event) => {
        event.stopPropagation();
        beforeOpen?.();
        open(slug, chatId);
      }}>
      <MessagesSquare size={compact ? 14 : 13} aria-hidden="true" />
      {!compact && "聊天详情"}
    </button>
  );
}
