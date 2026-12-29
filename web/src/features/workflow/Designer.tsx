import { useId, useState } from 'react';
import {
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Switch,
} from 'antd';
import type {
  WorkflowDesign,
  WorkflowStep,
} from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import { tr, useAction, type Lang } from '../../system/shared';

function diagram(steps: WorkflowStep[]) {
  const depth = new Map<string, number>();
  const queue = steps.length ? [steps[0].key] : [];
  depth.set(queue[0], 0);
  while (queue.length) {
    const key = queue.shift()!;
    const item = steps.find((v) => v.key === key);
    for (const to of [item?.match, item?.next]) {
      if (!to || depth.has(to)) continue;
      depth.set(to, depth.get(key)! + 1);
      queue.push(to);
    }
  }
  const known = Math.max(...depth.values(), 0);
  const ranks = steps.map((s, i) => depth.get(s.key) ?? known + i + 1);
  const width = Math.max(
    300,
    ...ranks.map((n) => ranks.filter((d) => d === n).length * 185),
  );
  const positions = steps.map((s, i) => {
    const row = ranks[i];
    const size = ranks.filter((r) => r === row).length;
    const col = ranks.slice(0, i).filter((r) => r === row).length;
    return {
      ...s,
      x: width / 2 + (col - (size - 1) / 2) * 185,
      y: row * 98 + 35,
    };
  });
  return { width, height: Math.max(...ranks, 0) * 98 + 73, positions };
}
function MapView({
  steps,
  selected,
  choose,
  lang,
}: {
  steps: WorkflowStep[];
  selected: number;
  choose: (i: number) => void;
  lang: Lang;
}) {
  const t = tr(lang);
  const arrow = useId().replaceAll(':', '');
  const { width, height, positions } = diagram(steps);
  return (
    <div style={{ overflow: 'auto', maxHeight: 290, marginBottom: 12 }}>
      <svg
        width={width}
        height={height}
        style={{ display: 'block', margin: '0 auto' }}
        aria-label={t('流程节点连接图', 'Workflow diagram')}
      >
        <defs>
          <marker
            id={arrow}
            markerWidth="6"
            markerHeight="6"
            refX="5"
            refY="3"
            orient="auto"
          >
            <path d="M0 0L6 3L0 6Z" fill="#5c6677" />
          </marker>
        </defs>
        {positions.map((v) =>
          [v.next, v.match].map((key, j) => {
            const end = positions.find((d) => d.key === key);
            if (!end) return null;
            const y = v.y + 21,
              dy = end.y - 22,
              mid = (y + dy) / 2;
            return (
              <g key={v.key + j}>
                <path
                  d={
                    'M' + v.x + ' ' + y + ' V' + mid + ' H' + end.x + ' V' + dy
                  }
                  fill="none"
                  stroke="#5c6677"
                  strokeWidth={1.4}
                  markerEnd={'url(#' + arrow + ')'}
                />
                {v.mode === 'branch' && (
                  <text
                    x={(v.x + end.x) / 2}
                    y={mid - 5}
                    textAnchor="middle"
                    fill="#5c6677"
                    fontSize="12"
                  >
                    {j === 1 ? t('符合', 'Yes') : t('其余', 'No')}
                  </text>
                )}
              </g>
            );
          }),
        )}
        {positions.map((node, i) => (
          <g
            key={node.key}
            transform={'translate(' + node.x + ' ' + node.y + ')'}
            role="button"
            tabIndex={0}
            aria-label={node.name}
            onClick={() => choose(i)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                choose(i);
              }
            }}
            style={{ cursor: 'pointer' }}
          >
            <rect
              x={-83}
              y={-20}
              width={166}
              height={40}
              rx={2}
              stroke={selected === i ? '#0052d9' : '#c9cdd4'}
              fill={selected === i ? '#edf4ff' : '#fff'}
            />
            <text
              textAnchor="middle"
              y={5}
              fill={selected === i ? '#0052d9' : '#202733'}
              fontSize={13}
            >
              {i + 1} · {(node.name || node.key).slice(0, 10)}
            </text>
          </g>
        ))}
      </svg>
    </div>
  );
}

