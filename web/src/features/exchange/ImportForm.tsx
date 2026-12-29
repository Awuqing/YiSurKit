import { Alert, Button, Flex, Modal, Popconfirm, Progress, Select, Table, Typography } from 'antd';
import { useState } from 'react';
import type { ExchangeCatalog, ExchangeColumn } from '../../../../sdk/typescript/src';
import { tr, useAction } from '../../system/shared';
import type { FeatureProps } from '../shared';
import { fieldLabel, formats, maxUpload, resources, saveSample, uploadSource } from './files';

export type DialogProps = Pick<FeatureProps, 'client' | 'lang'> & {
  catalog: ExchangeCatalog;
  close: () => void;
  done: () => void;
};
type Source = Awaited<ReturnType<typeof uploadSource>>;

export function ImportForm({ client, lang, catalog, close, done }: DialogProps) {
  const t = tr(lang);
  const action = useAction(lang);
  const [resource, select] = useState('users');
  const [format, change] = useState('xlsx');
  const [file, choose] = useState<File>();
  const [progress, update] = useState(0);
  const [source, ready] = useState<Source>();
  const [map, assign] = useState<Record<string, string>>({});
  const [duplicate, process] = useState('error');
  const fields = (resource === 'users' ? catalog.users : catalog.units).filter((f) => f.import);
  const columns: ExchangeColumn[] = fields
    .filter((f) => map[f.key])
    .map((f) => ({ key: f.key, header: map[f.key] }));
  const blocked =
    fields.some((f) => f.required && !map[f.key]) ||
    new Set(columns.map((c) => c.header)).size !== columns.length;
  const valid =
    file && file.size > 0 && file.size <= maxUpload && file.name.toLowerCase().endsWith('.' + format);
  const sample = () =>
    void action.run(async () => {
      const value = await client.exchangeSample({ resource, format });
      saveSample(resource + '-template.' + format, value.data);
    });
  const inspect = () =>
    void action.run(async () => {
      if (!file || !valid) return;
      update(0);
      const result = await uploadSource(client, file, resource, format, update);
      assign(
        Object.fromEntries(
          fields.map((f) => [f.key, result.headers.find((h) => h === f.key || h === f.label) ?? '']),
        ),
      );
      ready(result);
    });
  const submit = (checkOnly: boolean) =>
    void action.run(async () => {
      if (!source) return;
      await client.exchangeSubmit(source.job.id, { columns, duplicate, checkOnly });
      done();
    }, t('任务已提交', 'Job submitted'));
  const cancel = () => {
    if (action.busy) return;
    if (!source) {
      close();
      return;
    }
    void action.run(async () => {
      await client.exchangeAction(source.job.id, { action: 'cancel', revision: source.job.revision });
      close();
    });
  };
  return (
    <Modal
      open
      title={t('导入资料', 'Import data')}
      width={700}
      onCancel={cancel}
      mask={{ closable: false }}
      footer={
        <Flex wrap gap="small" justify="end">
          <Button disabled={action.busy} onClick={cancel}>
            {t('取消', 'Cancel')}
          </Button>
          {source ? (
            <>
              <Button loading={action.busy} disabled={blocked} onClick={() => submit(true)}>
                {t('仅校验', 'Validate only')}
              </Button>
              <Popconfirm
                title={t('确认写入匹配的数据行？', 'Import valid rows?')}
                description={t(
                  '按批提交，错误行单独报告。',
                  'Valid rows are committed in batches. Errors are reported separately.',
                )}
                onConfirm={() => submit(false)}
              >
                <Button type="primary" disabled={blocked || action.busy}>
                  {t('开始导入', 'Start import')}
                </Button>
              </Popconfirm>
            </>
          ) : (
            <Button type="primary" loading={action.busy} disabled={!valid} onClick={inspect}>
              {t('识别字段', 'Read columns')}
            </Button>
          )}
        </Flex>
      }
    >
      <div className="yk-exchange">
        <Flex gap="small" wrap>
          <Select
            aria-label={t('导入对象', 'Import dataset')}
            disabled={!!source || action.busy}
            value={resource}
            onChange={select}
            options={resources(lang)}
            style={{ minWidth: 130 }}
          />
          <Select
            aria-label={t('源文件格式', 'Source format')}
            disabled={!!source || action.busy}
            value={format}
            onChange={change}
            options={formats}
            style={{ minWidth: 144 }}
          />
          <Button disabled={action.busy} onClick={sample}>
            {t('下载导入模板', 'Download template')}
          </Button>
        </Flex>
        <Typography.Text type="secondary">
          {resource === 'users'
            ? t(
                '仅创建普通用户。按完整手机号匹配，无法通过导入修改管理员、密码或角色。',
                'Creates regular users only. Match by full phone number. Admins, credentials and roles cannot be changed.',
              )
            : t(
                '请先填写上级部门，根部门编号为 root。',
                'List parent departments first. Root key is root.',
              )}
        </Typography.Text>
        <input
          type="file"
          accept={'.' + format}
          disabled={!!source || action.busy}
          aria-label={t('选择源文件', 'Select source file')}
          onChange={(e) => {
            choose(e.target.files?.[0]);
            update(0);
          }}
        />
        {!source && (
          <Typography.Text type={file && !valid ? 'danger' : 'secondary'}>
            {t(
              '文件上限 8 MiB、2 万行。Excel 仅支持单工作表，须移除公式。JSON 请使用对象数组。',
              '8 MiB and 20,000 rows maximum. One Excel sheet without formulas, or a JSON array of objects.',
            )}
          </Typography.Text>
        )}
        {progress > 0 && !source && <Progress percent={progress} />}
        {source && (
          <>
            <Typography.Text>
              {source.rows}{' '}
              {t(
                '行待处理。带 * 为必填列，同一列只能映射一次。',
                'rows. Asterisk marks required fields. Map each source column once.',
              )}
            </Typography.Text>
            <Table
              size="small"
              rowKey="key"
              dataSource={fields}
              pagination={false}
              columns={[
                {
                  title: t('目标字段', 'Field'),
                  render: (_, f) => fieldLabel(f, lang) + (f.required ? ' *' : ''),
                },
                {
                  title: t('来源列', 'Source column'),
                  render: (_, f) => (
                    <Select
                      allowClear
                      style={{ width: '100%' }}
                      aria-label={fieldLabel(f, lang)}
                      value={map[f.key] || undefined}
                      placeholder={t('忽略此列', 'Ignore')}
                      onChange={(v) => assign({ ...map, [f.key]: v ?? '' })}
                      options={source.headers.map((h) => ({ value: h, label: h }))}
                    />
                  ),
                },
              ]}
            />
            <Flex gap="middle" wrap align="center">
              {t('重复处理', 'Duplicates')}
              <Select
                style={{ width: 200 }}
                value={duplicate}
                onChange={process}
                options={[
                  { value: 'error', label: t('报告错误', 'Report an error') },
                  { value: 'skip', label: t('跳过重复项', 'Skip duplicates') },
                  { value: 'update', label: t('按版本号更新', 'Update by revision') },
                ]}
              />
            </Flex>
            {duplicate === 'update' && (
              <Alert
                type="warning"
                title={t(
                  '更新必须提供当前版本号。已映射的空邮箱或部门将清空原值。',
                  'Updating requires the current revision. Blank mapped emails or departments clear existing values.',
                )}
              />
            )}
          </>
        )}
      </div>
    </Modal>
  );
}
