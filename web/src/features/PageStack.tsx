import { Activity, useEffect, useState, type ReactNode } from 'react';
import type { Menu, NavigationRule } from '../../../sdk/typescript/src';
import { tr, type Lang } from '../system/feedback';

function restore(key?: string): string[] {
  if (!key) return [];
  try {
    const value: unknown = JSON.parse(localStorage.getItem(key) || '[]');
    if (Array.isArray(value))
      return value.filter((k): k is string => typeof k === 'string').slice(-10);
  } catch {
    /* 隐私模式可继续使用本次标签。 */
  }
  return [];
}

// 标签只保存菜单标识，不保存查询条件。关闭标签或失去权限时同时释放缓存页面。
export function PageStack({
  current,
  pages,
  rules,
  render,
  tabStore,
  lang,
  navigate,
}: {
  current: Menu;
  pages: Menu[];
  rules: NavigationRule[];
  render: (item: Menu) => ReactNode;
  tabStore?: string;
  lang: Lang;
  navigate: (path: string) => void;
}) {
  const t = tr(lang);
  const [tabs, keep] = useState<string[]>(() => restore(tabStore));
  const [saved, remember] = useState<string[]>([]);
  const visible = (key: string) =>
    pages.some((m) => m.key === key) &&
    !rules.some((r) => r.key === key && r.hidden);
  const keys = tabStore ? [...new Set(tabs.filter(visible))] : [];
  if (tabStore && visible(current.key) && !keys.includes(current.key))
    keys.push(current.key);
  const active = keys.slice(-10);
  if (active.join() !== tabs.join()) keep(active);
  useEffect(() => {
    if (!tabStore) return;
    try {
      localStorage.setItem(tabStore, JSON.stringify(tabs));
    } catch {
      /* 本机存储不可用。 */
    }
  }, [tabs, tabStore]);
  const canKeep = (key: string) =>
    rules.some((v) => v.key === key && v.retain) &&
    pages.some((v) => v.key === key) &&
    (!tabStore || active.includes(key));
  const remaining = saved.filter((k) => canKeep(k) && k !== current.key);
  if (canKeep(current.key)) remaining.push(current.key);
  const next = remaining.slice(-4);
  if (next.join() !== saved.join()) remember(next);
  const close = (key: string) => {
    const rest = active.filter((k) => k !== key);
    if (key === current.key) {
      const dest = pages.find((m) => m.key === rest[rest.length - 1]);
      if (!dest) return;
      navigate(dest.path);
      location.hash = dest.path;
    }
    keep(rest);
  };
  return (
    <>
      {active.length > 1 && (
        <nav
          aria-label={t('打开的页面', 'Open pages')}
          className="kit-page-tabs"
        >
          {active.map((k) => {
            const m = pages.find((v) => v.key === k)!;
            const title = (lang === 'en-US' && m.titleEn) || m.title;
            return (
              <span key={k} data-current={k === current.key || undefined}>
                <a
                  href={'#' + m.path}
                  aria-current={k === current.key ? 'page' : undefined}
                >
                  {title}
                </a>
                <button
                  type="button"
                  aria-label={t('关闭', 'Close ') + title}
                  onClick={() => close(k)}
                >
                  ×
                </button>
              </span>
            );
          })}
        </nav>
      )}
      {[...new Set([...next, current.key])].map((k) => {
        const item = pages.find((v) => v.key === k);
        return item ? (
          <Activity key={k} mode={k === current.key ? 'visible' : 'hidden'}>
            {render(item)}
          </Activity>
        ) : null;
      })}
    </>
  );
}
