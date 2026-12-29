import {
  Alert,
  Button,
  Flex,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Progress,
  Select,
  Space,
  Spin,
  Table,
  Tabs,
  Tag,
  Typography,
  theme,
} from 'antd';
import { useEffect, useRef, useState } from 'react';
import type { OxsNode, OxsQuota, OxsRule, OxsStatus } from '../../../../sdk/typescript/src';
import { bytes } from '../../resources/shared';
import { LoadError, tr, useAction, useLoad } from '../../system/shared';
import type { FeatureProps } from '../shared';
import { Media } from './Media';
import './oxs.css';

export { FilePicker } from './Media';

const providers: Record<string, string> = {
  local: '本地磁盘',
  minio: 'MinIO',
  qiniu: '七牛 Kodo',
  oss: '阿里云 OSS',
  cos: '腾讯云 COS',
  obs: '华为云 OBS',
  s3: 'AWS S3',
  r2: 'Cloudflare R2',
};
const ascii = /^[a-z][a-z0-9_]{0,31}$/;
const MiB = 1024 ** 2;
const units = (size?: number) => (size ? size / MiB : undefined);
const amount = (n?: number) => (n ? Math.round(n * MiB) : 0);

export default function Storage(props: FeatureProps) {
  return (
    <section className="yk-oxs">
      {props.page === 'oxs_media' ? <Media {...props} /> : <Settings {...props} />}
    </section>
  );
}

function Settings(props: FeatureProps) {
  const { client, lang } = props;
  const request = useLoad(() => client.oxsStatus(), 'storage', lang);
  if (request.error) return <LoadError request={request} lang={lang} />;
  if (!request.data) return <Spin />;
  return <Editor {...props} status={request.data} refresh={request.reload} />;
}

