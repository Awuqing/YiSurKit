import { Alert, Button, Flex, Input, Modal, Popconfirm, Select, Table } from 'antd';
import { useState } from 'react';
import type { ExchangeIssue } from '../../../../sdk/typescript/src';
import { LoadError, tr, useAction, useLoad } from '../../system/shared';
import { uploadSource } from './files';
import type { DialogProps } from './ImportForm';

// 只把明确选择的行提交为新任务，原任务和成功行不参与重试。
export function CorrectForm({
  client,
  lang,
  job,
  close,
  done,
}: Omit<DialogProps, 'catalog'> & { job: string }) {
  const t = tr(lang);
  const task = useAction(lang);
  const [page, paginate] = useState(1);
  const [duplicate, policy] = useState('error');
  const [selected, select] = useState<number[]>([]);
  const [draft, change] = useState<Record<number, string[]>>({});
  const issues = useLoad(
    () => client.exchangeIssues(job, { offset: (page - 1) * 15, limit: 15 }),
    job + '/' + page,
    lang,
  );
  const current = issues.data;
  const values = (row: ExchangeIssue) => draft[row.line] ?? row.values;
  function edit(row: ExchangeIssue, i: number, value: string) {
    change({ ...draft, [row.line]: values(row).map((v, k) => (k === i ? value : v)) });
    if (!selected.includes(row.line)) select([...selected, row.line]);
  }
  const submit = (checkOnly: boolean) =>
    void task.run(async () => {
      if (!current) return;
      const columns = current.columns.map((c) => ({ key: c.key, header: c.key }));
      const items = current.items
        .filter((r) => selected.includes(r.line))
        .map((r) => Object.fromEntries(columns.map((c, i) => [c.key, values(r)[i]])));
      if (!items.length) return;
      const file = new File([JSON.stringify(items)], 'corrected.json', { type: 'application/json' });
      const upload = await uploadSource(client, file, current.resource, 'json', () => {});
      await client.exchangeSubmit(upload.job.id, { columns, duplicate, checkOnly });
      done();
    }, t('修正任务已提交', 'Correction job submitted'));
  return (
    <Modal
      title={t('修正导入错误', 'Correct import errors')}
      width={1040}
      open
      onCancel={() => {
        if (!task.busy) close();
      }}
      mask={{ closable: false }}
      footer={
        <Flex wrap gap="small" justify="end">
          <Button disabled={task.busy} onClick={close}>
            {t('取消', 'Cancel')}
          </Button>
          <Button disabled={!selected.length || task.busy} onClick={() => submit(true)}>
            {t('校验所选行', 'Validate selected rows')}
          </Button>
          <Popconfirm
            title={t('将所选行作为新任务写入？', 'Submit selected rows as a new job?')}
            onConfirm={() => submit(false)}
          >
            <Button type="primary" disabled={!selected.length || task.busy}>
              {t('重新导入所选行', 'Reimport selected rows')} ({selected.length})
            </Button>
          </Popconfirm>
        </Flex>
      }
    >
      <div className="yk-exchange">
        <Alert
          type="info"
          title={t(
            '只处理本页勾选的行，原任务保留。编辑时自动勾选，取消勾选后切页会丢弃未提交的修改。',
            'Only selected rows on this page are submitted. The original job is kept. Edits select a row automatically. Clearing the selection and changing pages discards unsaved edits.',
          )}
        />
        <Select
          aria-label={t('重复数据', 'Duplicates')}
          value={duplicate}
          onChange={policy}
          options={[
            { value: 'error', label: t('报告重复错误', 'Report duplicates') },
            { value: 'skip', label: t('跳过重复项', 'Skip duplicates') },
            { value: 'update', label: t('按版本更新', 'Update matching revisions') },
          ]}
        />
        <LoadError request={issues} lang={lang} />
        <Table<ExchangeIssue>
          rowKey="line"
          size="small"
          loading={issues.loading}
          dataSource={current?.items}
          scroll={{ x: 'max-content' }}
          rowSelection={{ selectedRowKeys: selected, onChange: (keys) => select(keys.map(Number)) }}
          pagination={{
            total: current?.total,
            current: page,
            pageSize: 15,
            showSizeChanger: false,
            disabled: task.busy || selected.length > 0,
            onChange: (p) => {
              change({});
              paginate(p);
            },
          }}
          columns={[
            { title: t('源行号', 'Row'), dataIndex: 'line' },
            { title: t('错误原因', 'Reason'), dataIndex: 'reason', width: 220 },
            ...(current?.columns ?? []).map((c, i) => ({
              title: lang === 'zh-CN' ? c.header : c.key,
              key: c.key,
              render: (_: unknown, row: ExchangeIssue) => (
                <Input
                  aria-label={(lang === 'zh-CN' ? c.header : c.key) + ' ' + row.line}
                  value={values(row)[i]}
                  maxLength={512}
                  autoComplete="off"
                  style={{ width: 144 }}
                  onChange={(e) => edit(row, i, e.target.value)}
                />
              ),
            })),
          ]}
        />
      </div>
    </Modal>
  );
}
