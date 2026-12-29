import { useState } from 'react';
import {
  Button,
  DatePicker,
  Drawer,
  Flex,
  Form,
  InputNumber,
  Modal,
  Select,
  Switch,
  Table,
  Tag,
} from 'antd';
import type { Dayjs } from 'dayjs';
import type {
  ArchivePreview,
  ArchiveRange,
  BusinessRecord,
  BusinessSnapshot,
  RetentionRule,
  RetentionStatus,
} from '../../../../sdk/typescript/src';
import {
  date,
  LoadError,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import type { FeatureProps } from '../shared';

type Props = Pick<FeatureProps, 'client' | 'lang'>;
function useLabels(lang: Props['lang']) {
  const t = tr(lang);
  return {
    kind: (key: string) =>
      key === 'ticket'
        ? t('已关闭工单', 'Closed tickets')
        : t('已下架文章', 'Withdrawn articles'),
    keep: (days: number) =>
      days ? t(days + ' 天', days + ' days') : t('长期保留', 'No expiry'),
    status: (r: RetentionStatus) =>
      !r.available
        ? t('模块未启用', 'Module disabled')
        : r.automatic
        ? t('自动归档', 'Automatic')
        : t('手动归档', 'Manual'),
  };
}

function Rules({
  client,
  lang,
  data,
  reload,
}: Props & { data: RetentionStatus[]; reload: () => void }) {
  const [editing, edit] = useState<RetentionStatus>();
  const [form] = Form.useForm();
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const l = useLabels(lang);
  const age = (v: RetentionStatus) =>
    v.ageDays
      ? t('满 ' + v.ageDays + ' 天', 'After ' + v.ageDays + ' days')
      : t('状态变更后', 'Immediately');
  const buttons = (v: RetentionStatus) => (
    <Button type="link" disabled={!v.available} onClick={() => edit(v)}>
      {t('设置规则', 'Edit rule')}
    </Button>
  );
  const recent = (v: RetentionStatus) =>
    v.lastRun ? (
      <>
        {date(v.lastRun, lang)}{' '}
        {v.lastState === 'failed' && (
          <Tag color="error">{t('执行失败', 'Failed')}</Tag>
        )}
      </>
    ) : (
      '—'
    );
  return (
    <>
      <Rows<RetentionStatus>
        rows={data}
        rowKey={(v) => v.kind}
        page={1}
        total={data.length}
        onChange={() => {}}
        loading={false}
        lang={lang}
        columns={[
          { title: t('数据范围', 'Data'), render: (_, v) => l.kind(v.kind) },
          { title: t('归档条件', 'Eligible'), render: (_, v) => age(v) },
          { title: t('归档方式', 'Method'), render: (_, v) => l.status(v) },
          {
            title: t('副本保留', 'Retention'),
            render: (_, v) => l.keep(v.keepDays),
          },
          {
            title: t('上次自动执行', 'Last automatic run'),
            render: (_, v) => recent(v),
          },
          { title: t('操作', 'Action'), render: (_, v) => buttons(v) },
        ]}
        compact={(v) => (
          <>
            <div>
              {l.kind(v.kind)} · {l.status(v)}
            </div>
            <div>
              {age(v)} · {l.keep(v.keepDays)}
            </div>
            {recent(v)}
            {buttons(v)}
          </>
        )}
      />
      {editing && (
        <Modal
          open
          title={l.kind(editing.kind)}
          confirmLoading={busy}
          okText={t('保存规则', 'Save rule')}
          onOk={() => form.submit()}
          onCancel={() => edit(undefined)}
        >
          <Form
            form={form}
            layout="vertical"
            clearOnDestroy
            initialValues={editing}
            onFinish={(v: RetentionRule) =>
              void run(async () => {
                const { automatic, ageDays, keepDays } = v;
                await client.setRetention(editing.kind, {
                  kind: editing.kind,
                  revision: editing.revision,
                  automatic,
                  ageDays,
                  keepDays,
                });
                edit(undefined);
                reload();
              }, t('规则已保存', 'Saved'))
            }
          >
            <Form.Item
              name="ageDays"
              label={t('状态变更后等待天数', 'Days before archiving')}
              rules={[{ required: true }]}
              extra={t(
                '0 表示立即满足条件。',
                'Zero means eligible immediately.'
              )}
            >
              <InputNumber min={0} max={3650} precision={0} />
            </Form.Item>
            <Form.Item
              name="keepDays"
              label={t('归档副本保留天数', 'Retention in days')}
              rules={[{ required: true }]}
              extra={t(
                '0 表示长期保留。到期只清理新建的归档副本，原记录和已有归档不受影响。',
                'Zero means no expiry. Only new copies follow this rule. Originals remain in place.'
              )}
            >
              <InputNumber min={0} max={36500} precision={0} />
            </Form.Item>
            <Form.Item
              name="automatic"
              valuePropName="checked"
              label={t('自动归档', 'Automatic archiving')}
              extra={t(
                '开启后从下一次后台检查开始，每小时归档符合条件的记录。',
                'Start on the next worker check, then run hourly.'
              )}
            >
              <Switch />
            </Form.Item>
          </Form>
        </Modal>
      )}
    </>
  );
}

function Capture({
  client,
  lang,
  data,
  finish,
  close,
}: Props & { data: RetentionStatus[]; finish: () => void; close: () => void }) {
  const l = useLabels(lang);
  const t = tr(lang);
  const [subject, choose] = useState(data[0].kind);
  const [range, filter] = useState<ArchiveRange>({
    kind: data[0].kind,
    from: 0,
    until: 0,
  });
  const [preview, show] = useState<ArchivePreview>();
  const { run, busy } = useAction(lang);
  const active = data.find((v) => v.kind === subject)!;
  const dates = (v: [Dayjs | null, Dayjs | null] | null) => {
    filter({
      kind: subject,
      from: v?.[0]?.startOf('day').unix() || 0,
      until: v?.[1]?.add(1, 'day').startOf('day').unix() || 0,
    });
    show(undefined);
  };
  const confirm = () =>
    void run(async () => {
      if (!preview?.proof) return;
      try {
        await client.archiveRecords({ ...range, proof: preview.proof });
        finish();
      } finally {
        show(undefined);
      }
    }, t('归档已保存', 'Archived'));
  return (
    <Modal
      open
      title={t('归档预览', 'Archive preview')}
      width={620}
      onCancel={close}
      mask={{ closable: !busy }}
      footer={
        <Flex justify="end" gap="small" wrap>
          <Button disabled={busy} onClick={close}>
            {t('取消', 'Cancel')}
          </Button>
          <Button
            loading={busy}
            type={preview?.items.length ? 'default' : 'primary'}
            onClick={() =>
              void run(async () => show(await client.previewArchive(range)))
            }
          >
            {t('查看范围', 'Preview')}
          </Button>
          {preview?.items.length ? (
            <Button type="primary" loading={busy} onClick={confirm}>
              {t('确认归档', 'Archive')} · {preview.items.length}
            </Button>
          ) : null}
        </Flex>
      }
    >
      <div className="yk-stack">
        <Flex gap="small" wrap>
          <Select
            aria-label={t('归档对象', 'Archive type')}
            disabled={busy}
            value={subject}
            options={data.map((v) => ({
              label: l.kind(v.kind),
              value: v.kind,
            }))}
            onChange={(v) => {
              choose(v);
              filter({ ...range, kind: v });
              show(undefined);
            }}
          />
          <DatePicker.RangePicker
            disabled={busy}
            allowEmpty={[true, true]}
            onChange={dates}
            placeholder={
              lang === 'en-US'
                ? ['Updated from', 'Through']
                : ['变更开始日期', '变更结束日期']
            }
          />
        </Flex>
        <span className="yk-muted">
          {t(
            '状态已保持 ' +
              active.ageDays +
              ' 天的记录可归档。原数据保留，副本' +
              (active.keepDays
                ? '保留 ' + active.keepDays + ' 天'
                : '长期保留') +
              '。',
            'Only records unchanged for ' +
              active.ageDays +
              ' days qualify. Originals stay in place. Copies · ' +
              l.keep(active.keepDays)
          )}
        </span>
        {preview && (
          <Table
            size="small"
            rowKey="objectId"
            scroll={{ x: 430 }}
            dataSource={preview.items}
            pagination={false}
            locale={{
              emptyText: t('没有符合条件的新记录', 'No new eligible records'),
            }}
            columns={[
              { title: t('标题', 'Title'), dataIndex: 'title' },
              { title: t('版本', 'Version'), dataIndex: 'revision' },
              {
                title: t('最近变更', 'Updated'),
                render: (_, v) => date(v.updated, lang),
              },
            ]}
          />
        )}
        {preview?.more && (
          <span>
            {t(
              '本次归档前 10 条。完成后可继续。',
              'Only the first ten are shown. Continue after this batch.'
            )}
          </span>
        )}
      </div>
    </Modal>
  );
}
export function useRetention({ client, lang }: Props) {
  return useLoad(() => client.retentionRules(), 'retention', lang);
}
export default function ArchivePage({
  client,
  lang,
  rulesOnly,
  q,
}: Props & { rulesOnly: boolean; q: ReturnType<typeof useRetention> }) {
  const t = tr(lang);
  const l = useLabels(lang);
  const [page, move] = useState(1);
  const [kind, filter] = useState<string>();
  const [detail, open] = useState<BusinessSnapshot>();
  const [capturing, capture] = useState(false);
  const { busy, run } = useAction(lang);
  const choices = q.data?.items.filter((v) => v.available) || [];
  const entries = useLoad(
    () =>
      rulesOnly
        ? Promise.resolve(undefined)
        : client.businessArchives({
            kind,
            offset: (page - 1) * pageSize,
            limit: pageSize,
          }),
    JSON.stringify([page, kind, rulesOnly]),
    lang
  );
  const inspect = (record: BusinessRecord) => (
    <Button
      type="link"
      size="small"
      disabled={busy}
      onClick={() =>
        void run(async () => open(await client.viewArchive(record.id)))
      }
    >
      {t('查看归档', 'View copy')}
    </Button>
  );
  const expiry = (v: BusinessRecord) =>
    v.expires ? date(v.expires, lang) : t('长期保留', 'No expiry');
  const actions: Record<string, string> = {
    publish: t('发布', 'Published'),
    withdraw: t('下架', 'Withdrawn'),
    return: t('退回', 'Returned'),
    draft: t('存为草稿', 'Draft'),
    submit: t('提交', 'Submitted'),
    restore: t('恢复', 'Restored'),
    open: t('创建', 'Opened'),
    assign: t('分派', 'Assigned'),
    claim: t('认领', 'Claimed'),
    reply: t('回复', 'Reply'),
    wait: t('等待回复', 'Waiting'),
    resolve: t('解决', 'Resolved'),
    close: t('关闭', 'Closed'),
    reopen: t('重新打开', 'Reopened'),
  };
  return (
    <>
      {rulesOnly ? (
        <Rules
          client={client}
          lang={lang}
          data={q.data?.items || []}
          reload={q.reload}
        />
      ) : (
        <>
          <div className="yk-toolbar">
            <Select
              aria-label={t('归档类型', 'Type')}
              style={{ minWidth: 158 }}
              placeholder={t('全部归档', 'All archives')}
              allowClear
              value={kind}
              options={['ticket', 'article'].map((value) => ({
                value,
                label: l.kind(value),
              }))}
              onChange={(v) => {
                filter(v);
                move(1);
              }}
            />
            <Button
              type="primary"
              disabled={!choices.length}
              onClick={() => capture(true)}
            >
              {t('新增归档', 'New archive')}
            </Button>
            <Button onClick={entries.reload} loading={entries.loading}>
              {t('刷新', 'Refresh')}
            </Button>
          </div>
          <LoadError request={entries} lang={lang} />
          <Rows<BusinessRecord>
            lang={lang}
            rowKey={(v) => v.id}
            rows={entries.data?.items}
            page={page}
            onChange={move}
            total={entries.data?.total}
            loading={entries.loading}
            columns={[
              {
                title: t('标题', 'Title'),
                render: (_, v) => v.title || v.objectId,
              },
              { title: t('类型', 'Type'), render: (_, v) => l.kind(v.kind) },
              { title: t('版本', 'Version'), dataIndex: 'revision' },
              {
                title: t('归档时间', 'Archived'),
                render: (_, v) => date(v.captured, lang),
              },
              { title: t('保留至', 'Expires'), render: (_, v) => expiry(v) },
              { title: t('操作', 'Actions'), render: (_, v) => inspect(v) },
            ]}
            compact={(v) => (
              <>
                <div>
                  {v.title || v.objectId} · {l.kind(v.kind)}
                </div>
                <div>
                  {date(v.captured, lang)} · {expiry(v)}
                </div>
                {inspect(v)}
              </>
            )}
          />
          {capturing && !!choices.length && (
            <Capture
              client={client}
              lang={lang}
              data={choices}
              close={() => capture(false)}
              finish={() => {
                capture(false);
                move(1);
                entries.reload();
              }}
            />
          )}
          {detail && (
            <Drawer
              open
              title={detail.title}
              size="large"
              onClose={() => open(undefined)}
            >
              <div className="yk-stack">
                <div>
                  {detail.category} · {l.kind(detail.record.kind)} ·{' '}
                  {date(detail.record.captured, lang)}
                </div>
                {detail.entries
                  .slice()
                  .reverse()
                  .map((item, i) => (
                    <details key={item.revision} open={!i}>
                      <summary>
                        {t(
                          '第 ' + item.revision + ' 版',
                          'Version ' + item.revision
                        )}{' '}
                        · {actions[item.action] || item.action} ·{' '}
                        {date(item.at, lang)}
                      </summary>
                      <div className="yk-muted">
                        {item.actorName || item.actor}
                      </div>
                      {item.title && <p>{item.title}</p>}
                      {item.summary && <p>{item.summary}</p>}
                      <div
                        style={{
                          whiteSpace: 'pre-wrap',
                          overflowWrap: 'anywhere',
                        }}
                      >
                        {item.text}
                      </div>
                      {item.file && (
                        <span>
                          {t('附件名称', 'Attachment')} · {item.file}
                        </span>
                      )}
                    </details>
                  ))}
              </div>
            </Drawer>
          )}
        </>
      )}
    </>
  );
}