type Dialog = { kind: 'nodes' | 'rules' | 'quotas'; index: number };
type RowFields = OxsRule & OxsNode & OxsQuota;
function Editor({
  client,
  lang,
  status,
  refresh,
}: FeatureProps & { status: OxsStatus; refresh: () => void }) {
  const t = tr(lang);
  const [config, change] = useState(status.policy);
  const [dialog, edit] = useState<Dialog>();
  const [form] = Form.useForm<RowFields>();
  const driver = Form.useWatch('driver', form);
  const kind = Form.useWatch('kind', form);
  const credential = Form.useWatch('connection', form);
  const [checks, setChecks] = useState<Record<string, string>>({});
  const [source, setSource] = useState<string>();
  const [target, setTarget] = useState<string>();
  const [remaining, setRemaining] = useState<number>();
  const [total, setTotal] = useState(0);
  const [tab, setTab] = useState('nodes');
  const [moving, setMoving] = useState(false);
  const paused = useRef(false);
  useEffect(
    () => () => {
      paused.current = true;
    },
    [],
  );
  const task = useAction(lang);
  const changed = JSON.stringify(config) !== JSON.stringify(status.policy);
  const list = [{ alias: 'default', driver: status.driver }, ...config.nodes] as OxsNode[];
  const options = list.map((n) => ({
    value: n.alias,
    label: n.alias === 'default' ? t('主机默认存储', 'Host default') : n.alias,
  }));
  const title = {
    nodes: t('存储节点', 'Storage node'),
    rules: t('路由规则', 'Routing rule'),
    quotas: t('使用配额', 'Quota'),
  };
  const quotaNames: Record<string, string> = {
    tenant: t('当前站点', 'Current site'),
    unit: t('部门', 'Department'),
    user: t('用户', 'User'),
  };
  function open(kind: Dialog['kind'], index = -1) {
    const existing = config[kind][index] as RowFields | undefined;
    edit({ kind, index });
    form.resetFields();
    form.setFieldsValue({
      driver: 'local',
      node: 'default',
      kind: 'user',
      ...existing,
      capacity: units(existing?.capacity),
      maxUpload: units(existing?.maxUpload),
      minBytes: units(existing?.minBytes),
      maxBytes: units(existing?.maxBytes),
    });
  }
  function apply(v: RowFields) {
    if (!dialog) return;
    const { kind, index } = dialog;
    const set = <T,>(rows: T[], value: T) =>
      index < 0 ? [...rows, value] : rows.map((row, i) => (i === index ? value : row));
    if (kind === 'nodes') {
      if (list.some((n, i) => n.alias === v.alias && i !== index + 1) || v.alias === 'default') {
        form.setFields([{ name: 'alias', errors: [t('节点标识重复', 'Duplicate node alias')] }]);
        return;
      }
      const n: OxsNode = { alias: v.alias, driver: v.driver, capacity: amount(v.capacity) };
      if (n.driver !== 'local')
        Object.assign(n, {
          bucket: v.bucket,
          region: n.driver === 'r2' ? 'auto' : v.region,
          connection: v.connection,
        });
      change({ ...config, nodes: set(config.nodes, n) });
    } else if (kind === 'rules') {
      change({
        ...config,
        rules: set(config.rules, {
          node: v.node,
          media: v.media?.trim(),
          module: v.module?.trim(),
          tenant: status.tenant,
          minBytes: amount(v.minBytes),
          maxBytes: amount(v.maxBytes),
        }),
      });
    } else {
      change({
        ...config,
        quotas: set(config.quotas, {
          kind: v.kind,
          subject: v.kind === 'tenant' ? status.tenant ?? '' : v.subject,
          capacity: amount(v.capacity),
          maxUpload: amount(v.maxUpload),
        }),
      });
    }
    edit(undefined);
  }
  function actions(kind: Dialog['kind'], i: number) {
    return (
      <Space size="small">
        <Button size="small" onClick={() => open(kind, i)}>
          {t('编辑', 'Edit')}
        </Button>
        <Button
          size="small"
          danger
          onClick={() => change({ ...config, [kind]: config[kind].filter((_, j) => j !== i) })}
        >
          {t('移除', 'Remove')}
        </Button>
      </Space>
    );
  }
  function probe(alias: string) {
    void task.run(async () => {
      const r = await client.oxsProbe(alias);
      const names: Record<string, string> = {
        ok: t('读写正常', 'Healthy'),
        connect: t('配置错误', 'Configuration error'),
        write: t('写入失败', 'Write failed'),
        read: t('读取失败', 'Read failed'),
        verify: t('校验失败', 'Checksum failed'),
        delete: t('清理失败', 'Cleanup failed'),
      };
      setChecks((prev) => ({ ...prev, [alias]: names[r.stage] + ' · ' + r.elapsed + ' ms' }));
    });
  }
  function migrate() {
    if (!source || !target || source === target) return;
    setMoving(true);
    paused.current = false;
    setTotal(status.space.find((s) => s.node === source)?.files ?? 0);
    void task.run(async () => {
      try {
        while (!paused.current) {
          const result = await client.oxsMigrate({ source, target, revision: config.revision });
          setRemaining(result.remaining);
          if (!result.remaining) break;
        }
      } finally {
        setMoving(false);
      }
    });
  }
  const toolbar = (kind: Dialog['kind']) => (
    <Button onClick={() => open(kind)}>{t('新增', 'Add') + ' ' + title[kind]}</Button>
  );
  const nodePanel = (
    <>
      <Flex gap="small" align="center" wrap>
        {t('默认节点', 'Default node')}
        <Select
          aria-label={t('默认节点', 'Default node')}
          className="oxs-select"
          value={config.default}
          options={options}
          onChange={(v) => change({ ...config, default: v })}
        />
        {toolbar('nodes')}
      </Flex>
      <Table
        rowKey="alias"
        pagination={false}
        size="small"
        dataSource={list}
        scroll={{ x: 720 }}
        columns={[
          {
            title: t('节点 / 服务', 'Node / Provider'),
            render: (_, n) => (
              <>
                {n.alias} {n.alias === config.default && <Tag color="blue">{t('默认', 'Default')}</Tag>}
                <br />
                <Typography.Text type="secondary">
                  {n.driver === 'local' ? t('本地磁盘', 'Local disk') : providers[n.driver] ?? n.driver}
                </Typography.Text>
              </>
            ),
          },
          {
            title: t('存储桶 / 连接别名', 'Bucket / Connection'),
            render: (_, n) =>
              n.bucket ? (
                <>
                  {n.bucket}
                  <br />
                  {n.connection} · {n.region || '—'}
                </>
              ) : (
                '—'
              ),
          },
          {
            title: t('文件 / 逻辑用量', 'Files / Logical size'),
            render: (_, n) => {
              const s = status.space.find((x) => x.node === n.alias);
              return (s?.files || 0) + ' · ' + bytes(s?.bytes || 0);
            },
          },
          {
            title: t('实体用量 / 上限', 'Stored / Limit'),
            render: (_, n) => {
              const s = status.space.find((x) => x.node === n.alias);
              return (
                <>
                  {bytes(s?.physical || 0)} / {n.capacity ? bytes(n.capacity) : '—'}
                  {s?.freeDisk !== undefined && s.freeDisk >= 0 && (
                    <div>
                      {t('磁盘可用 ', 'Disk free ')}
                      {bytes(s.freeDisk)}
                    </div>
                  )}
                </>
              );
            },
          },
          {
            title: t('健康检查', 'Health check'),
            render: (_, n) => (
              <>
                <Button size="small" disabled={task.busy || changed} onClick={() => probe(n.alias)}>
                  {t('检测', 'Probe')}
                </Button>{' '}
                {checks[n.alias]}
              </>
            ),
          },
          {
            title: t('操作', 'Actions'),
            render: (_, n, i) => (i > 0 ? actions('nodes', i - 1) : t('跟随启动配置', 'Host settings')),
          },
        ]}
      />
      <Typography.Text type="secondary">
        {t(
          '切换默认节点只影响新上传。检测会写入、读取、校验并清理一个随机小对象。',
          'Changing the default affects new uploads. A probe writes, reads, verifies and removes a test object.',
        )}
      </Typography.Text>
      <Typography.Text type="secondary">
        {status.scanner
          ? t(
              '已配置本机恶意文件扫描。扫描中断时暂停发布。',
              'Local malware checks are required before publishing.',
            )
          : t(
              '仅检查文件类型和内容签名。可在服务端配置 ClamAV 扫描。',
              'Type and signature checks only. Configure ClamAV on the server for malware checks.',
            )}
      </Typography.Text>
    </>
  );
  const rulesPanel = (
    <>
      <Flex gap="small" wrap align="center">
        {toolbar('rules')}
        <Typography.Text type="secondary">
          {t(
            '从上到下采用第一条匹配规则。留空表示不限。',
            'First match wins. Leave filters blank for any value.',
          )}
        </Typography.Text>
      </Flex>
      <Table
        rowKey="key"
        dataSource={config.rules.map((v, i) => ({ ...v, key: i }))}
        pagination={false}
        size="small"
        scroll={{ x: 630 }}
        columns={[
          {
            title: t('顺序', 'Order'),
            render: (_, row, i) => (
              <Button
                size="small"
                disabled={!i}
                onClick={() => {
                  const rules = config.rules.slice();
                  rules.splice(i, 1);
                  rules.splice(i - 1, 0, row);
                  change({ ...config, rules });
                }}
              >
                {i + 1} ↑
              </Button>
            ),
          },
          {
            title: t('模块 / 类型', 'Module / MIME'),
            render: (_, r) => (r.module || '*') + ' · ' + (r.media || '*'),
          },
          {
            title: t('范围', 'Size'),
            render: (_, r) => bytes(r.minBytes || 0) + ' – ' + (r.maxBytes ? bytes(r.maxBytes) : '∞'),
          },
          { title: t('目标节点', 'Target'), dataIndex: 'node' },
          { title: t('操作', 'Actions'), render: (_, __, i) => actions('rules', i) },
        ]}
      />
      <Flex gap="small" wrap align="center">
        {toolbar('quotas')}
        {t('回收站保留天数，0 表示不自动清理', 'Trash retention days, 0 disables automatic cleanup')}
        <InputNumber
          min={0}
          max={3650}
          precision={0}
          value={config.trashDays || 0}
          onChange={(n) => change({ ...config, trashDays: n ?? 0 })}
        />
      </Flex>
      <Flex gap="small" wrap align="center">
        {t(
          '未引用临时文件移到回收站的天数，0 表示关闭',
          'Days before moving unused temporary files to trash, 0 disables',
        )}
        <InputNumber
          aria-label={t('临时文件保留天数', 'Temporary retention days')}
          min={0}
          max={3650}
          precision={0}
          value={config.temporaryDays ?? 0}
          onChange={(n) => change({ ...config, temporaryDays: n ?? 0 })}
        />
      </Flex>
      <Table
        rowKey={(q) => q.kind + q.subject}
        dataSource={config.quotas}
        pagination={false}
        size="small"
        scroll={{ x: 570 }}
        columns={[
          { title: t('配额对象', 'Subject'), render: (_, q) => quotaNames[q.kind] + ' ' + q.subject },
          { title: t('总容量', 'Quota'), render: (_, q) => bytes(q.capacity) },
          { title: t('单文件上限', 'File limit'), render: (_, q) => bytes(q.maxUpload || 128 * MiB) },
          { title: t('操作', 'Actions'), render: (_, __, i) => actions('quotas', i) },
        ]}
      />
    </>
  );
  const migration = (
    <>
      <Typography.Text>
        {t(
          '迁移包含回收站和历史版本。逐个校验后切换，旧副本由清理任务回收。暂停或失败后重新执行会继续处理未迁移的内容。',
          'Migration includes trash and previous versions. Each object is verified before switching. Cleanup removes old copies. Restart to continue after an interruption.',
        )}
      </Typography.Text>
      <Flex gap="small" align="center" wrap>
        <Select
          className="oxs-select"
          placeholder={t('来源节点', 'Source')}
          disabled={moving}
          options={options}
          value={source}
          onChange={(v) => {
            setSource(v);
            setRemaining(undefined);
          }}
        />
        <Select
          className="oxs-select"
          placeholder={t('迁移至', 'Destination')}
          disabled={moving}
          options={options.filter((n) => n.value !== source)}
          value={target}
          onChange={setTarget}
        />
        {moving ? (
          <Button
            onClick={() => {
              paused.current = true;
            }}
          >
            {t('暂停', 'Pause')}
          </Button>
        ) : (
          <Popconfirm
            title={t('确认校验并迁移这些文件？', 'Verify and migrate these objects?')}
            onConfirm={migrate}
            disabled={changed || !source || !target || source === target}
          >
            <Button disabled={changed || !source || !target || source === target}>
              {remaining ? t('继续迁移', 'Resume') : t('开始迁移', 'Start migration')}
            </Button>
          </Popconfirm>
        )}
      </Flex>
      {remaining !== undefined && (
        <>
          <Progress
            percent={total ? Math.max(0, Math.round(((total - remaining) * 100) / total)) : 100}
          />
          {t('待迁移文件 ', 'Remaining files ')}
          {remaining}
        </>
      )}
      <Traffic status={status} lang={lang} />
    </>
  );
  return (
    <>
      <Flex gap="small" align="center" wrap>
        <Typography.Text>
          {t('当前站点', 'Site')} · {status.tenant || t('平台', 'Platform')}
        </Typography.Text>
        {changed && <Tag color="orange">{t('尚未保存', 'Unsaved')}</Tag>}
        <Button className="oxs-end" disabled={task.busy || changed} onClick={refresh}>
          {t('刷新统计', 'Refresh')}
        </Button>
        {changed && (
          <Button disabled={task.busy} onClick={() => change(status.policy)}>
            {t('取消更改', 'Discard')}
          </Button>
        )}
        <Button
          type="primary"
          disabled={!changed}
          loading={task.busy && changed}
          onClick={() =>
            void task.run(async () => {
              await client.oxsPolicy(config);
              refresh();
            }, t('已保存存储策略', 'Policy saved'))
          }
        >
          {t('保存策略', 'Save policy')}
        </Button>
      </Flex>
      <Tabs
        activeKey={tab}
        onChange={setTab}
        items={[
          {
            key: 'nodes',
            label: t('存储节点', 'Nodes'),
            children: <div className="oxs-stack">{nodePanel}</div>,
          },
          {
            key: 'rules',
            label: t('路由与配额', 'Routing & quotas'),
            children: <div className="oxs-stack">{rulesPanel}</div>,
          },
          {
            key: 'migration',
            label: t('迁移与流量', 'Migration & usage'),
            children: <div className="oxs-stack">{migration}</div>,
          },
        ]}
      />
      <Modal
        forceRender
        open={!!dialog}
        title={dialog ? title[dialog.kind] : null}
        onCancel={() => edit(undefined)}
        onOk={() => form.submit()}
      >
        <Form form={form} layout="vertical" preserve={false} onFinish={apply}>
          {dialog?.kind === 'nodes' && (
            <>
              <Form.Item
                name="alias"
                label={t('节点标识', 'Node alias')}
                rules={[{ required: true, pattern: ascii }]}
              >
                <Input disabled={dialog.index >= 0} placeholder="archive" />
              </Form.Item>
              <Form.Item name="driver" label={t('服务类型', 'Provider')} rules={[{ required: true }]}>
                <Select
                  options={Object.entries(providers).map(([value, label]) => ({
                    value,
                    label: value === 'local' ? t('本地磁盘', 'Local disk') : label,
                  }))}
                />
              </Form.Item>
              {driver !== 'local' && (
                <>
                  <Form.Item
                    name="connection"
                    label={t('连接别名', 'Connection alias')}
                    rules={[{ required: true, pattern: ascii }]}
                  >
                    <Input placeholder="primary" />
                  </Form.Item>
                  <Form.Item
                    name="bucket"
                    label={t('私有存储桶', 'Private bucket')}
                    rules={[{ required: true }]}
                  >
                    <Input maxLength={63} />
                  </Form.Item>
                  {driver !== 'r2' && (
                    <Form.Item
                      name="region"
                      label={t('区域', 'Region')}
                      rules={[{ required: driver !== 'minio' }]}
                    >
                      <Input maxLength={63} />
                    </Form.Item>
                  )}
                  <Alert
                    type="info"
                    title={t(
                      '仅填写连接别名，凭据在服务端配置。',
                      'Use the server-side connection alias only.',
                    )}
                    description={
                      'YISURKIT_' +
                      (status.tenant ? 'TENANT_' + status.tenant.toUpperCase() + '_' : '') +
                      'OXS_' +
                      (credential || 'PRIMARY').toUpperCase() +
                      '_{DRIVER,ACCESS_KEY,SECRET_KEY,ENDPOINT}'
                    }
                  />
                </>
              )}
              <Form.Item
                name="capacity"
                label={t('容量上限（MiB，留空不限）', 'Capacity (MiB, optional)')}
              >
                <InputNumber min={0} />
              </Form.Item>
            </>
          )}
          {dialog?.kind === 'rules' && (
            <>
              <Form.Item name="node" label={t('目标节点', 'Target')} rules={[{ required: true }]}>
                <Select options={options} />
              </Form.Item>
              <Form.Item name="module" label={t('业务模块', 'Module')}>
                <Input placeholder="files / media" />
              </Form.Item>
              <Form.Item name="media" label={t('内容类型', 'MIME type')}>
                <Input placeholder="image/*" />
              </Form.Item>
              <Form.Item name="minBytes" label={t('最小文件（MiB）', 'Minimum (MiB)')}>
                <InputNumber min={0} max={128} />
              </Form.Item>
              <Form.Item name="maxBytes" label={t('最大文件（MiB）', 'Maximum (MiB)')}>
                <InputNumber min={0} max={128} />
              </Form.Item>
            </>
          )}
          {dialog?.kind === 'quotas' && (
            <>
              <Form.Item name="kind" label={t('适用范围', 'Scope')}>
                <Select
                  options={Object.entries(quotaNames).map(([value, label]) => ({ value, label }))}
                />
              </Form.Item>
              {kind !== 'tenant' && (
                <Form.Item
                  name="subject"
                  label={kind === 'unit' ? t('部门标识', 'Department key') : t('用户 ID', 'User ID')}
                  rules={[{ required: true }]}
                >
                  <Input />
                </Form.Item>
              )}
              <Form.Item
                name="capacity"
                label={t('总容量（MiB）', 'Capacity (MiB)')}
                rules={[{ required: true }]}
              >
                <InputNumber min={0.001} />
              </Form.Item>
              <Form.Item name="maxUpload" label={t('单文件上限（MiB）', 'File limit (MiB)')}>
                <InputNumber min={0} max={128} />
              </Form.Item>
            </>
          )}
        </Form>
      </Modal>
    </>
  );
}

