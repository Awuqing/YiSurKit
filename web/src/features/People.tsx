import { Select } from 'antd';
import { useEffect, useState } from 'react';
import { tr } from '../system/shared';
import type { FeatureProps } from './shared';

// 不在打开弹窗时拉取全部账号。保留已选项，远程搜索只更新候选列表。
export function People({
  client,
  lang,
  value,
  onChange,
  multiple,
  placeholder,
  id,
  disabled,
  allowDisabled,
  omitOwner,
  exclude,
}: Pick<FeatureProps, 'client' | 'lang'> & {
  value?: string | string[];
  onChange?: (key: string | string[]) => void;
  multiple?: boolean;
  placeholder?: string;
  id?: string;
  disabled?: boolean;
  allowDisabled?: boolean;
  omitOwner?: boolean;
  exclude?: string;
}) {
  const t = tr(lang);
  const [word, search] = useState('');
  const [options, set] = useState<{ value: string; label: string }[]>([]);
  const [loading, pending] = useState(false);
  const keys = JSON.stringify(value ?? []);
  useEffect(() => {
    let active = true;
    const timer = setTimeout(
      async () => {
        pending(true);
        try {
          const { items } = await client.users({
            keyword: word.trim(),
            limit: 60,
          });
          if (active) {
            const selected = new Set(
              Array.isArray(value) ? value : value ? [value] : [],
            );
            const found = items
              .filter(
                (v) =>
                  !v.closedAt &&
                  (allowDisabled || !v.disabled) &&
                  (!omitOwner || !v.owner) &&
                  v.id !== exclude,
              )
              .map((u) => ({
                value: u.id,
                label:
                  u.name +
                  ' · ' +
                  (u.account || u.phone) +
                  (u.disabled ? ' · ' + t('已停用', 'Disabled') : ''),
              }));
            set((previous) => [
              ...previous.filter(
                (p) =>
                  selected.has(p.value) &&
                  !found.some((u) => u.value === p.value),
              ),
              ...found,
            ]);
          }
        } catch {
          if (active) set([]);
        } finally {
          if (active) pending(false);
        }
      },
      word ? 250 : 0,
    );
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [client, keys, word, allowDisabled, omitOwner, exclude, lang]);
  return (
    <Select
      id={id}
      allowClear
      disabled={disabled}
      mode={multiple ? 'multiple' : undefined}
      loading={loading}
      showSearch={{ onSearch: search, filterOption: false }}
      options={options}
      value={value || undefined}
      onChange={onChange}
      placeholder={
        placeholder || t('搜索姓名或账号', 'Search by name or account')
      }
      maxTagCount="responsive"
      className="yk-fit"
    />
  );
}
