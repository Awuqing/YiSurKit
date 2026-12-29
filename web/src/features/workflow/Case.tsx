import { useState } from 'react';
import {
  Alert,
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Tag,
  Timeline,
} from 'antd';
import {
  newKey,
  type WorkflowAction,
  type WorkflowStart,
} from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import {
  date,
  Identifier,
  LoadError,
  tr,
  useAction,
  useLoad,
  type Lang,
} from '../../system/shared';

export function labels(lang: Lang) {
  const t = tr(lang);
  const names: Record<string, string> = {
    todo: t('我的待办', 'To review'),
    done: t('我的已办', 'Reviewed'),
    started: t('我发起的', 'My requests'),
    cc: t('抄送', 'CC'),
    all: t('全部申请', 'All requests'),
    design: t('流程设计', 'Workflows'),
    pending: t('审批中', 'Pending'),
    approved: t('已通过', 'Approved'),
    rejected: t('已驳回', 'Rejected'),
    withdrawn: t('已撤回', 'Withdrawn'),
    approve: t('通过', 'Approve'),
    reject: t('驳回', 'Reject'),
    transfer: t('转交', 'Transfer'),
    withdraw: t('撤回', 'Withdraw'),
    remind: t('催办', 'Remind'),
    copied: t('已抄送', 'Copied'),
    queued: t('待轮转', 'Waiting'),
    closed: t('已结束', 'Closed'),
    transferred: t('已转交', 'Transferred'),
    submit: t('提交', 'Submit'),
    branch: t('条件分支', 'Branch'),
  };
  const text = (v: string) => (Object.hasOwn(names, v) ? names[v] : v);
  const status = (v: string) => (
    <Tag
      color={
        v === 'approved'
          ? 'green'
          : v === 'pending'
          ? 'blue'
          : v === 'rejected'
          ? 'red'
          : undefined
      }
    >
      {text(v)}
    </Tag>
  );
  return { text, status, t };
}

export function Application({
  client,
  lang,
  close,
  sent,
}: FeatureProps & { close: () => void; sent: () => void }) {
  const t = tr(lang);
  const [form] = Form.useForm<WorkflowStart>();
  const [event] = useState(newKey);
  const { run, busy } = useAction(lang);
  const flows = useLoad(
    () => client.workflowDesigns({ limit: 200 }),
    'available',
    lang,
  );
  const ready = !!flows.data?.items.length;
  return (
    <Modal
      open
      title={t('发起申请', 'New request')}
      onCancel={close}
      okText={t('提交申请', 'Submit request')}
      onOk={() => form.submit()}
      confirmLoading={busy}
      okButtonProps={{ disabled: !ready }}
    >
      <LoadError request={flows} lang={lang} />
      {flows.data && !ready && (
        <Alert
          type="info"
          title={t(
            '暂无可发起的流程，请联系管理员。',
            'No workflows are available. Contact an administrator.',
          )}
        />
      )}
      {ready && (
        <Form<WorkflowStart>
          form={form}
          layout="vertical"
          initialValues={{ key: flows.data!.items[0].key, amount: 0 }}
          onFinish={(v) =>
            void run(async () => {
              const flow = flows.data!.items.find((d) => d.key === v.key)!;
              await client.startWorkflow({
                ...v,
                eventId: event,
                version: flow.version,
              });
              sent();
            }, t('申请已提交', 'Submitted'))
          }
        >
          <Form.Item
            label={t('选择流程', 'Workflow')}
            name="key"
            rules={[{ required: true }]}
          >
            <Select
              options={flows.data!.items.map((d) => ({
                label: d.name + ' · v' + d.version,
                value: d.key,
              }))}
            />
          </Form.Item>
          <Form.Item
            label={t('申请主题', 'Request title')}
            name="title"
            rules={[{ required: true, whitespace: true }]}
          >
            <Input maxLength={160} />
          </Form.Item>
          <div className="yk-dialog-grid">
            <Form.Item
              label={t('申请分类', 'Category')}
              name="category"
              rules={[{ required: true, whitespace: true }]}
            >
              <Input maxLength={90} />
            </Form.Item>
            <Form.Item
              label={t('金额（分，无金额填 0）', 'Amount in cents, or 0')}
              name="amount"
              rules={[{ required: true }]}
            >
              <InputNumber
                min={0}
                max={Number.MAX_SAFE_INTEGER}
                precision={0}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </div>
          <Form.Item label={t('申请说明', 'Notes')} name="notes">
            <Input.TextArea rows={3} maxLength={2000} />
          </Form.Item>
          <Form.Item label={t('抄送用户编号', 'CC user IDs')} name="copies">
            <Select
              mode="tags"
              open={false}
              tokenSeparators={[',', ' ', '，']}
            />
          </Form.Item>
        </Form>
      )}
    </Modal>
  );
}

