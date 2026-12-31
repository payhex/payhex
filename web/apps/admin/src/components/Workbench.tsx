import React from "react";
import { useSearchParams } from "react-router";
import { X } from "lucide-react";
import { Drawer } from "@payhex/ui";
import { useAdminI18n } from "../lib/i18n";

// Preserve filters on back/refresh. A changed filter starts a fresh selection.
export function useFilter(key: string): [string, (value: string) => void] {
  const [params, setParams] = useSearchParams();
  return [params.get(key) ?? "", (value) => {
    const next = new URLSearchParams(params);
    if (value) next.set(key, value);
    else next.delete(key);
    next.delete("inspect");
    setParams(next, { replace: true });
  }];
}

export function useInspection() {
  const [params, setParams] = useSearchParams();
  const id = params.get("inspect") ?? "";
  function select(value: string) {
    const next = new URLSearchParams(params);
    if (value) next.set("inspect", value);
    else next.delete("inspect");
    setParams(next, { replace: Boolean(id) });
  }
  function row(key: string) {
    return {
      "data-record": key,
      "aria-selected": key === id,
      "aria-keyshortcuts": "ArrowUp ArrowDown Enter Escape",
      tabIndex: 0,
      onClick: (event: React.MouseEvent<HTMLTableRowElement>) => {
        if ((event.target as HTMLElement).closest("button, a, input, select, textarea")) return;
        event.currentTarget.focus({ preventScroll: true });
        select(key);
      },
    };
  }
  return { id, select, row };
}

type Inspection = ReturnType<typeof useInspection>;
const widthQuery = "(min-width: 1060px)";
function subscribe(onChange: () => void) {
  const query = matchMedia(widthQuery);
  query.addEventListener("change", onChange);
  return () => query.removeEventListener("change", onChange);
}
function useSplit() {
  return React.useSyncExternalStore(subscribe, () => matchMedia(widthQuery).matches);
}

export function Workbench({ view, children, kind }: {
  view: Inspection; children: React.ReactNode; kind: string;
}) {
  const host = React.useRef<HTMLDivElement>(null);
  const prior = React.useRef("");
  const split = useSplit();
  const [width, setWidth] = React.useState(408);
  const { locale } = useAdminI18n();
  const resize = (value: number) => setWidth(Math.min(560, Math.max(340, Math.round(value))));
  function rows() {
    return Array.from(host.current?.querySelectorAll<HTMLTableRowElement>("tr[data-record]") ?? []);
  }
  React.useLayoutEffect(() => {
    if (prior.current && !view.id) {
      const row = rows().find(r => r.dataset.record === prior.current);
      row?.focus({preventScroll:true});
      row?.scrollIntoView({block:"nearest"});
    }
    prior.current = view.id;
  }, [view.id]);
  function onKeyDown(e: React.KeyboardEvent<HTMLDivElement>) {
    const target = e.target as HTMLElement;
    if (e.defaultPrevented || !host.current?.contains(target) || e.metaKey || e.ctrlKey || e.altKey ||
        target.closest("input, textarea, select, [contenteditable=true], [role=dialog], [role=separator]")) return;
    if (e.key === "Escape" && view.id) {
      e.preventDefault();
      view.select("");
      return;
    }
    if (!target.matches("tr[data-record]")) return;
    const records = rows();
    const i = records.findIndex(r => r === target);
    if (!["ArrowUp","ArrowDown","Enter"," "].includes(e.key) || i < 0) return;
    e.preventDefault();
    const next = records[i + (e.key === "ArrowDown" ? 1 : e.key === "ArrowUp" ? -1 : 0)];
    if (!next) return;
    next.focus({preventScroll:true});
    next.scrollIntoView({block:"nearest"});
    view.select(next.dataset.record!);
  }
  const [list, ...panels] = React.Children.toArray(children);
  return <div className="workbench" ref={host} onKeyDown={onKeyDown}
    style={{"--panel-width": width + "px"} as React.CSSProperties}>
    <div className="work-list" data-kind={kind}>{list}</div>
    {split && view.id && <div role="separator" aria-orientation="vertical"
      aria-label={locale === "en" ? "Detail width" : "详情宽度"} tabIndex={0}
      aria-valuenow={width} aria-valuemin={340} aria-valuemax={560} className="work-splitter"
      onPointerDown={e => e.currentTarget.setPointerCapture(e.pointerId)}
      onPointerMove={e => {
        if (e.currentTarget.hasPointerCapture(e.pointerId) && host.current)
          resize(host.current.getBoundingClientRect().right - e.clientX);
      }}
      onDoubleClick={() => resize(408)}
      onKeyDown={e => {
        if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
        e.preventDefault();
        resize(width + (e.key === "ArrowLeft" ? 20 : -20));
      }}/>}
    {panels}
  </div>;
}

export function Inspector(props: React.ComponentProps<typeof Drawer>) {
  const split = useSplit();
  const { t } = useAdminI18n();
  const { open, onOpenChange, title, subtitle, footer, children } = props;
  const panel = React.useRef<HTMLElement>(null);
  React.useLayoutEffect(() => {
    if (!open || !split || !panel.current) return;
    const top = panel.current.getBoundingClientRect().top;
    if (top > window.innerHeight * .45) window.scrollBy({ top: top - 28 });
  }, [open, split]);
  if (!split) return <Drawer {...props} width="w-full sm:w-[min(94vw,480px)]" />;
  if (!open) return null;
  return <aside ref={panel} className="work-panel" aria-label={title}>
    <header>
      <div className="min-w-0">
        <h2>{title}</h2>
        <div className="work-meta">{subtitle}</div>
      </div>
      <button type="button" aria-label={t.close} onClick={() => onOpenChange(false)}><X size={17}/></button>
    </header>
    <div key={String(React.isValidElement<{children?: React.ReactNode}>(subtitle) ? subtitle.props.children : title)}
      className="work-content">{children}</div>
    {footer && <footer>{footer}</footer>}
  </aside>;
}
