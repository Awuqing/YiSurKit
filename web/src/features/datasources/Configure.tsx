import {
  Button,
  Checkbox,
  Flex,
  Input,
  InputNumber,
  Modal,
  Select,
  Spin,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useState } from 'react';
import type {
  SourceCatalog,
  SourceColumn,
  SourceDataset,
  SourceNode,
  SourceOption,
  SourceProbe,
} from '../../../../sdk/typescript/src';
import {
  LoadError,
  tr,
  useAction,
  useLoad,
  type Lang,
} from '../../system/shared';
import type { FeatureProps } from '../shared';

type EditorProps = Pick<FeatureProps, 'client' | 'lang'> & {
  catalog: SourceCatalog;
  close: () => void;
  saved: () => void;
};
const full = { width: '100%' };
const keyPattern = /^[a-z][a-z0-9_]{0,39}$/;

function RoleList({
  lang,
  label,
  choices,
  value,
  onChange,
  inherit,
}: {
  lang: Lang;
  label: string;
  choices: SourceOption[];
  value?: string[];
  onChange: (v: string[]) => void;
  inherit?: boolean;
}) {
  const t = tr(lang);
  return (
    <Select
      style={full}
      aria-label={label}
      placeholder={
        inherit
          ? t('沿用数据集角色', 'Inherit dataset access')
          : t('仅系统所有者', 'Owner only')
      }
      mode="multiple"
      maxTagCount="responsive"
      showSearch={{ optionFilterProp: 'label' }}
      allowClear
      value={value ?? []}
      onChange={onChange}
      options={choices.map((v) => ({
        label: v.title + ' · ' + v.key,
        value: v.key,
      }))}
    />
  );
}

