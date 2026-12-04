import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowUp } from "lucide-react";

export type DocsTOCItem = {
  id: string;
  label: string;
  /** Render as a non-link subgroup divider (e.g. API categories). */
  isGroup?: boolean;
  children?: { id: string; label: string; method?: string }[];
};

export default function DocsTOC({
  items,
  title,
  activeId,
  backToTopLabel,
  searchHintLabel,
  compact = false,
  onNavigate,
}: {
  items: DocsTOCItem[];
  title: string;
  activeId: string;
  backToTopLabel?: string;
  searchHintLabel?: string;
  compact?: boolean;
  onNavigate?: () => void;
}) {
  const navRef = useRef<HTMLElement>(null);
  const [observedId, setObservedId] = useState(activeId);

  const trackedIds = useMemo(() => {
    const ids: string[] = [];
    for (const item of items) {
      if (!item.isGroup) ids.push(item.id);
      if (item.children) {
        for (const child of item.children) ids.push(child.id);
      }
    }
    return ids;
  }, [items]);

  useEffect(() => {
    setObservedId(activeId);
  }, [activeId]);

  useEffect(() => {
    if (compact || typeof window === "undefined" || trackedIds.length === 0) {
      return;
    }

    const supportsScrollTargetGroup =
      typeof CSS !== "undefined" &&
      typeof CSS.supports === "function" &&
      CSS.supports("scroll-target-group", "auto");

    if (supportsScrollTargetGroup) {
      const syncFromNativeTarget = () => {
        const currentLink = navRef.current?.querySelector<HTMLAnchorElement>(
          "a:target-current",
        );
        const nextId = currentLink?.getAttribute("href")?.replace(/^#/, "");
        if (nextId) {
          setObservedId(nextId);
        }
      };
      const frame = requestAnimationFrame(syncFromNativeTarget);
      let rafId = 0;
      const onScroll = () => {
        if (rafId) return;
        rafId = requestAnimationFrame(() => {
          rafId = 0;
          syncFromNativeTarget();
        });
      };
      document.addEventListener("scrollend", syncFromNativeTarget);
      window.addEventListener("scroll", onScroll, { passive: true });
      return () => {
        cancelAnimationFrame(frame);
        if (rafId) cancelAnimationFrame(rafId);
        document.removeEventListener("scrollend", syncFromNativeTarget);
        window.removeEventListener("scroll", onScroll);
      };
    }

    const elements = trackedIds
      .map((id) => document.getElementById(id))
      .filter((el): el is HTMLElement => Boolean(el));
    if (elements.length === 0) return;

    const visibleMap = new Map<string, IntersectionObserverEntry>();
    const observer = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          visibleMap.set(entry.target.id, entry);
        }
        const visible = elements.filter(
          (el) => visibleMap.get(el.id)?.isIntersecting,
        );
        if (visible.length > 0) {
          setObservedId(visible[0].id);
        }
      },
      {
        rootMargin: "-96px 0px -58% 0px",
        threshold: 0,
      },
    );

    elements.forEach((el) => observer.observe(el));
    return () => observer.disconnect();
  }, [compact, trackedIds]);

  const currentId = observedId || activeId;

  const content = (
    <nav ref={navRef} className="docs-toc" aria-label={title}>
      {!compact && (
        <div className="docs-toc-header">
          <div className="docs-toc-title">{title}</div>
        </div>
      )}
      <div className={compact ? "space-y-1 py-1" : "docs-toc-scroll"}>
        {items.map((item) => (
          <div key={item.id} className="docs-toc-group">
            {item.isGroup ? (
              <div className="docs-toc-group-label">{item.label}</div>
            ) : (
              <a
                href={`#${item.id}`}
                onClick={onNavigate}
                aria-current={currentId === item.id ? "location" : undefined}
                className="docs-toc-parent"
              >
                <span className="docs-toc-label">{item.label}</span>
              </a>
            )}
            {item.children?.map((child) => (
              <a
                key={child.id}
                href={`#${child.id}`}
                onClick={onNavigate}
                aria-current={currentId === child.id ? "location" : undefined}
                className="docs-toc-child"
              >
                {child.method && (
                  <span
                    className="docs-toc-method"
                    data-method={child.method.toUpperCase()}
                  >
                    {child.method}
                  </span>
                )}
                <span className="docs-toc-label">{child.label}</span>
              </a>
            ))}
          </div>
        ))}
      </div>
      {!compact && (backToTopLabel || searchHintLabel) && (
        <div className="docs-toc-footer">
          {backToTopLabel ? (
            <button
              type="button"
              className="docs-toc-top"
              onClick={() => window.scrollTo({ top: 0, behavior: "smooth" })}
            >
              <ArrowUp className="size-3.5" />
              <span>{backToTopLabel}</span>
            </button>
          ) : (
            <span />
          )}
          {searchHintLabel && (
            <span className="inline-flex items-center gap-1">
              <kbd className="docs-search-kbd">/</kbd>
              <span>{searchHintLabel}</span>
            </span>
          )}
        </div>
      )}
    </nav>
  );

  if (compact) return content;
  return <div className="docs-sidebar-card">{content}</div>;
}
