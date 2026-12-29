import { Form, Input, InputNumber, Modal, Select } from 'antd';
import type { JobItem, JobOverview, JobRouting } from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import { keyRules, tr, useAction } from '../../system/shared';

export default function Routing({ row, overview, lang, call, saved, close }: {
  row: JobItem;
  overview: JobOverview;
  lang: FeatureProps['lang'];
  call: FeatureProps['call'];
  saved(): void;
  close(): void;
}) {
  const t = tr(lang);
  const [form] = Form.useForm<JobRouting>();
  const { busy, run } = useAction(lang);
  const required = { required: true };
  return (
    <Modal open title={t('调整等待任务', 'Adjust queued job')} onCancel={close}
      confirmLoading={busy} onOk={() => form.submit()}>
      <Form layout="vertical" form={form} disabled={busy} initialValues={{
        queue: row.spec.queue, node: row.spec.node || undefined, priority: row.spec.priority, position: 'keep',
      }} onFinish={(v) => void run(async () => {
        await call('/v1/jobs/queue/' + row.id + '/routing', {
          ...v, node: v.node ?? '', revision: row.revision,
        }, 'PUT');
        saved();
      }, t('队列已更新', 'Queue updated'))}>
        <Form.Item name="queue" label={t('队列', 'Queue')} rules={[required, ...keyRules(lang)]}>
          <Input maxLength={63} />
        </Form.Item>
        <Form.Item name="priority" label={t('优先级（100 最高）', 'Priority (100 highest)')} rules={[required]}>
          <InputNumber precision={0} min={0} max={100} />
        </Form.Item>
        <Form.Item name="position" label={t('相同优先级内顺序', 'Order within priority')} rules={[required]}
          extra={t('仍遵循最早可执行时间、等待截止时间和计划并发上限。', 'Ready times, queue deadlines and per-schedule limits still apply.')}>
          <Select options={[
            { value: 'keep', label: t('保持顺序', 'Keep position') },
            { value: 'front', label: t('置于队首', 'Move to front') },
            { value: 'back', label: t('移至队尾', 'Move to back') },
          ]} />
        </Form.Item>
        <Form.Item name="node" label={t('首选执行节点', 'Preferred worker')}>
          <Select allowClear placeholder={t('自动分配', 'Automatic')}
            options={overview.nodes.map((n) => ({ value: n.id, label: n.id }))} />
        </Form.Item>
      </Form>
    </Modal>
  );
}
