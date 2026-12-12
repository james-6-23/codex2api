import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import ChannelLogo from "./ChannelLogo";
import { cn } from "@/lib/utils";
import { useVisibleChannels } from "../visibleChannels";

// 仪表盘/用量页共用的上游渠道过滤（全部/Codex/Grok/Antigravity/Claude/Kiro/OpenCode）。
// 选择持久化到 localStorage，两页共享同一份状态键。
export type UsageChannel = "" | "codex" | "grok" | "antigravity" | "claude" | "kiro" | "opencode";

const USAGE_CHANNEL_KEY = "codex2api:usage:channel";

export function useUsageChannel(): [UsageChannel, (next: UsageChannel) => void] {
  const [channel, setChannel] = useState<UsageChannel>(() => {
    try {
      const raw = window.localStorage.getItem(USAGE_CHANNEL_KEY);
      if (raw === "codex" || raw === "grok" || raw === "antigravity" || raw === "claude" || raw === "kiro" || raw === "opencode") return raw;
    } catch {
      // ignore
    }
    return "";
  });
  useEffect(() => {
    try {
      window.localStorage.setItem(USAGE_CHANNEL_KEY, channel);
    } catch {
      // ignore
    }
  }, [channel]);
  return [channel, setChannel];
}

export default function ChannelFilter({
  value,
  onChange,
  className,
}: {
  value: UsageChannel;
  onChange: (next: UsageChannel) => void;
  className?: string;
}) {
  const { t } = useTranslation();
  const { isChannelVisible } = useVisibleChannels();
  const allOptions: Array<{
    key: UsageChannel;
    label: string;
    logo?: "codex" | "grok" | "antigravity" | "claude" | "kiro" | "opencode";
  }> = [
    { key: "", label: t("usage.channelAll") },
    { key: "codex", label: "Codex", logo: "codex" },
    { key: "grok", label: "Grok", logo: "grok" },
    { key: "antigravity", label: "Antigravity", logo: "antigravity" },
    { key: "claude", label: "Claude", logo: "claude" },
    { key: "kiro", label: "Kiro", logo: "kiro" },
    { key: "opencode", label: "OpenCode", logo: "opencode" },
  ];
  const options = allOptions.filter((o) => !o.logo || isChannelVisible(o.logo));
  const count = options.length;
  // 当前选中的渠道被设置页隐藏后回到「全部」，否则过滤条件停在一个看不见的选项上。
  const hiddenSelection = value !== "" && !options.some((o) => o.key === value);
  useEffect(() => {
    if (hiddenSelection) onChange("");
  }, [hiddenSelection, onChange]);
  // 滑块按选中按钮的实际位置/宽度定位：窄屏下各项保持内容宽度并横向滚动，
  // 不再假设等分列宽（等分 + 不换行会让长标签溢出到相邻项上重叠）。
  const containerRef = useRef<HTMLDivElement>(null);
  const [indicator, setIndicator] = useState<{ left: number; width: number } | null>(null);
  const labelsKey = options.map((o) => o.label).join("|");
  useLayoutEffect(() => {
    const container = containerRef.current;
    if (!container) return;
    const measure = () => {
      const active = container.querySelector<HTMLButtonElement>('button[aria-pressed="true"]');
      if (!active) {
        setIndicator(null);
        return;
      }
      const next = { left: active.offsetLeft, width: active.offsetWidth };
      setIndicator((prev) => (prev && prev.left === next.left && prev.width === next.width ? prev : next));
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(container);
    container.querySelectorAll("button").forEach((button) => observer.observe(button));
    return () => observer.disconnect();
  }, [value, labelsKey]);
  // 选中项被滚出可视区时带回来（首次渲染直接定位，之后平滑滚动），并留出一点邻项露头。
  const scrolledOnce = useRef(false);
  useEffect(() => {
    const container = containerRef.current;
    const active = container?.querySelector<HTMLButtonElement>('button[aria-pressed="true"]');
    if (!container || !active) return;
    const behavior: ScrollBehavior = scrolledOnce.current ? "smooth" : "auto";
    scrolledOnce.current = true;
    const peek = 24;
    const start = active.offsetLeft - peek;
    const end = active.offsetLeft + active.offsetWidth + peek;
    if (start < container.scrollLeft) {
      container.scrollTo({ left: Math.max(0, start), behavior });
    } else if (end > container.scrollLeft + container.clientWidth) {
      container.scrollTo({ left: end - container.clientWidth, behavior });
    }
  }, [value, labelsKey]);
  return (
    <div
      ref={containerRef}
      className={cn(
        "relative grid max-w-full items-center overflow-x-auto overscroll-x-contain rounded-lg border border-border bg-muted/40 p-0.5 [-ms-overflow-style:none] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden",
        className,
      )}
      style={{ gridTemplateColumns: `repeat(${count}, minmax(max-content, 1fr))` }}
    >
      {indicator ? (
        <span
          aria-hidden
          className="pointer-events-none absolute inset-y-0.5 left-0 rounded-md bg-background shadow-sm transition-[transform,width] duration-300 ease-out motion-reduce:transition-none"
          style={{ width: indicator.width, transform: `translateX(${indicator.left}px)` }}
        />
      ) : null}
      {options.map(({ key, label, logo }) => (
        <button
          key={key || "all"}
          type="button"
          onClick={() => onChange(key)}
          aria-pressed={value === key}
          title={label}
          className={cn(
            "relative z-10 inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-md px-2.5 py-1.5 text-sm font-semibold transition-colors duration-200 sm:px-3",
            value === key
              ? "text-foreground"
              : "text-muted-foreground opacity-75 grayscale hover:opacity-100 hover:grayscale-0 hover:text-foreground",
          )}
        >
          {key === "claude" ? <ChannelLogo channel="claude" size={16} /> : logo ? <ChannelLogo channel={logo} size={16} /> : null}
          {label}
        </button>
      ))}
    </div>
  );
}
