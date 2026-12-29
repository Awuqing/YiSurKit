import {
  Button,
  Checkbox,
  Flex,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Table,
  Typography,
} from 'antd';
import { useState } from 'react';
import type { ExchangeColumn, ExchangeLayout, ExchangePlan } from '../../../../sdk/typescript/src';
import { tr, useAction } from '../../system/shared';
import { fieldLabel, formats, labels, resources } from './files';
import type { DialogProps } from './ImportForm';

export function ExportForm({
  client,
  lang,
  catalog,
  close,
  done,
  refresh,
}: DialogProps & { refresh: () => void }) {
  const t = tr(lang);
  const name = labels(lang);
  const action = useAction(lang);
  const defaults = (resource: string): ExchangePlan => ({
    resource,
    format: 'xlsx',
    columns: (resource === 'users' ? catalog.users : catalog.units)
      .filter((f) => f.key !== 'email' && f.key !== 'account')
      .map((f) => ({ key: f.key, header: fieldLabel(f, lang) })),
  });
  const [plan, setPlan] = useState<ExchangePlan>(() => defaults('users'));
  const [layout, select] = useState<ExchangeLayout>();
  const [title, change] = useState('');
  const [hours, lifetime] = useState(24);
  const [preview, show] = useState('');
  const fields = plan.resource === 'users' ? catalog.users : catalog.units;
  const selected = new Set(plan.columns.map((c) => c.key));
  const rows = [
    ...plan.columns,
    ...fields
      .filter((f) => !selected.has(f.key))
      .map((f) => ({ key: f.key, header: fieldLabel(f, lang) })),
  ];
  const update = (v: Partial<ExchangePlan>) => {
    show('');
    setPlan({ ...plan, ...v });
  };
  const replace = (i: number, c: ExchangeColumn) =>
    update({ columns: plan.columns.map((v, j) => (j === i ? c : v)) });
  const move = (i: number, step: number) => {
    const columns = plan.columns.slice();
    [columns[i], columns[i + step]] = [columns[i + step], columns[i]];
    update({ columns });
  };
  const invalid =
    plan.columns.length === 0 ||
    plan.columns.some((c) => !c.header.trim()) ||
    new Set(plan.columns.map((c) => c.header)).size !== plan.columns.length;
  const open = (v?: ExchangeLayout) => {
    show('');
    select(v);
    change(v?.name ?? '');
    setPlan(v?.plan ?? defaults(plan.resource));
  };
  const save = () =>
    void action.run(async () => {
      const key = layout?.key ?? 'layout_' + crypto.randomUUID().replaceAll('-', '');
      const result = await client.saveExchangeLayout(key, {
        key,
        name: title.trim(),
        plan,
        revision: layout?.revision ?? 0,
      });
      select(result);
      refresh();
    }, t('已保存模板', 'Saved template'));
  const remove = () =>
    void action.run(async () => {
      if (!layout) return;
      await client.deleteExchangeLayout(layout.key, { revision: layout.revision });
      open();
      refresh();
    });
  const submit = () =>
    void action.run(async () => {
      await client.exchangeCreate({ kind: 'export', plan, hours });
      done();
    }, t('导出任务已提交', 'Export submitted'));
  return (
    <Modal
      open
      title={t('新建导出', 'Create export')}
      width={870}
      onCancel={close}
      mask={{ closable: false }}
      footer={
        <Flex gap="small" justify="end" wrap>
          <Button onClick={close} disabled={action.busy}>
            {t('取消', 'Cancel')}
          </Button>
          <Button
            onClick={() => void action.run(async () => show((await client.exchangePreview(plan)).sql))}
            disabled={invalid || action.busy}
          >
            {t('预览查询', 'Preview query')}
          </Button>
          <Button type="primary" loading={action.busy} disabled={invalid} onClick={submit}>
            {t('提交导出', 'Export')}
          </Button>
        </Flex>
      }
    >
      <div className="yk-exchange">
        <Flex gap="small" wrap>
          <Select
            style={{ width: 170 }}
            allowClear
            placeholder={t('选择导出模板', 'Choose template')}
            options={catalog.layouts.map((v) => ({ value: v.key, label: v.name }))}
            value={layout?.key}
            onChange={(k) => open(catalog.layouts.find((v) => v.key === k))}
          />
          <Input
            className="ex-filter"
            placeholder={t('模板名称', 'Template name')}
            value={title}
            onChange={(e) => change(e.target.value)}
            maxLength={80}
          />
          <Button disabled={!title.trim() || invalid || action.busy} onClick={save}>
            {layout ? t('更新模板', 'Update template') : t('保存模板', 'Save template')}
          </Button>
          {layout && (
            <Popconfirm title={t('移除当前模板？', 'Remove template?')} onConfirm={remove}>
              <Button danger>{t('移除模板', 'Remove template')}</Button>
            </Popconfirm>
          )}
        </Flex>
        <Flex gap="small" wrap>
          <Select
            aria-label={t('导出对象', 'Dataset')}
            options={resources(lang)}
            value={plan.resource}
            onChange={(r) => {
              select(undefined);
              change('');
              setPlan(defaults(r));
              show('');
            }}
            style={{ width: 145 }}
          />
          <Select
            options={formats}
            value={plan.format}
            style={{ width: 145 }}
            aria-label={t('导出格式', 'Format')}
            onChange={(format) => update({ format })}
          />
          <Input
            className="ex-filter"
            allowClear
            placeholder={t('名称或编号', 'Name or ID')}
            maxLength={80}
            value={plan.keyword ?? ''}
            onChange={(e) => update({ keyword: e.target.value })}
          />
          <Input
            className="ex-filter"
            allowClear
            placeholder={
              plan.resource === 'users'
                ? t('部门编号', 'Department')
                : t('上级部门编号', 'Parent department')
            }
            value={plan.unit ?? ''}
            onChange={(e) => update({ unit: e.target.value })}
          />
          <Select
            allowClear
            style={{ width: 124 }}
            placeholder={t('启用状态', 'Status')}
            value={plan.status}
            onChange={(status) => update({ status })}
            options={[
              { value: 'enabled', label: t('已启用', 'Enabled') },
              { value: 'disabled', label: t('已停用', 'Disabled') },
            ]}
          />
        </Flex>
        <Flex wrap gap="small" align="center">
          <Select
            allowClear
            style={{ width: 160 }}
            placeholder={t('排序字段', 'Sort by')}
            options={fields.map((f) => ({ value: f.key, label: fieldLabel(f, lang) }))}
            value={plan.sort}
            onChange={(sort) => update({ sort })}
          />
          <Checkbox checked={!!plan.desc} onChange={(e) => update({ desc: e.target.checked })}>
            {t('降序', 'Descending')}
          </Checkbox>
          {t('结果有效期（小时）', 'Result lifetime (hours)')}
          <InputNumber
            min={1}
            max={168}
            precision={0}
            value={hours}
            onChange={(n) => lifetime(n ?? 24)}
          />
        </Flex>
        <Typography.Text type="secondary">
          {t(
            '只导出授权范围内的字段。手机号始终脱敏，勾选列后可调整列名、顺序和转换方式。',
            'Select permitted columns, then edit captions, order or formatting. Phone numbers remain masked.',
          )}
        </Typography.Text>
        <Table<ExchangeColumn>
          size="small"
          rowKey="key"
          pagination={false}
          dataSource={rows}
          scroll={{ x: 590, y: 310 }}
          rowSelection={{
            selectedRowKeys: [...selected],
            onChange: (keys) => update({ columns: rows.filter((r) => keys.includes(r.key)) }),
          }}
          columns={[
            {
              title: t('字段', 'Field'),
              render: (_, c) => fieldLabel(fields.find((f) => f.key === c.key)!, lang),
            },
            {
              title: t('输出标题', 'Caption'),
              width: 200,
              render: (_, c, i) => (
                <Input
                  size="small"
                  disabled={!selected.has(c.key)}
                  value={c.header}
                  aria-label={c.key}
                  maxLength={80}
                  onChange={(e) => replace(i, { ...c, header: e.target.value })}
                />
              ),
            },
            {
              title: t('数据转换', 'Transform'),
              width: 162,
              render: (_, c, i) => (
                <Select
                  size="small"
                  style={{ width: '100%' }}
                  disabled={!selected.has(c.key)}
                  value={c.transform || 'plain'}
                  options={fields
                    .find((f) => f.key === c.key)!
                    .transforms.map((value) => ({ value, label: name[value] }))}
                  onChange={(transform) => replace(i, { ...c, transform })}
                />
              ),
            },
            {
              title: t('顺序', 'Order'),
              width: 110,
              render: (_, c, i) =>
                selected.has(c.key) && (
                  <Flex gap="small">
                    <Button
                      size="small"
                      disabled={i === 0}
                      onClick={() => move(i, -1)}
                      aria-label={t('上移', 'Up')}
                    >
                      ↑
                    </Button>
                    <Button
                      size="small"
                      disabled={i === plan.columns.length - 1}
                      onClick={() => move(i, 1)}
                      aria-label={t('下移', 'Down')}
                    >
                      ↓
                    </Button>
                  </Flex>
                ),
            },
          ]}
        />
        {preview && <Typography.Paragraph code>{preview}</Typography.Paragraph>}
      </div>
    </Modal>
  );
}