export default function Designer({
  client,
  session,
  lang,
  design,
  close,
  saved,
}: FeatureProps & {
  design: WorkflowDesign;
  close: () => void;
  saved: () => void;
}) {
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const [form] = Form.useForm<WorkflowDesign>();
  const [active, choose] = useState(0);
  const nodes: WorkflowStep[] =
    Form.useWatch('steps', { form, preserve: true }) ?? design.steps;
  const selected = Math.min(active, nodes.length - 1);
  const node = nodes[selected];
  const targetOptions = nodes
    .filter((n) => n.key !== node?.key)
    .map((n) => ({ value: n.key, label: n.name + ' · ' + n.key }));
  const changeNodes = (steps: WorkflowStep[], index: number) => {
    form.setFieldValue('steps', steps);
    choose(index);
  };
  const add = (branch: boolean) => {
    let seq = 1;
    const key = () => {
      while (nodes.some((n) => n.key === 'step' + seq)) seq++;
      return 'step' + seq++;
    };
    const approval = (key: string): WorkflowStep => ({
      key,
      name: t('审批', 'Review'),
      mode: 'any',
      assignee: 'role',
      targets: ['admin'],
      next: node.next,
    });
    const next = nodes.map((v) => ({ ...v }));
    const id = key();
    next[selected].next = id;
    if (!branch) {
      next.push(approval(id));
    } else {
      const yes = key(),
        no = key();
      next.push(
        {
          key: id,
          name: t('条件分支', 'Decision'),
          mode: 'branch',
          condition: 'amount_ge',
          threshold: 10000,
          next: no,
          match: yes,
        },
        approval(yes),
        approval(no),
      );
      next[next.length - 2].name = t('条件符合时审批', 'If true');
      next[next.length - 1].name = t('其他申请审批', 'Otherwise');
    }
    changeNodes(next, nodes.length);
  };
  const remove = () => {
    const keep = nodes
      .filter((_, i) => i !== selected)
      .map((n) => ({
        ...n,
        next: n.next === node.key ? node.next : n.next,
        match: n.match === node.key ? node.next : n.match,
      }));
    changeNodes(keep, 0);
  };
  const modes = [
    { value: 'any', label: t('或签', 'Any one') },
    { value: 'all', label: t('会签', 'All') },
    { value: 'sequence', label: t('依次审批', 'Sequential') },
    { value: 'branch', label: t('条件分支', 'Branch') },
  ];

  const save = (values: WorkflowDesign) =>
    void run(async () => {
      const steps = values.steps.map((n) => {
        const base = {
          key: n.key,
          name: n.name,
          mode: n.mode,
          next: n.next || '',
        };
        if (n.mode === 'branch')
          return {
            ...base,
            match: n.match,
            condition: n.condition,
            ...(n.condition === 'category'
              ? { category: n.category }
              : { threshold: n.threshold }),
          };
        return {
          ...base,
          assignee: n.assignee,
          targets: n.assignee === 'leader' ? undefined : n.targets,
        };
      });
      await client.saveWorkflowDesign({
        ...values,
        steps,
        enabled: false,
        revision: design.revision,
        version: design.version,
      });
      saved();
    }, t('流程已保存', 'Workflow saved'));
  return (
    <Modal
      width={810}
      open
      onCancel={close}
      title={
        design.key
          ? t('编辑流程', 'Edit workflow')
          : t('新建流程', 'New workflow')
      }
      okText={t('保存流程', 'Save workflow')}
      onOk={() => form.submit()}
      confirmLoading={busy}
    >
      <Form<WorkflowDesign>
        layout="vertical"
        form={form}
        initialValues={design}
        onFinish={save}
        onFinishFailed={(v) => {
          const key = v.errorFields[0]?.name;
          if (key?.[0] === 'steps' && typeof key[1] === 'number')
            choose(key[1]);
        }}
      >
        <div className="yk-dialog-grid">
          <Form.Item
            label={t('流程标识', 'Workflow key')}
            name="key"
            rules={[{ required: true, pattern: /^[a-z][a-z0-9_-]{0,62}$/ }]}
          >
            <Input placeholder="expense" disabled={!!design.key} />
          </Form.Item>
          <Form.Item
            label={t('流程名称', 'Workflow name')}
            name="name"
            rules={[{ required: true, whitespace: true }]}
          >
            <Input maxLength={120} />
          </Form.Item>
        </div>
        <Form.Item
          label={t('允许发起的角色标识', 'Allowed starter roles')}
          name="starterRoles"
        >
          <Select
            mode="tags"
            open={false}
            tokenSeparators={[' ', ',', '，']}
            placeholder={t(
              '留空允许所有登录用户',
              'All signed-in users by default',
            )}
          />
        </Form.Item>
        <p className="yk-change">
          {t(
            '从第一个节点开始，点击图中的节点配置审批方式和后续连接。审批人不能是申请人。',
            'Start at node 1. Select nodes to edit decisions and connections. Applicants cannot approve their own requests.',
          )}
        </p>
        <MapView
          steps={nodes}
          selected={selected}
          choose={choose}
          lang={lang}
        />
        <div className="yk-toolbar">
          <Select
            aria-label={t('选中节点', 'Selected step')}
            value={selected}
            options={nodes.map((v, i) => ({
              value: i,
              label: i + 1 + ' · ' + v.name,
            }))}
            onChange={choose}
          />
          <Button onClick={() => add(false)} disabled={nodes.length >= 32}>
            {t('添加审批节点', 'Add review')}
          </Button>
          <Button onClick={() => add(true)} disabled={nodes.length > 29}>
            {t('添加条件分支', 'Add branch')}
          </Button>
          <Button danger disabled={selected === 0} onClick={remove}>
            {t('删除节点', 'Remove step')}
          </Button>
        </div>
        <Form.List name="steps">
          {(fields) => (
            <>
              {fields.map(({ key, name }) => {
                const n = nodes[name];
                if (!n) return null;
                const branch = n.mode === 'branch';
                const required = [{ required: true }];
                return (
                  <div key={key} hidden={name !== selected}>
                    <div className="yk-dialog-grid">
                      <Form.Item name={[name, 'key']} hidden>
                        <Input />
                      </Form.Item>
                      <Form.Item
                        label={t('节点名称', 'Step name')}
                        name={[name, 'name']}
                        rules={[{ required: true, whitespace: true }]}
                      >
                        <Input maxLength={120} />
                      </Form.Item>
                      <Form.Item
                        label={t('审批方式', 'Approval mode')}
                        name={[name, 'mode']}
                        rules={required}
                      >
                        <Select options={modes} />
                      </Form.Item>
                      {branch ? (
                        <>
                          <Form.Item
                            label={t('条件类型', 'Condition')}
                            name={[name, 'condition']}
                            rules={required}
                          >
                            <Select
                              options={[
                                {
                                  value: 'amount_ge',
                                  label: t('金额大于等于', 'Amount at least'),
                                },
                                {
                                  value: 'category',
                                  label: t('分类等于', 'Category equals'),
                                },
                              ]}
                            />
                          </Form.Item>
                          {n.condition === 'category' ? (
                            <Form.Item
                              label={t('匹配分类', 'Category')}
                              name={[name, 'category']}
                              rules={required}
                            >
                              <Input maxLength={90} />
                            </Form.Item>
                          ) : (
                            <Form.Item
                              label={t('金额门槛（分）', 'Minimum in cents')}
                              name={[name, 'threshold']}
                              rules={required}
                            >
                              <InputNumber
                                min={0}
                                max={Number.MAX_SAFE_INTEGER}
                                precision={0}
                              />
                            </Form.Item>
                          )}
                          <Form.Item
                            label={t('条件满足时转到', 'When true')}
                            name={[name, 'match']}
                            rules={required}
                          >
                            <Select options={targetOptions} />
                          </Form.Item>
                        </>
                      ) : (
                        <>
                          <Form.Item
                            label={t('审批人类型', 'Approver type')}
                            name={[name, 'assignee']}
                            rules={required}
                          >
                            <Select
                              options={[
                                {
                                  value: 'user',
                                  label: t('指定用户', 'Users'),
                                },
                                {
                                  value: 'role',
                                  label: t('指定角色', 'Roles'),
                                },
                                {
                                  value: 'leader',
                                  label: t(
                                    '申请人部门负责人',
                                    'Department lead',
                                  ),
                                },
                              ]}
                            />
                          </Form.Item>
                          {n.assignee !== 'leader' && (
                            <Form.Item
                              label={
                                n.assignee === 'role'
                                  ? t('审批角色标识', 'Role keys')
                                  : t('审批用户编号', 'User IDs')
                              }
                              name={[name, 'targets']}
                              rules={required}
                            >
                              <Select
                                open={false}
                                mode="tags"
                                tokenSeparators={[' ', ',', '，']}
                              />
                            </Form.Item>
                          )}
                        </>
                      )}
                      <Form.Item
                        label={
                          branch
                            ? t('其余情况转到', 'Otherwise')
                            : t('通过后转到', 'If approved')
                        }
                        name={[name, 'next']}
                        rules={branch ? required : []}
                      >
                        <Select
                          placeholder={t('结束流程', 'Finish')}
                          allowClear={!branch}
                          options={targetOptions}
                        />
                      </Form.Item>
                    </div>
                  </div>
                );
              })}
            </>
          )}
        </Form.List>
        {session.owner && (
          <details className="yk-extra">
            <summary>
              {t('通过后触发已注册任务', 'Run a registered job after approval')}
            </summary>
            <Form.Item
              label={t('任务方法标识', 'Registered method key')}
              name="jobMethod"
            >
              <Input placeholder="system_summary" />
            </Form.Item>
            <Form.Item
              label={t('固定 JSON 参数', 'Fixed JSON arguments')}
              name="jobArguments"
            >
              <Input.TextArea rows={2} placeholder="{}" />
            </Form.Item>
          </details>
        )}
        <Form.Item
          label={t(
            '保存后发布（关闭则保存草稿）',
            'Publish on save (off saves a draft)',
          )}
          name="published"
          valuePropName="checked"
        >
          <Switch />
        </Form.Item>
      </Form>
    </Modal>
  );
}