export function NodeEditor({
  lang,
  client,
  catalog,
  source,
  close,
  saved,
}: EditorProps & { source: SourceNode }) {
  const t = tr(lang);
  const task = useAction(lang);
  const [form, update] = useState(source);
  const [checked, show] = useState<SourceProbe>();
  function patch(next: Partial<SourceNode>) {
    show(undefined);
    update({ ...form, ...next });
  }
  const valid = keyPattern.test(form.key) && form.maxOpen >= form.maxIdle;
  const alias = keyPattern.test(form.key) ? form.key.toUpperCase() : 'SALES';
  const probe = () =>
    void task.run(async () => {
      show(undefined);
      show(await client.sourceProbe(form));
    });
  const submit = () =>
    void task.run(async () => {
      await client.sourceSave(form.key, form);
      saved();
    }, t('已保存数据源', 'Source saved'));
  const settings = [
    ['maxOpen', t('最大连接数', 'Maximum connections'), 1, 32],
    ['maxIdle', t('最大空闲数', 'Idle connections'), 0, 32],
    ['lifetime', t('连接寿命（秒）', 'Lifetime (s)'), 30, 3600],
    ['timeout', t('操作超时（秒）', 'Timeout (s)'), 1, 10],
  ] as const;
  return (
    <Modal
      open
      width={680}
      title={
        source.revision
          ? t('编辑数据源', 'Edit source')
          : t('添加数据源', 'Add source')
      }
      onCancel={close}
      footer={[
        <Button key="cancel" onClick={close}>
          {t('取消', 'Cancel')}
        </Button>,
        <Button key="test" disabled={!valid || task.busy} onClick={probe}>
          {t('测试连接', 'Test connection')}
        </Button>,
        <Button
          key="save"
          type="primary"
          disabled={!valid || !form.title.trim() || task.busy}
          onClick={submit}
        >
          {t('保存数据源', 'Save source')}
        </Button>,
      ]}
    >
      <div className="src-stack">
        <div className="src-grid">
          <label>
            {t('连接别名', 'Connection alias')}
            <Input
              placeholder="sales"
              value={form.key}
              disabled={source.revision > 0 || task.busy}
              maxLength={40}
              status={
                form.key && !keyPattern.test(form.key) ? 'error' : undefined
              }
              onChange={(e) => patch({ key: e.target.value })}
            />
          </label>
          <label>
            {t('显示名称', 'Source name')}
            <Input
              placeholder={t('如 销售资料', 'e.g. Sales')}
              value={form.title}
              maxLength={80}
              onChange={(e) => patch({ title: e.target.value })}
            />
          </label>
          <label>
            {t('数据库类型', 'Driver')}
            <Select
              style={full}
              aria-label={t('数据库类型', 'Driver')}
              value={form.driver}
              disabled={task.busy}
              options={catalog.drivers?.map(({ key, title }) => ({
                label: title,
                value: key,
              }))}
              onChange={(driver) => patch({ driver })}
            />
          </label>
          <label>
            {t('可使用角色', 'Source roles')}
            <RoleList
              lang={lang}
              label={t('可使用角色', 'Source roles')}
              choices={catalog.roles}
              value={form.roles}
              onChange={(roles) => patch({ roles })}
            />
          </label>
        </div>
        <div className="src-note">
          <div>
            {t(
              '由部署人员在服务端配置只读凭据和允许的表字段。请勿在页面填写连接串。',
              'Configure read-only credentials and allowed columns on the server. Never paste connection strings here.',
            )}
          </div>
          <div>
            YISURKIT_SOURCE_{alias}_DRIVER={form.driver}
          </div>
          <div>YISURKIT_SOURCE_{alias}_DSN</div>
          <div>YISURKIT_SOURCE_{alias}_TABLES=orders:id,item,price</div>
        </div>
        <div className="src-grid">
          {settings.map(([key, label, min, max]) => (
            <label key={key}>
              {label}
              <InputNumber
                style={full}
                min={min}
                max={max}
                disabled={task.busy}
                precision={0}
                value={form[key]}
                onChange={(value) => patch({ [key]: value ?? min })}
              />
            </label>
          ))}
        </div>
        {form.maxIdle > form.maxOpen && (
          <Typography.Text type="danger">
            {t(
              '最大空闲数不能超过最大连接数。',
              'Idle connections exceed the connection limit.',
            )}
          </Typography.Text>
        )}
        <Checkbox
          checked={form.enabled}
          onChange={(e) => patch({ enabled: e.target.checked })}
        >
          {t(
            '启用连接并校验允许清单',
            'Enable and validate the allowed tables',
          )}
        </Checkbox>
        {task.busy && <Spin />}
        {checked && (
          <div className="src-note" role="status">
            <div>
              <Tag color="success">{t('连接正常', 'Connected')}</Tag>
              {checked.elapsedMs} ms
            </div>
            {checked.tables.map((v) => (
              <div key={v.key}>
                {v.key} · {v.columns.map((c) => c.key).join(', ')}
              </div>
            ))}
          </div>
        )}
      </div>
    </Modal>
  );
}

