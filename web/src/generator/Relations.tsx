import { Button, Checkbox, Flex, Input, Select, Spin, Typography } from 'antd';
import type { Relation, Spec, Table } from '../../../sdk/typescript/src/generated';
import { tr, LoadError, useLoad, type Lang } from '../system/shared';
import type { ToolClient } from './Delta';

type Props = {
  client: ToolClient;
  lang: Lang;
  spec: Spec;
  table?: Table;
  modules: string[];
  busy: boolean;
  change: (relations: Relation[]) => void;
};
function Row({
  client,
  lang,
  spec,
  modules,
  busy,
  row,
  index,
  edit,
  remove,
}: Omit<Props, 'change' | 'table'> & {
  row: Relation;
  index: number;
  edit: (v: Partial<Relation>) => void;
  remove: () => void;
}) {
  const t = tr(lang);
  const local = ['one', 'parent'].includes(row.kind);
  const model = local ? '' : row.kind === 'bridge' ? row.bridge : row.target;
  const request = useLoad(
    async () => (model ? (await client.generatorSource(model)).spec : undefined),
    model ?? '',
    lang,
  );
  const fields = (local ? spec.fields : request.data?.fields) ?? [];
  const options = fields
    .filter((f) => !f.hidden && f.kind === 'integer' && (row.kind !== 'one' || f.unique))
    .map((f) => ({ value: f.name, label: f.label + ' · ' + f.name }));
  const all = modules.filter((m) => m !== spec.name).map((value) => ({ value, label: value }));
  const label = (cn: string, en: string) => t(cn, en) + ' ' + (index + 1);
  const select = (cn: string, en: string) => ({
    className: 'ys-gen-param',
    placeholder: t(cn, en),
    'aria-label': label(cn, en),
    disabled: busy,
  });
  const kinds = [
    { value: 'parent', label: t('子表查主表', 'Parent') },
    { value: 'one', label: t('一对一', 'One to one') },
    { value: 'many', label: t('一对多', 'One to many') },
    { value: 'bridge', label: t('多对多', 'Many to many') },
  ];
  return (
    <div className="ys-gen-detail">
      <Flex gap="small" wrap align="center">
        <Input
          {...select('关联标识', 'Relation key')}
          value={row.key}
          maxLength={40}
          onChange={(e) => edit({ key: e.target.value })}
        />
        <Input
          {...select('关联标题', 'Relation title')}
          value={row.label}
          maxLength={60}
          onChange={(e) => edit({ label: e.target.value })}
        />
        <Select
          {...select('关联类型', 'Type')}
          value={row.kind}
          options={kinds}
          onChange={(kind) => edit({ kind, field: '', bridge: undefined, peer: undefined })}
        />
        <Button disabled={busy} onClick={remove}>
          {t('移除', 'Remove')}
        </Button>
      </Flex>
      <Flex wrap gap="small" align="center">
        <Select
          {...select('目标模块', 'Target')}
          showSearch
          value={row.target || undefined}
          options={all}
          onChange={(target) =>
            edit({ target, field: local ? row.field : '', bridge: undefined, peer: undefined })
          }
        />
        {row.kind === 'bridge' && (
          <Select
            {...select('中间模块', 'Join module')}
            value={row.bridge || undefined}
            showSearch
            options={all.filter((v) => v.value !== row.target)}
            onChange={(bridge) => edit({ bridge, field: '', peer: undefined })}
          />
        )}
        <Select
          {...select(local ? '本表关联列' : '指向本表的列', local ? 'Reference field' : 'Source ID field')}
          value={row.field || undefined}
          options={options.filter((v) => v.value !== row.peer)}
          onChange={(field) => edit({ field })}
        />
        {row.kind === 'bridge' && (
          <Select
            {...select('指向目标的列', 'Target ID field')}
            value={row.peer || undefined}
            options={options.filter((v) => v.value !== row.field)}
            onChange={(peer) => edit({ peer })}
          />
        )}
        <Checkbox
          checked={!!row.editable}
          disabled={busy}
          onChange={(event) => edit({ editable: event.target.checked })}
        >
          {local
            ? t('在表单中选择记录', 'Select a record in forms')
            : row.kind === 'many'
            ? t('在详情中新增明细', 'Add details from a record')
            : t('在详情中添加关联', 'Link records from details')}
        </Checkbox>
        {request.loading && <Spin size="small" />}
      </Flex>
      <LoadError request={request} lang={lang} />
    </div>
  );
}
export function Relations({ client, lang, spec, table, modules, busy, change }: Props) {
  const t = tr(lang);
  const list = spec.relations ?? [];
  const keys = table?.foreignKeys ?? [];
  if (!modules.some((n) => n !== spec.name) && !list.length && !keys.length) return null;
  function add() {
    let n = list.length + 1;
    while (list.some((v) => v.key === 'link' + n)) n++;
    change([...list, { key: 'link' + n, label: '', kind: 'many', target: '', field: '', editable: true }]);
  }
  return (
    <details className="ys-gen-store">
      <summary style={{ cursor: 'pointer' }}>
        {t('关联记录', 'Related records')} · {list.length} / 6
      </summary>
      <div className="ys-gen-detail" style={{ marginTop: 10 }}>
        {keys.map((v) => (
          <span key={v.field + v.table}>
            {t('原表外键', 'Foreign key')} · {v.field} → {v.table}.{v.column}
          </span>
        ))}
        <Typography.Text type="secondary">
          {t(
            '先接入目标模块，使用可见整数列关联。一对一需要唯一列，多对多需要中间表。勾选录入选项后，保存时会核对引用的记录是否可见，包括直接从子表或中间表保存。',
            'Link visible integer fields to installed modules. One-to-one requires a unique field, and many-to-many needs a join table. Enabling entry checks record access when saving, including direct child and join table changes.',
          )}
        </Typography.Text>
        {list.map((row, index) => (
          <Row
            key={index}
            {...{ row, index, client, lang, spec, modules, busy }}
            edit={(patch) => change(list.map((v, i) => (i === index ? { ...v, ...patch } : v)))}
            remove={() => change(list.filter((_, i) => i !== index))}
          />
        ))}
        <div>
          <Button disabled={busy || list.length >= 6 || !modules.some((n) => n !== spec.name)} onClick={add}>
            {t('添加关联', 'Add relation')}
          </Button>
        </div>
      </div>
    </details>
  );
}
