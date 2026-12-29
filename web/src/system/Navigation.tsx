import { useId, useState, type ReactNode, type KeyboardEvent } from 'react';
import RightOutlined from '@ant-design/icons/RightOutlined';
import FolderOutlined from '@ant-design/icons/FolderOutlined';
import type { Menu } from '../../../sdk/typescript/src';
import type { Lang } from './shared';
import './navigation.css';

export type Branch = { menu: Menu; children: Branch[] };

// 接口已经按权限和排序返回菜单。宿主拆分工作区后再次移除空目录。
// 孤立节点和循环引用不会被提升到顶层。
export function menuTree(
  items: readonly Menu[],
  accept: (item: Menu) => boolean = () => true,
) {
  const groups = new Map<string, Menu[]>();
  const keys = new Set<string>();
  for (const item of items) {
    if (!item.key || !item.enabled || keys.has(item.key)) continue;
    keys.add(item.key);
    const entries = groups.get(item.parent) ?? [];
    entries.push(item);
    groups.set(item.parent, entries);
  }
  const build = (parent: string, level: number): Branch[] => {
    if (level > 16) return [];
    const result: Branch[] = [];
    for (const menu of groups.get(parent) ?? []) {
      if (menu.component) {
        if (menu.path && accept(menu)) result.push({ menu, children: [] });
      } else {
        const children = build(menu.key, level + 1);
        if (children.length) result.push({ menu, children });
      }
    }
    return result;
  };
  return build('', 1);
}

function trail(items: Branch[], key: string): string[] | undefined {
  for (const item of items) {
    if (item.menu.key === key) return [];
    if (item.children.length) {
      const nested = trail(item.children, key);
      if (nested) return [item.menu.key, ...nested];
    }
  }
  return undefined;
}
export function firstPage(tree: Branch[]): Menu | undefined {
  const item = tree[0];
  if (!item) return undefined;
  return item.children.length ? firstPage(item.children) : item.menu;
}

type Anchor = {
  children: ReactNode;
  className: string;
  'aria-current'?: 'page';
  'aria-label': string;
  onClick(): void;
};
type Props = {
  tree: Branch[];
  label: string;
  lang: Lang;
  current?: string;
  icon?: (item: Menu) => ReactNode;
  link?: (item: Menu, props: Anchor) => ReactNode;
  onSelect?: () => void;
};

// 导航采用原生链接和可展开按钮，保留 Tab 和浏览器的新标签页行为。
export function Navigation({
  tree,
  label,
  lang,
  current = '',
  onSelect,
  icon,
  link,
}: Props) {
  const id = useId();
  const branch =
    trail(tree, current) ??
    (tree.length === 1 && tree[0].children.length ? [tree[0].menu.key] : []);
  const stateKey = JSON.stringify([current, ...branch]);
  const [edited, setEdited] = useState<{ key: string; path: string[] }>();
  const expanded = edited?.key === stateKey ? edited.path : branch;
  const open = (path: string[]) => setEdited({ key: stateKey, path });
  function keyboard(e: KeyboardEvent<HTMLElement>) {
    if (
      e.altKey ||
      e.ctrlKey ||
      e.metaKey ||
      e.shiftKey ||
      !(e.target instanceof HTMLElement)
    )
      return;
    const item = e.target.closest<HTMLElement>('.yk-nav-row');
    if (!item) return;
    const elements = Array.from(
      e.currentTarget.querySelectorAll<HTMLElement>('.yk-nav-row'),
    ).filter((v) => !v.closest('[hidden]'));
    const index = elements.indexOf(item);
    switch (e.key) {
      case 'Home':
        elements[0]?.focus();
        break;
      case 'End':
        elements.at(-1)?.focus();
        break;
      case 'ArrowDown':
        elements[index + 1]?.focus();
        break;
      case 'ArrowUp':
        elements[index - 1]?.focus();
        break;
      case 'ArrowRight':
        if (item.getAttribute('aria-expanded') === 'false') item.click();
        else if (item.hasAttribute('aria-expanded'))
          elements[index + 1]?.focus();
        else return;
        break;
      case 'ArrowLeft':
        if (item.getAttribute('aria-expanded') === 'true') item.click();
        else
          (
            item.closest('ul')?.previousElementSibling as HTMLElement | null
          )?.focus();
        break;
      default:
        return;
    }
    e.preventDefault();
  }
  function rows(entries: Branch[], parents: string[]): ReactNode {
    const level = parents.length;
    return entries.map(({ menu, children }) => {
      const name = (lang === 'en-US' && menu.titleEn) || menu.title;
      const active = menu.key === current;
      const shown = expanded[level] === menu.key;
      const nested = id + '-' + menu.key;
      const row = (
        <>
          {level === 0 && (
            <span className="yk-nav-icon" aria-hidden="true">
              {icon?.(menu) ?? <FolderOutlined />}
            </span>
          )}
          <span className="yk-nav-name">{name}</span>
        </>
      );
      const anchor: Anchor = {
        className: 'yk-nav-row',
        'aria-label': name,
        'aria-current': active ? 'page' : undefined,
        children: row,
        onClick: () => {
          setEdited(undefined);
          onSelect?.();
        },
      };
      const chain = [...parents, menu.key];
      return (
        <li
          key={menu.key}
          style={
            {
              '--yk-indent':
                level === 0
                  ? '12px'
                  : Math.min(40 + (level - 1) * 16, 104) + 'px',
            } as React.CSSProperties
          }
        >
          {children.length ? (
            <>
              <button
                type="button"
                className="yk-nav-row"
                aria-label={name}
                aria-expanded={shown}
                aria-controls={nested}
                data-active={branch.includes(menu.key) || undefined}
                onClick={() => open(shown ? parents : chain)}
              >
                {row}
                <RightOutlined className="yk-nav-arrow" aria-hidden="true" />
              </button>
              <ul id={nested} hidden={!shown}>
                {rows(children, chain)}
              </ul>
            </>
          ) : link ? (
            link(menu, anchor)
          ) : (
            <a href={'#' + menu.path} {...anchor} />
          )}
        </li>
      );
    });
  }
  return (
    <nav className="yk-nav" aria-label={label} onKeyDown={keyboard}>
      <ul>{rows(tree, [])}</ul>
    </nav>
  );
}
