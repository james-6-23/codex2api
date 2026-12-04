import { useEffect, useRef, useState } from "react";
import {
  Search,
  X,
  ArrowUpRight,
  BookOpen,
  ChevronRight,
  Link as LinkIcon,
  Check,
} from "lucide-react";
import { CodeBlock, MethodBadge } from "./EndpointDoc";
import { searchDocEntries, type DocEntry } from "./docsNavigation";
import type { GuideSpec } from "./docsGuides";
import type { DocsLocale } from "./quickStartTools";

const HTTP_STATUS_CELL_RE = /^([2345]\d\d)(?:\s*·\s*(.+))?$/;
const CODE_CELL_RE =
  /^(?:https?:\/\/|Authorization:|X-Admin-Key:|\/v\d\/|\/health|\/api\/)/;

function statusGroup(code: number): "2xx" | "3xx" | "4xx" | "5xx" {
  if (code < 300) return "2xx";
  if (code < 400) return "3xx";
  if (code < 500) return "4xx";
  return "5xx";
}

function renderTableCell(cell: string, colIndex: number) {
  if (colIndex === 0) {
    const match = HTTP_STATUS_CELL_RE.exec(cell.trim());
    if (match) {
      const code = Number(match[1]);
      const slug = match[2]?.trim();
      return (
        <span className="docs-status-cell">
          <span className="docs-status-code" data-group={statusGroup(code)}>
            {match[1]}
          </span>
          {slug ? <span className="docs-status-slug">{slug}</span> : null}
        </span>
      );
    }
  }
  if (colIndex === 1 && CODE_CELL_RE.test(cell.trim())) {
    return (
      <code className="text-[12.5px] font-medium text-foreground break-all">
        {cell}
      </code>
    );
  }
  return cell;
}