export function CaseDetail({
  can,
  client,
  lang,
  id,
  close,
  changed,
}: FeatureProps & { id: string; close: () => void; changed: () => void }) {
  const { t, text, status } = labels(lang);
  const { run, busy } = useAction(lang);
  const [action, choose] = useState('');
  const [form] = Form.useForm<WorkflowAction>();
  const query = useLoad(() => client.workflowDetail(id), id, lang);
  const info = query.data;
  const v = info?.case;
  const step = (key: string) =>
    info?.steps.find((s) => s.key === key)?.name ?? key;
  return (
    <Modal
      open
      width={660}
      title={v?.title ?? t('审批详情', 'Details')}
      onCancel={close}
      footer={null}
    >
      <LoadError request={query} lang={lang} />
      {info && v && (
        <>
          <div className="yk-toolbar">
            {status(v.state)}
            {v.name} · v{v.version}
            <Identifier value={v.id} lang={lang} />
          </div>
          <p>
            {v.applicant} · {v.category} · {v.amount} {t('分', 'cents')} ·{' '}
            {date(v.createdAt, lang)}
          </p>
          <p style={{ overflowWrap: 'anywhere', whiteSpace: 'pre-wrap' }}>
            {v.notes}
          </p>
          {v.jobId && (
            <p>
              {t('关联任务', 'Linked job')}{' '}
              <Identifier value={v.jobId} lang={lang} />
              {can('jobs.read') && (
                <Button
                  type="link"
                  href={'#/jobs?id=' + encodeURIComponent(v.jobId)}
                >
                  {t('查看任务详情', 'View job')}
                </Button>
              )}
            </p>
          )}
          <div className="yk-change">
            {info.participants.map((p) => (
              <div key={p.id + p.step}>
                {step(p.step)} {p.name} {status(p.state)}
              </div>
            ))}
          </div>
          <Timeline
            items={info.history.map((h) => ({
              content: (
                <>
                  <div>
                    {date(h.createdAt, lang)} · {h.name} · {step(h.step)}{' '}
                    {text(h.action)}{' '}
                    {h.action === 'branch'
                      ? step(h.recipient ?? '')
                      : h.recipient && (
                          <Identifier value={h.recipient} lang={lang} />
                        )}
                  </div>
                  {h.comment && (
                    <div
                      className="yk-muted"
                      style={{ overflowWrap: 'anywhere' }}
                    >
                      {h.comment}
                    </div>
                  )}
                </>
              ),
            }))}
          />
          <Space wrap>
            {info.actions.map((a) => (
              <Button
                type={a === 'approve' ? 'primary' : 'default'}
                danger={a === 'reject' || a === 'withdraw'}
                key={a}
                disabled={busy}
                onClick={() => {
                  form.resetFields();
                  choose(a);
                }}
              >
                {text(a)}
              </Button>
            ))}
          </Space>
          {action && (
            <Modal
              open
              title={text(action) + ' · ' + v.title}
              confirmLoading={busy}
              okText={t('确认', 'Confirm') + text(action)}
              onCancel={() => choose('')}
              onOk={() => form.submit()}
            >
              <Form<WorkflowAction>
                form={form}
                layout="vertical"
                onFinish={(input) =>
                  void run(async () => {
                    await client.actWorkflow(id, {
                      ...input,
                      revision: v.revision,
                      action,
                    });
                    changed();
                  }, t('审批记录已更新', 'Updated'))
                }
              >
                {['transfer', 'cc'].includes(action) && (
                  <Form.Item
                    name="userId"
                    label={t('接收人编号', 'Recipient user ID')}
                    rules={[{ required: true, whitespace: true }]}
                  >
                    <Input maxLength={128} />
                  </Form.Item>
                )}
                <Form.Item
                  label={t('处理意见', 'Comment')}
                  name="comment"
                  rules={[{ required: action === 'reject', whitespace: true }]}
                >
                  <Input.TextArea maxLength={512} rows={3} />
                </Form.Item>
              </Form>
            </Modal>
          )}
        </>
      )}
    </Modal>
  );
}
