import { useState } from 'react';
import {
  Alert,
  Button,
  Descriptions,
  Form,
  Input,
  InputNumber,
  Modal,
  Space,
  Switch,
  Tag,
} from 'antd';
import type {
  AuditArchive,
  AuditCheckpoint,
  AuditDownload,
  AuditPlan,
  AuditVerification,
} from '../../../../sdk/typescript/src';
import {
  date,
  Identifier,
  LoadError,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import type { FeatureProps } from '../shared';

export async function saveAuditFile(v: AuditDownload) {
  const data = new TextEncoder().encode(v.content);
  const raw = await crypto.subtle.digest('SHA-256', data);
  const hex = Array.from(new Uint8Array(raw), (n) =>
    n.toString(16).padStart(2, '0'),
  ).join('');
  if (hex !== v.digest || !/^audit-[0-9a-z-]+\.jsonl$/.test(v.name))
    throw new Error('digest');
  const a = document.createElement('a');
  const url = URL.createObjectURL(
    new Blob([data], { type: 'application/x-ndjson' }),
  );
  a.download = v.name;
  a.href = url;
  a.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export default function Archives({ client, lang }: FeatureProps) {
  const t = tr(lang);
  const { busy, run } = useAction(lang);
  const [page, changePage] = useState(1);
  const [edit, change] = useState<AuditPlan>();
  const [verify, show] = useState(false);
  const [report, display] = useState<AuditVerification>();
  const [planForm] = Form.useForm<AuditPlan>();
  const [checkpoint] = Form.useForm<AuditCheckpoint>();
  const config = useLoad(() => client.auditStatus(), 'audit', lang);
  const rows = useLoad(
    () =>
      client.auditArchives({ limit: pageSize, offset: (page - 1) * pageSize }),
    String(page),
    lang,
  );
  const info = config.data;
  const reasons: Record<string, string> = {
    head: t('记录数量或链尾校验失败。', 'Entry count or chain head mismatch.'),
    chain: t('记录内容或顺序异常。', 'Invalid record order or content.'),
    source: t(
      '原始访问日志或操作记录有变动。',
      'A source event changed or is missing.',
    ),
    archive: t(
      '档案内容或签名不匹配。',
      'Archive content or signature mismatch.',
    ),
    checkpoint: t(
      '外部校验点与当前记录不符。',
      'The external checkpoint does not match.',
    ),
  };
  const download = (v: AuditArchive) => (
    <Button
      type="link"
      disabled={busy}
      onClick={() =>
        void run(async () => saveAuditFile(await client.downloadAudit(v.id)))
      }
    >
      {t('下载档案', 'Download')}
    </Button>
  );
  return (
    <>
      <LoadError lang={lang} request={config} />
      {info && (
        <>
          <div className="yk-toolbar">
            <span>
              {t('已归档', 'Archived')} {info.archived} / {info.latest.sequence}
            </span>
            <Button
              className="yk-end"
              onClick={() => {
                config.reload();
                rows.reload();
              }}
            >
              {t('刷新', 'Refresh')}
            </Button>
            <Button disabled={busy} onClick={() => change(info.plan)}>
              {t('归档设置', 'Retention')}
            </Button>
            <Button
              disabled={busy}
              onClick={() => {
                checkpoint.resetFields();
                show(true);
              }}
            >
              {t('完整性校验', 'Verify integrity')}
            </Button>
            <Button
              type="primary"
              disabled={busy}
              onClick={() =>
                void run(async () => {
                  await client.archiveAudit();
                  changePage(1);
                  config.reload();
                  rows.reload();
                }, t('归档已完成', 'Archive complete'))
              }
            >
              {t('立即归档', 'Archive now')}
            </Button>
          </div>
          {!!info.dropped && (
            <Alert
              type="error"
              showIcon
              title={
                t('网关未保存的访问记录', 'Access events omitted by gateway') +
                ' · ' +
                info.dropped
              }
            />
          )}
          {!!info.expired && (
            <Alert
              type="warning"
              title={
                String(info.expired) +
                t(
                  ' 份档案到期，请人工复核留存要求。',
                  ' expired archives are due for retention review.',
                )
              }
            />
          )}
          <Descriptions
            size="small"
            column={{ xs: 1, md: 2 }}
            items={[
              {
                key: 'auto',
                label: t('下次归档', 'Next archive'),
                children: info.plan.enabled
                  ? date(info.nextAt, lang)
                  : t('手动', 'Manual'),
              },
              {
                key: 'expire',
                label: t('建议保留', 'Retention'),
                children: info.plan.retainDays + t(' 天', ' days'),
              },
              {
                key: 'key',
                label: t('认证密钥', 'Signing key'),
                children: info.separateKey
                  ? t('独立密钥', 'Dedicated key')
                  : t('站点密钥派生', 'Derived from site key'),
              },
              {
                key: 'proof',
                label: t('当前校验点', 'Checkpoint'),
                children: (
                  <Space size={4}>
                    #{info.latest.sequence}
                    <Identifier value={info.latest.proof} lang={lang} />
                  </Space>
                ),
              },
            ]}
          />
          <p className="yk-muted">
            {t(
              '将校验点的序号和校验值保存在独立位置，可用于检查历史是否被整体回退。每批最多归档 200 条脱敏记录。',
              'Store the checkpoint number and proof separately to detect rollbacks. Each archive contains up to 200 redacted entries.',
            )}
          </p>
        </>
      )}
      {report && (
        <Alert
          type={report.valid ? 'success' : 'error'}
          showIcon
          title={
            report.valid
              ? t('完整性校验通过', 'Integrity verified')
              : reasons[report.reason] || t('校验失败', 'Verification failed')
          }
          description={
            report.checked +
            t(' 条记录 · ', ' events · ') +
            report.archives +
            t(' 份档案', ' archives')
          }
        />
      )}
      <LoadError lang={lang} request={rows} />
      <Rows<AuditArchive>
        lang={lang}
        rowKey={(v) => v.id}
        page={page}
        onChange={changePage}
        rows={rows.data?.items}
        total={rows.data?.total}
        loading={rows.loading}
        columns={[
          {
            title: t('归档范围', 'Sequence range'),
            render: (_, v) => '#' + v.first + ' – #' + v.last,
          },
          {
            title: t('归档时间', 'Archived'),
            render: (_, v) => date(v.createdAt, lang),
          },
          {
            title: t('建议保留至', 'Review after'),
            render: (_, v) => date(v.expiresAt, lang),
          },
          {
            title: 'SHA-256',
            render: (_, v) => <Identifier lang={lang} value={v.digest} />,
          },
          {
            title: t('认证签名', 'Authentication tag'),
            render: (_, v) => <Identifier lang={lang} value={v.signature} />,
          },
          { title: t('操作', 'Action'), render: (_, v) => download(v) },
        ]}
        compact={(v) => (
          <>
            <div className="yk-split">
              <Tag>
                #{v.first} – #{v.last}
              </Tag>
              {date(v.createdAt, lang)}
            </div>
            <div>
              SHA-256 <Identifier value={v.digest} lang={lang} />
            </div>
            {download(v)}
          </>
        )}
      />
      {edit && (
        <Modal
          open
          title={t('归档设置', 'Retention')}
          onCancel={() => change(undefined)}
          onOk={() => planForm.submit()}
          confirmLoading={busy}
          okText={t('保存设置', 'Save')}
        >
          <Form
            form={planForm}
            layout="vertical"
            initialValues={edit}
            onFinish={(v) =>
              void run(async () => {
                await client.saveAuditPlan({ ...edit, ...v });
                change(undefined);
                config.reload();
              }, t('归档设置已保存', 'Settings saved'))
            }
          >
            <Form.Item
              name="enabled"
              label={t('每天自动归档', 'Archive daily')}
              valuePropName="checked"
            >
              <Switch />
            </Form.Item>
            <Form.Item
              name="retainDays"
              label={t('建议保留天数', 'Review after (days)')}
              rules={[{ required: true }]}
            >
              <InputNumber min={1} max={3650} precision={0} />
            </Form.Item>
            <span className="yk-muted">
              {t(
                '到期只作提示，保留原始记录与档案。',
                'Expired items are marked for review. Source records and archives stay intact.',
              )}
            </span>
          </Form>
        </Modal>
      )}
      {verify && (
        <Modal
          open
          title={t('完整性校验', 'Verify integrity')}
          onCancel={() => show(false)}
          onOk={() => checkpoint.submit()}
          okText={t('开始校验', 'Verify')}
          confirmLoading={busy}
        >
          <p>
            {t(
              '默认校验全部增强审计记录、对应来源日志及归档。可另外填写此前独立保存的一组校验点。',
              'Verify all enhanced audit events, their source logs and archives. Add a previously saved checkpoint to check for rollback.',
            )}
          </p>
          <Form
            form={checkpoint}
            layout="vertical"
            onFinish={(v) =>
              void run(async () => {
                const result = await client.verifyAudit({
                  sequence: v.sequence || 0,
                  proof: v.proof?.trim() || '',
                });
                display(result);
                show(false);
                config.reload();
              })
            }
          >
            <Form.Item
              name="sequence"
              label={t('历史序号', 'Previous sequence')}
            >
              <InputNumber min={1} precision={0} />
            </Form.Item>
            <Form.Item name="proof" label={t('历史校验值', 'Previous proof')}>
              <Input autoComplete="off" maxLength={64} />
            </Form.Item>
          </Form>
        </Modal>
      )}
    </>
  );
}