function Traffic({ status, lang }: { status: OxsStatus; lang: FeatureProps['lang'] }) {
  const t = tr(lang);
  const { token } = theme.useToken();
  const [node, filter] = useState('');
  const nodes = [...new Set([...status.space.map((v) => v.node), ...status.traffic.map((v) => v.node)])];
  const rows = status.traffic.filter((v) => !node || node === v.node);
  const end = Date.parse(status.through + 'T00:00:00Z');
  const daily = Array.from({ length: 30 }, (_, i) => {
    const day = new Date(end - (29 - i) * 86400000).toISOString().slice(0, 10);
    return rows
      .filter((r) => r.day === day)
      .reduce(
        (v, row) => ({
          ...v,
          bytesIn: v.bytesIn + row.incoming,
          bytesOut: v.bytesOut + row.outgoing,
          reads: v.reads + row.reads,
        }),
        { day, bytesIn: 0, bytesOut: 0, reads: 0 },
      );
  });
  const max = Math.max(1, ...daily.map((v) => v.bytesIn + v.bytesOut));
  const totalIn = daily.reduce((n, r) => n + r.bytesIn, 0);
  const totalOut = daily.reduce((n, r) => n + r.bytesOut, 0);
  return (
    <>
      <Flex align="center" gap="small" wrap>
        <span>{t('近 30 天流量趋势', '30-day traffic')}</span>
        <Select
          className="oxs-select"
          aria-label={t('流量节点', 'Traffic node')}
          value={node}
          onChange={filter}
          options={[
            { value: '', label: t('全部节点', 'All nodes') },
            ...nodes.map((value) => ({ value, label: value })),
          ]}
        />
        <Tag color="blue">
          {t('上传', 'Uploaded')} {bytes(totalIn)}
        </Tag>
        <Tag color="green">
          {t('下载', 'Downloaded')} {bytes(totalOut)}
        </Tag>
      </Flex>
      <svg
        viewBox="0 0 620 126"
        role="img"
        aria-label={t('每日收发字节（UTC）', 'Daily traffic (UTC)')}
        width="100%"
        style={{ maxHeight: 200 }}
      >
        <line x1="10" y1="101" x2="610" y2="101" stroke={token.colorBorder} />
        {daily.map((v, i) => {
          const incoming = (98 * v.bytesIn) / max;
          const outgoing = (98 * v.bytesOut) / max;
          return (
            <g key={v.day} transform={'translate(' + (12 + i * 20) + ' 0)'}>
              <title>
                {v.day +
                  ' · ' +
                  t('上传', 'Uploaded') +
                  ' ' +
                  bytes(v.bytesIn) +
                  ' · ' +
                  t('下载', 'Downloaded') +
                  ' ' +
                  bytes(v.bytesOut) +
                  ' · ' +
                  t('读取', 'Reads') +
                  ' ' +
                  v.reads}
              </title>
              <rect width={16} height={100} fill="transparent" />
              <rect y={100 - incoming} width={16} height={incoming} fill={token.colorPrimary} />
              <rect
                y={100 - incoming - outgoing}
                width={16}
                height={outgoing}
                fill={token.colorSuccess}
              />
              {i % 7 === 0 && (
                <text x={0} y={118} fill={token.colorTextSecondary} fontSize={12}>
                  {v.day.slice(5)}
                </text>
              )}
            </g>
          );
        })}
      </svg>
      <Table
        size="small"
        dataSource={rows}
        rowKey={(v) => v.day + v.node}
        pagination={{ pageSize: 10, hideOnSinglePage: true }}
        scroll={{ x: 540 }}
        columns={[
          { title: t('近 30 天 · UTC', 'Last 30 days · UTC'), dataIndex: 'day' },
          { title: t('节点', 'Node'), dataIndex: 'node' },
          { title: t('读取次数', 'Reads'), dataIndex: 'reads' },
          { title: t('上传流量', 'Uploaded'), render: (_, r) => bytes(r.incoming) },
          { title: t('下载流量', 'Downloaded'), render: (_, r) => bytes(r.outgoing) },
        ]}
      />
    </>
  );
}