export function DatasetEditor({
  lang,
  client,
  catalog,
  source,
  close,
  saved,
}: EditorProps & { source: SourceDataset }) {
  const t = tr(lang);
  const task = useAction(lang);
  const [form, update] = useState(source);
  function patch(next: Partial<SourceDataset>) {
    update({ ...form, ...next });
  }
  const node = catalog.nodes.find((n) => n.key === form.node);
  const schema = useLoad(
    () =>
      node?.enabled
        ? client.sourceProbe(node)
        : Promise.resolve({ tables: [], elapsedMs: 0 }),
    form.node ?? '',
    lang,
  );
  const table = schema.data?.tables.find((t) => t.key === form.table);
  const cols = table?.columns ?? [];
  const roles = catalog.roles.filter((v) => node?.roles?.includes(v.key));
  const allowed = roles.filter((v) => form.roles?.includes(v.key));
  const col = (key: string) => form.columns.find((c) => c.key === key);
  const change = (key: string, changes: Partial<SourceColumn>) =>
    patch({
      columns: form.columns.map((c) =>
        c.key === key ? { ...c, ...changes } : c,
      ),
    });
  const choose = (keys: React.Key[]) =>
    patch({
      columns: cols
        .filter((c) => keys.includes(c.key))
        .map((c) => col(c.key) ?? c),
    });
  const valid =
    keyPattern.test(form.key) &&
    !!form.title.trim() &&
    form.columns.length > 0 &&
    form.columns.length <= 24 &&
    form.columns.every((c) => c.title.trim()) &&
    (!form.enabled ||
      (!!table &&
        form.columns.every((c) => cols.some((z) => c.key === z.key))));
  const submit = () =>
    void task.run(async () => {
      await client.sourceDatasetSave(form.key, form);
      saved();
    }, t('已保存数据集', 'Dataset saved'));
  return (
    <Modal
      open
      title={
        source.revision
          ? t('编辑数据集', 'Edit dataset')
          : t('新建数据集', 'New dataset')
      }
      width={920}
      onCancel={close}
      okText={t('保存数据集', 'Save dataset')}
      onOk={submit}
      okButtonProps={{ disabled: !valid, loading: task.busy }}
    >
      <div className="src-stack">
        <div className="src-grid">
          <label>
            {t('数据集标识', 'Dataset key')}
            <Input
              placeholder="products"
              value={form.key}
              maxLength={40}
              disabled={source.revision > 0}
              status={
                form.key && !keyPattern.test(form.key) ? 'error' : undefined
              }
              onChange={(e) => patch({ key: e.target.value })}
            />
          </label>
          <label>
            {t('数据集名称', 'Dataset title')}
            <Input
              placeholder={t('如 商品明细', 'e.g. Products')}
              value={form.title}
              maxLength={80}
              onChange={(e) => patch({ title: e.target.value })}
            />
          </label>
          <label>
            {t('数据源', 'Source')}
            <Select
              style={full}
              aria-label={t('数据源', 'Source')}
              value={form.node || undefined}
              onChange={(node) =>
                patch({
                  node,
                  table: '',
                  columns: [],
                  userField: '',
                  roles: [],
                })
              }
              options={catalog.nodes.map((n) => ({
                value: n.key,
                label: n.title + ' · ' + n.key,
                disabled: !n.enabled,
              }))}
            />
          </label>
          <label>
            {t('允许的表', 'Allowed table')}
            <Select
              style={full}
              aria-label={t('允许的表', 'Allowed table')}
              value={form.table || undefined}
              disabled={!schema.data?.tables.length}
              loading={schema.loading}
              onChange={(table) => patch({ table, columns: [], userField: '' })}
              options={schema.data?.tables.map((v) => ({
                value: v.key,
                label: v.key,
              }))}
            />
          </label>
          <label>
            {t('数据集角色', 'Dataset roles')}
            <RoleList
              lang={lang}
              label={t('数据集角色', 'Dataset roles')}
              choices={roles}
              value={form.roles}
              onChange={(roles) => patch({ roles })}
            />
          </label>
          <label>
            {t('当前账号 ID 对应列', 'Column matching current user ID')}
            <Select
              style={full}
              aria-label={t(
                '当前账号 ID 对应列',
                'Column matching current user ID',
              )}
              value={form.userField || undefined}
              placeholder={t('不限制记录所有者', 'All rows in this dataset')}
              allowClear
              onChange={(userField) => patch({ userField: userField ?? '' })}
              options={cols.map((v) => ({ value: v.key, label: v.key }))}
            />
          </label>
        </div>
        <LoadError lang={lang} request={schema} />
        <Typography.Text type="secondary">
          {t(
            '账号须同时具备数据集读取权限及连接、数据集角色。勾选要开放的字段，最多 24 列。未选账号列时可读取所有行。',
            'Access requires dataset read permission and the assigned source and dataset roles. Expose up to 24 columns. All rows are visible unless a user ID column is selected.',
          )}
        </Typography.Text>
        {table && (
          <Table<SourceColumn>
            size="small"
            pagination={false}
            rowKey="key"
            dataSource={cols}
            scroll={{ x: 842, y: 280 }}
            rowSelection={{
              selectedRowKeys: form.columns.map((v) => v.key),
              onChange: choose,
              getCheckboxProps: (c) => ({
                disabled: !col(c.key) && form.columns.length >= 24,
                'aria-label': c.key,
              }),
            }}
            columns={[
              {
                title: t('原字段', 'Column'),
                dataIndex: 'key',
                width: 150,
                render: (_, c) => (
                  <span>
                    {c.key}
                    {c.numeric ? ' #' : ''}
                  </span>
                ),
              },
              {
                title: t('名称', 'Title'),
                width: 184,
                render: (_, c) => (
                  <Input
                    disabled={!col(c.key)}
                    aria-label={c.key + ' ' + t('名称', 'Title')}
                    value={col(c.key)?.title ?? c.key}
                    maxLength={60}
                    onChange={(e) => change(c.key, { title: e.target.value })}
                  />
                ),
              },
              {
                title: t('显示方式', 'Display'),
                width: 148,
                render: (_, c) => (
                  <Select
                    style={{ width: '100%' }}
                    aria-label={c.key + ' ' + t('显示方式', 'Display')}
                    disabled={!col(c.key)}
                    value={col(c.key)?.mask || ''}
                    options={[
                      { value: '', label: t('原值', 'Original') },
                      { value: 'phone', label: t('手机号脱敏', 'Phone') },
                      { value: 'email', label: t('邮箱脱敏', 'Email') },
                      {
                        value: 'document',
                        label: t('证件号脱敏', 'ID number'),
                      },
                      { value: 'name', label: t('姓名脱敏', 'Name') },
                      { value: 'hidden', label: t('全部遮盖', 'Mask all') },
                    ]}
                    onChange={(mask) => change(c.key, { mask, filter: false })}
                  />
                ),
              },
              {
                title: t('允许筛选', 'Filter'),
                width: 100,
                render: (_, c) => (
                  <Checkbox
                    disabled={!col(c.key) || !!col(c.key)?.mask}
                    aria-label={c.key + ' ' + t('筛选', 'Filter')}
                    checked={!!col(c.key)?.filter}
                    onChange={(e) =>
                      change(c.key, { filter: e.target.checked })
                    }
                  />
                ),
              },
              {
                title: t('字段可见角色', 'Field roles'),
                render: (_, c) =>
                  col(c.key) ? (
                    <RoleList
                      inherit
                      lang={lang}
                      choices={allowed}
                      label={c.key + ' ' + t('角色', 'Roles')}
                      value={col(c.key)?.roles}
                      onChange={(roles) => change(c.key, { roles })}
                    />
                  ) : null,
              },
            ]}
          />
        )}
        <Flex align="center" wrap gap="middle">
          <Checkbox
            checked={form.enabled}
            onChange={(e) => patch({ enabled: e.target.checked })}
          >
            {t('启用数据集', 'Enable dataset')}
          </Checkbox>
          <Checkbox
            checked={form.designer}
            onChange={(e) =>
              patch({
                designer: e.target.checked,
                export: e.target.checked && form.export,
              })
            }
          >
            {t('允许表单与报表使用', 'Forms and reports')}
          </Checkbox>
          <Checkbox
            checked={form.export}
            disabled={!form.designer}
            onChange={(e) => patch({ export: e.target.checked })}
          >
            {t('允许报表导出', 'Report export')}
          </Checkbox>
          <label>
            {t('缓存秒数', 'Cache seconds')}{' '}
            <InputNumber
              min={0}
              max={3600}
              precision={0}
              value={form.cacheSeconds}
              onChange={(v) => patch({ cacheSeconds: v ?? 0 })}
            />
          </label>
        </Flex>
        <Typography.Text type="secondary">
          {t(
            '0 表示不缓存，最长 3600 秒。作为表单选项时需开放非空且唯一的 id 列。',
            'Set 0 to disable caching, up to 3600 seconds. Form options require a unique, non-empty id field.',
          )}
        </Typography.Text>
      </div>
    </Modal>
  );
}
