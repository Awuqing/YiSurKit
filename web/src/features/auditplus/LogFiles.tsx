import { useState } from 'react';
import {
  Button,
  DatePicker,
  Empty,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Tag,
} from 'antd';
import type {
  AuditFilesQuery,
  AuditLogFile,
  AuditLogQuery,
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
import { saveAuditFile } from './Archives';

function Viewer({
  client,
  lang,
  file,
  close,
}: FeatureProps & { file: AuditLogFile; close: () => void }) {
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const [query, search] = useState<AuditLogQuery>({});
  const log = useLoad(
    () => client.auditLogRead(file.id, query),
    JSON.stringify([file.id, query]),
    lang,
  );
  const levels = [
    { label: t('信息', 'Info'), value: 'info' },
    { label: t('警告', 'Warning'), value: 'warn' },
    { label: t('异常', 'Error'), value: 'error' },
  ];
  return (
    <Modal open width={900} title={file.name} onCancel={close} footer={null}>
      <Form layout="inline" onFinish={(v) => search(v)}>
        <Space wrap>
          <Form.Item name="level">
            <Select
              aria-label={t('日志级别', 'Level')}
              placeholder={t('日志级别', 'Level')}
              style={{ width: 126 }}
              allowClear
              options={levels}
            />
          </Form.Item>
          <Form.Item name="word">
            <Input
              aria-label={t('文件内检索', 'Search in file')}
              placeholder={t('文件内检索', 'Search in file')}
              maxLength={96}
              allowClear
            />
          </Form.Item>
          <Button type="primary" htmlType="submit">
            {t('检索', 'Find')}
          </Button>
          <Button
            disabled={log.loading || busy || !log.data?.content || !!log.error}
            onClick={() => void run(async () => saveAuditFile(log.data!))}
          >
            {t('下载所选日志', 'Download matching lines')}
          </Button>
        </Space>
      </Form>
      <LoadError lang={lang} request={log} />
      {!log.loading &&
        !log.error &&
        log.data &&
        (log.data.content ? (
          <pre
            style={{
              maxHeight: '50vh',
              overflow: 'auto',
              whiteSpace: 'pre-wrap',
              overflowWrap: 'anywhere',
            }}
          >
            {log.data.content}
          </pre>
        ) : (
          <Empty description={t('没有匹配的记录', 'No matching events')} />
        ))}
    </Modal>
  );
}

export default function LogFiles(props: FeatureProps) {
  const { client, lang } = props;
  const t = tr(lang);
  const [page, pageTo] = useState(1);
  const [query, filter] = useState<AuditFilesQuery>({});
  const [active, open] = useState<AuditLogFile>();
  const { run, busy } = useAction(lang);
  const rows = useLoad(
    () =>
      client.auditLogFiles({
        ...query,
        limit: pageSize,
        offset: (page - 1) * pageSize,
      }),
    JSON.stringify([page, query]),
    lang,
  );
  const status = (v: AuditLogFile) => (
    <Tag color={v.state === 'ready' ? 'success' : undefined}>
      {v.state === 'ready'
        ? t('磁盘及档案', 'Disk and archive')
        : v.state === 'purged'
        ? t('副本已清理', 'Copy cleaned')
        : t('仅档案', 'Archive only')}
    </Tag>
  );
  const actions = (v: AuditLogFile) => (
    <Space wrap>
      <Button type="link" onClick={() => open(v)}>
        {t('查看日志', 'View log')}
      </Button>
      {v.state === 'ready' && v.expired && rows.data?.mirroring && (
        <Popconfirm
          title={t('清理到期的磁盘副本？', 'Remove expired disk copy?')}
          description={t(
            '将保留档案和原始链。请先在个人中心完成身份复核。',
            'The archive and audit chain are kept. Verify your identity in Profile first.',
          )}
          onConfirm={() =>
            run(async () => {
              await client.cleanupAuditLog(v.id, { digest: v.digest });
              rows.reload();
            })
          }
        >
          <Button danger disabled={busy}>
            {t('清理副本', 'Clean copy')}
          </Button>
        </Popconfirm>
      )}
    </Space>
  );
  return (
    <>
      <Form
        layout="inline"
        onFinish={({ dates, name }) => {
          filter({
            from: dates?.[0].startOf('day').unix(),
            until: dates?.[1].add(1, 'day').startOf('day').unix(),
            name: name?.trim(),
          });
          pageTo(1);
          rows.reload();
        }}
      >
        <Space wrap>
          <Form.Item name="dates">
            <DatePicker.RangePicker style={{ maxWidth: '100%' }} />
          </Form.Item>
          <Form.Item name="name">
            <Input
              aria-label={t('完整文件名', 'Exact file name')}
              placeholder={t('完整文件名', 'Exact file name')}
              maxLength={80}
              allowClear
            />
          </Form.Item>
          <Button type="primary" htmlType="submit">
            {t('查找文件', 'Find files')}
          </Button>
        </Space>
      </Form>
      <p className="yk-muted">
        {t(
          '按归档日期检索经过签名校验的 JSONL 日志。新记录请先归档。',
          'Search signed JSONL logs by archive date. Archive new events first.',
        )}
        {rows.data &&
          !rows.data.mirroring &&
          t(
            '配置 AUDIT_LOG_DIR 后可在归档时同步创建磁盘副本。',
            ' Set AUDIT_LOG_DIR to mirror new archives to disk.',
          )}
      </p>
      <LoadError request={rows} lang={lang} />
      <Rows<AuditLogFile>
        lang={lang}
        page={page}
        onChange={pageTo}
        rows={rows.data?.items}
        total={rows.data?.total}
        loading={rows.loading}
        rowKey={(v) => v.id}
        columns={[
          { title: t('文件名', 'File name'), dataIndex: 'name' },
          { title: t('条数', 'Events'), dataIndex: 'lines' },
          {
            title: t('归档日期', 'Archived'),
            render: (_, v) => date(v.createdAt, lang),
          },
          {
            title: t('副本到期时间', 'Copy expires'),
            render: (_, v) => date(v.expiresAt, lang),
          },
          { title: t('状态', 'Status'), render: (_, v) => status(v) },
          { title: t('操作', 'Actions'), render: (_, v) => actions(v) },
        ]}
        compact={(v) => (
          <>
            <p>{v.name}</p>
            {status(v)} {date(v.createdAt, lang)}
            <div>{actions(v)}</div>
          </>
        )}
      />
      {active && (
        <Viewer {...props} file={active} close={() => open(undefined)} />
      )}
    </>
  );
}