export function DocsSearch({
  entries,
  locale,
  sectionLabels,
}: {
  entries: DocEntry[];
  locale: DocsLocale;
  sectionLabels?: Record<string, string>;
}) {
  const [query, setQuery] = useState("");
  const [focused, setFocused] = useState(false);
  const [highlightedIndex, setHighlightedIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const zh = locale === "zh";
  const results = searchDocEntries(query, entries);
  const open = focused && Boolean(query.trim());

  useEffect(() => {
    setHighlightedIndex(0);
  }, [query]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (
        event.key !== "/" ||
        event.metaKey ||
        event.ctrlKey ||
        event.altKey ||
        event.defaultPrevented
      ) {
        return;
      }
      const target = event.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.isContentEditable)
      ) {
        return;
      }
      event.preventDefault();
      inputRef.current?.focus();
      inputRef.current?.select();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  const navigateTo = (id: string) => {
    window.location.hash = `#${id}`;
    setQuery("");
    setFocused(false);
    inputRef.current?.blur();
  };

  const quickHints = ["/v1/responses", "429", "claude", "/v1/images"];

  return (
    <div
      className="docs-search"
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node)) {
          setFocused(false);
        }
      }}
    >
      <Search className="size-3.5 shrink-0 text-muted-foreground" />
      <input
        ref={inputRef}
        type="search"
        role="combobox"
        aria-expanded={open}
        aria-autocomplete="list"
        aria-label={zh ? "搜索文档" : "Search documentation"}
        placeholder={
          zh
            ? "搜索接口、参数或错误码…"
            : "Search endpoints, parameters or errors…"
        }
        value={query}
        onFocus={() => setFocused(true)}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            setQuery("");
            setFocused(false);
            inputRef.current?.blur();
            return;
          }
          if (e.key === "ArrowDown" && results.length > 0) {
            e.preventDefault();
            setHighlightedIndex((i) => (i + 1) % results.length);
            return;
          }
          if (e.key === "ArrowUp" && results.length > 0) {
            e.preventDefault();
            setHighlightedIndex(
              (i) => (i - 1 + results.length) % results.length,
            );
            return;
          }
          if (e.key === "Enter" && results.length > 0) {
            const target = results[highlightedIndex] ?? results[0];
            if (target) {
              e.preventDefault();
              navigateTo(target.id);
            }
          }
        }}
      />
      {query ? (
        <button
          type="button"
          className="docs-search-clear"
          aria-label={zh ? "清除搜索" : "Clear search"}
          onClick={() => {
            setQuery("");
            inputRef.current?.focus();
          }}
        >
          <X className="size-3.5" />
        </button>
      ) : !focused ? (
        <kbd className="docs-search-kbd" aria-hidden="true">
          /
        </kbd>
      ) : null}
      {open && (
        <div className="docs-search-results" role="listbox">
          <div className="docs-search-count" role="status">
            <span>
              {zh
                ? `找到 ${results.length} 项${results.length === 20 ? "（最多显示 20 项）" : ""}`
                : `${results.length} results${results.length === 20 ? " (showing up to 20)" : ""}`}
            </span>
            {results.length > 0 && (
              <span className="inline-flex items-center gap-1 text-[11px] font-mono text-muted-foreground">
                <kbd className="docs-search-kbd">↑↓</kbd>
                <kbd className="docs-search-kbd">↵</kbd>
              </span>
            )}
          </div>
          {results.length ? (
            results.map((entry, idx) => (
              <a
                key={entry.id}
                href={`#${entry.id}`}
                role="option"
                aria-selected={idx === highlightedIndex}
                data-highlighted={idx === highlightedIndex ? "true" : undefined}
                onMouseEnter={() => setHighlightedIndex(idx)}
                onClick={() => {
                  setQuery("");
                  setFocused(false);
                }}
              >
                <span className="docs-search-item-body">
                  <span className="docs-search-item-head">
                    {entry.method && <MethodBadge method={entry.method} sm />}
                    <strong>{entry.title}</strong>
                    {sectionLabels?.[entry.section] && (
                      <span className="docs-search-section-tag">
                        {sectionLabels[entry.section]}
                      </span>
                    )}
                  </span>
                  <small>{entry.summary}</small>
                </span>
                <ArrowUpRight className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
              </a>
            ))
          ) : (
            <div className="docs-search-empty">
              <p>
                {zh
                  ? "未找到匹配条目，试试以下关键词："
                  : "No matching entries. Try one of these:"}
              </p>
              <div className="docs-search-hints">
                {quickHints.map((hint) => (
                  <button
                    key={hint}
                    type="button"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => setQuery(hint)}
                  >
                    {hint}
                  </button>
                ))}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
}

export function GuideArticle({
  guide,
  locale,
  activeId,
  defaultExpanded = false,
  expandSignal,
}: {
  guide: GuideSpec;
  locale: DocsLocale;
  activeId: string;
  defaultExpanded?: boolean;
  expandSignal?: { expanded: boolean; version: number };
}) {
  const isTarget = activeId === guide.id;
  const [expanded, setExpanded] = useState(defaultExpanded || isTarget);
  const [copiedLink, setCopiedLink] = useState(false);

  useEffect(() => {
    if (isTarget) setExpanded(true);
  }, [isTarget]);

  useEffect(() => {
    if (expandSignal && expandSignal.version > 0) {
      setExpanded(expandSignal.expanded);
    }
  }, [expandSignal]);

  const handleCopyAnchor = async () => {
    const url = `${window.location.origin}${window.location.pathname}#${guide.id}`;
    try {
      await navigator.clipboard.writeText(url);
    } catch {
      // Ignore clipboard permission errors; anchor navigation still runs.
    }
    setCopiedLink(true);
    window.setTimeout(() => setCopiedLink(false), 1500);
  };

  return (
    <article
      id={guide.id}
      tabIndex={-1}
      className="docs-guide"
      data-expanded={expanded ? "true" : "false"}
      data-active={isTarget ? "true" : undefined}
    >
      <div className="docs-guide-heading">
        <h3 className="min-w-0 flex-1">
          <button
            type="button"
            className="docs-guide-trigger w-full"
            aria-expanded={expanded}
            aria-controls={`${guide.id}-body`}
            onClick={() => setExpanded((current) => !current)}
          >
            <span className="docs-chevron-well mt-0.5" aria-hidden="true">
              <ChevronRight className="docs-chevron-icon size-3.5" />
            </span>
            <span className="docs-guide-heading-text">
              <span className="docs-guide-title block">{guide.title}</span>
              <span className="docs-guide-summary block">{guide.summary}</span>
            </span>
          </button>
        </h3>
        <a
          href={`#${guide.id}`}
          onClick={() => void handleCopyAnchor()}
          aria-label={`${locale === "zh" ? "复制章节链接" : "Copy section link"}: ${guide.title}`}
          title={
            copiedLink
              ? locale === "zh"
                ? "已复制链接"
                : "Link copied"
              : locale === "zh"
                ? "章节链接"
                : "Section link"
          }
          className="docs-anchor-btn"
        >
          {copiedLink ? (
            <Check className="size-3.5 text-emerald-500" />
          ) : (
            <LinkIcon className="size-3.5" />
          )}
        </a>
      </div>
      {expanded && (
        <div id={`${guide.id}-body`} className="docs-guide-body">
          {guide.paragraphs?.map((paragraph, i) => (
            <p key={i}>{paragraph}</p>
          ))}
          {guide.table && (
            <div
              className="docs-table-wrap"
              tabIndex={0}
              role="region"
              aria-label={guide.title}
            >
              <table>
                <thead>
                  <tr>
                    {guide.table.headers.map((h) => (
                      <th key={h} scope="col">
                        {h}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {guide.table.rows.map((row, i) => (
                    <tr key={i}>
                      {row.map((cell, j) => (
                        <td key={j}>{renderTableCell(cell, j)}</td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {guide.examples?.map((example) => (
            <CodeBlock key={example.label} {...example} />
          ))}
          {!!guide.links?.length && (
            <div className="docs-guide-links">
              {guide.links.map((link) => (
                <a
                  key={link.href}
                  href={link.href}
                  {...(link.href.startsWith("https:")
                    ? { target: "_blank", rel: "noreferrer" }
                    : {})}
                >
                  <BookOpen className="size-3.5 text-primary" />
                  <span>{link.label}</span>
                  <ArrowUpRight className="size-3.5 text-muted-foreground" />
                </a>
              ))}
            </div>
          )}
        </div>
      )}
    </article>
  );
}
