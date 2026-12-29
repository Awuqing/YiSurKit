import {
  Alert,
  Button,
  Flex,
  Input,
  Modal,
  Select,
  Spin,
  Table,
  Tabs,
  TreeSelect,
  Typography,
} from 'antd';
import { useRef, useState } from 'react';
import { useDashboardRefresh } from './refresh';
import type {
  DesignerDocument,
  DesignerField,
  DesignerItem,
  DesignerRendered,
} from '../../../../sdk/typescript/src';
import { date, LoadError, tr, useAction, useLoad, type Lang } from '../../system/shared';
import { FilePicker } from '../oxs/Media';
import { encode } from '../oxs/transfer';
import { saveSample } from '../exchange/files';
import { Dashboard } from './Charts';
import { derive, span, tree, type Basic } from './model';

type UploadAccess = { canUpload?: boolean; media?: boolean };
type Props = Basic & UploadAccess & { doc: DesignerDocument; submit?: () => void; preview?: boolean };
function richText(text: string) {
  return (
    <div className="ds-text">
      {text.split(/(~~[^~\n]+~~|_[^_\n]+_|\*[^*\n]+\*)/g).map((part, i) => {
        if (i % 2 === 0) return part;
        if (part.startsWith('_')) return <u key={i}>{part.slice(1, -1)}</u>;
        if (part.startsWith('~')) return <s key={i}>{part.slice(2, -2)}</s>;
        return <em key={i}>{part.slice(1, -1)}</em>;
      })}
    </div>
  );
}
function Rich({
  value,
  change,
  lang,
  id,
}: {
  value: string;
  change: (v: string) => void;
  lang: Lang;
  id: string;
}) {
  const area = useRef<HTMLTextAreaElement>(null);
  const t = tr(lang);
  function mark(token: string) {
    const el = area.current;
    if (!el) return;
    const start = el.selectionStart,
      end = el.selectionEnd;
    if (start === end) return;
    change(value.slice(0, start) + token + value.slice(start, end) + token + value.slice(end));
  }
  return (
    <div className="ds-stack">
      <Flex gap="small" wrap>
        {[
          ['*', t('斜体', 'Italic')],
          ['_', t('下划线', 'Underline')],
          ['~~', t('删除线', 'Strike')],
        ].map(([token, label]) => (
          <Button
            key={token}
            size="small"
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => mark(token)}
          >
            {label}
          </Button>
        ))}
      </Flex>
      <textarea
        className="ds-editor-text"
        id={id}
        ref={area}
        rows={4}
        value={value}
        onChange={(e) => change(e.target.value)}
        placeholder={t('选中文本后应用样式', 'Select text, then apply formatting')}
      />
      {richText(value)}
    </div>
  );
}
function Attachment({
  client,
  lang,
  value,
  change,
  preview,
  media,
}: Basic & UploadAccess & { value: string; change: (v: string) => void; preview?: boolean }) {
  const t = tr(lang);
  const task = useAction(lang);
  const [picker, open] = useState(false);
  const [name, label] = useState('');
  const [error, warn] = useState(false);
  return (
    <>
      <Flex gap="small" wrap align="center">
        <input
          type="file"
          disabled={preview || task.busy}
          aria-label={t('本地文件', 'Local file')}
          onChange={(e) => {
            const file = e.target.files?.[0];
            if (!file) return;
            warn(!file.size || file.size > 4 * 1024 * 1024);
            if (!file.size || file.size > 4 * 1024 * 1024) return;
            void task.run(async () => {
              const stored = await client.upload({
                name: file.name,
                data: encode(new Uint8Array(await file.arrayBuffer())),
              });
              label(stored.name);
              change(stored.id);
            });
          }}
        />
        {media && (
          <Button disabled={preview || task.busy} onClick={() => open(true)}>
            {t('从媒体库选择', 'Media library')}
          </Button>
        )}
        {value && <span>{name || value}</span>}
      </Flex>
      {error && (
        <Typography.Text type="danger">
          {t('请选择不超过 4 MiB 的非空文件。', 'Select a nonempty file up to 4 MiB.')}
        </Typography.Text>
      )}
      {picker && (
        <FilePicker
          client={client}
          lang={lang}
          choose={(a) => {
            label(a.file.name);
            change(a.file.id);
          }}
          close={() => open(false)}
        />
      )}
    </>
  );
}
export function EntryForm({ client, lang, doc, submit, preview, canUpload, media }: Props) {
  const t = tr(lang);
  const [raw, write] = useState<Record<string, string>>({});
  const task = useAction(lang);
  const { visible, values } = derive(doc, raw);
  function control(f: DesignerField) {
    const id = 'ds-' + f.key;
    const change = (value: string) => write((prev) => ({ ...prev, [f.key]: value }));
    const value = values[f.key] ?? '';
    const filtered = (f.options ?? []).filter((item) => !f.parent || item.parent === values[f.parent]);
    if (f.readOnly || f.kind === 'formula') return <Input readOnly id={id} value={value} />;
    if (f.kind === 'select' || f.kind === 'boolean')
      return (
        <Select
          className="yk-fit"
          showSearch={{ optionFilterProp: 'label' }}
          allowClear
          id={id}
          options={
            f.kind === 'boolean'
              ? [
                  { value: 'true', label: t('是', 'Yes') },
                  { value: 'false', label: t('否', 'No') },
                ]
              : filtered
          }
          value={value || undefined}
          onChange={(v) => change(v ?? '')}
          placeholder={f.hint}
        />
      );
    if (f.kind === 'tree')
      return (
        <TreeSelect
          className="yk-fit"
          allowClear
          id={id}
          treeData={tree(filtered)}
          value={value || undefined}
          onChange={(v) => change(v ?? '')}
          placeholder={f.hint}
        />
      );
    if (f.kind === 'file')
      return !preview && !canUpload ? (
        <Typography.Text type="secondary">
          {t('当前角色无文件上传权限。', 'Your role cannot upload files.')}
        </Typography.Text>
      ) : (
        <Attachment
          media={media}
          client={client}
          lang={lang}
          value={value}
          change={change}
          preview={preview}
        />
      );
    if (f.kind === 'rich') return <Rich value={value} change={change} id={id} lang={lang} />;
    if (f.kind === 'textarea')
      return (
        <Input.TextArea
          id={id}
          rows={3}
          maxLength={f.limit || 4096}
          value={value}
          onChange={(e) => change(e.target.value)}
          placeholder={f.hint}
        />
      );
    return (
      <Input
        id={id}
        type={f.kind === 'date' ? 'date' : f.kind === 'number' ? 'number' : 'text'}
        min={f.min}
        max={f.max}
        step="any"
        maxLength={f.limit || 4096}
        value={value}
        onChange={(e) => change(e.target.value)}
        placeholder={f.hint}
      />
    );
  }
  const send = () =>
    void task.run(async () => {
      await client.designerSubmit(doc.key, {
        version: doc.version,
        values: visible
          .filter((f) => !f.readOnly && f.kind !== 'formula')
          .map((f) => ({ key: f.key, value: values[f.key] ?? '' })),
      });
      write({});
      submit?.();
      if (typeof BroadcastChannel !== 'undefined') {
        const channel = new BroadcastChannel('kit-designer-refresh');
        channel.postMessage('reload');
        channel.close();
      }
    }, t('已提交表单', 'Form submitted'));
  return (
    <div className="ds-stack">
      <div className="ds-grid">
        {visible.map((f) => (
          <div key={f.key} className="ds-field" style={span(f)}>
            <label htmlFor={'ds-' + f.key}>
              {f.label}
              {f.required && <span aria-hidden="true"> *</span>}
            </label>
            {control(f)}
            {f.hint && <Typography.Text type="secondary">{f.hint}</Typography.Text>}
          </div>
        ))}
      </div>
      {!preview && (
        <Flex gap="small" justify="end">
          <Button onClick={() => write({})}>{t('重置', 'Reset')}</Button>
          <Button type="primary" loading={task.busy} onClick={send}>
            {t('提交表单', 'Submit form')}
          </Button>
        </Flex>
      )}
    </div>
  );
}
function Entries({ client, lang, doc }: Props) {
  const [page, turn] = useState(1);
  const t = tr(lang);
  const data = useLoad(
    () => client.designerEntries(doc.key, { offset: (page - 1) * 15, limit: 15 }),
    doc.key + page,
    lang,
  );
  const columns = doc.fields ?? [];
  return (
    <>
      <LoadError request={data} lang={lang} />
      <Table
        size="small"
        rowKey="id"
        loading={data.loading}
        dataSource={data.data?.items}
        scroll={{ x: Math.max(680, 340 + 155 * columns.length) }}
        pagination={{
          pageSize: 15,
          total: data.data?.total,
          current: page,
          showSizeChanger: false,
          hideOnSinglePage: true,
          onChange: turn,
        }}
        columns={[
          {
            title: t('提交时间', 'Submitted'),
            width: 166,
            render: (_, v) => (
              <>
                {date(v.createdAt, lang)}
                <div>v{v.version}</div>
              </>
            ),
          },
          {
            title: t('提交账号', 'Submitted by'),
            width: 155,
            render: (_, v) => <Typography.Text copyable>{v.author}</Typography.Text>,
          },
          ...columns.map((field) => ({
            title: field.label,
            key: field.key,
            render: (_: unknown, row: NonNullable<typeof data.data>['items'][number]) => {
              const value = row.values.find((x) => x.key === field.key)?.value ?? '';
              if (field.kind === 'rich') return richText(value);
              const label = field.options?.find((o) => o.value === value)?.label ?? value;
              return field.kind === 'file' && value ? (
                <Typography.Text copyable>{value}</Typography.Text>
              ) : (
                <div className="ds-text">{label || '—'}</div>
              );
            },
          })),
        ]}
      />
    </>
  );
}
function Report({ client, lang, doc }: Props) {
  const t = tr(lang);
  const data = useLoad(() => client.designerReport(doc.key), doc.key, lang);
  useDashboardRefresh(data.reload, doc.key);
  if (data.error) return <LoadError request={data} lang={lang} />;
  if (!data.data) return <Spin />;
  if (data.data.version !== doc.version)
    return (
      <Alert type="info" title={t('报表已更新，请重新打开。', 'Report changed. Reopen to refresh.')} />
    );
  return (
    <>
      <Flex wrap gap="small" align="center">
        <Typography.Text type="secondary">
          {t('数据时间', 'Updated')} · {date(data.data.at, lang)}
        </Typography.Text>
        <Button size="small" onClick={data.reload}>
          {t('立即刷新', 'Refresh')}
        </Button>
      </Flex>
      <Dashboard doc={doc} report={data.data} lang={lang} />
    </>
  );
}
export function Preview({
  client,
  lang,
  view,
  close,
}: Basic & { view: DesignerRendered; close: () => void }) {
  const t = tr(lang);
  const doc = view.document;
  return (
    <Modal
      open
      width={920}
      title={doc.title + ' · ' + t('预览', 'Preview')}
      footer={null}
      onCancel={close}
    >
      <div className="ds-stack">
        {doc.description && <div>{doc.description}</div>}
        {doc.kind === 'form' ? (
          <EntryForm client={client} lang={lang} doc={doc} preview />
        ) : (
          <Dashboard doc={doc} lang={lang} report={view.report} />
        )}
      </div>
    </Modal>
  );
}
export function Display({
  client,
  lang,
  item,
  close,
  canUpload,
  media,
}: Basic & UploadAccess & { item: DesignerItem; close: () => void }) {
  const t = tr(lang);
  const task = useAction(lang);
  const [tab, select] = useState(item.canSubmit ? 'form' : 'entries');
  const [interval, schedule] = useState(item.minutes || 0);
  const data = useLoad(() => client.designerGet(item.key), item.key, lang);
  const doc = data.data;
  const download = () =>
    void task.run(async () => {
      const result = await client.designerExport(item.key);
      saveSample(item.key + '.xlsx', result.data);
    });
  const subscribe = (minutes: number) =>
    void task.run(async () => {
      await client.designerSubscribe(item.key, { minutes });
      schedule(minutes);
    }, t('订阅设置已更新', 'Subscription updated'));
  return (
    <div className="ds-stack">
      <Flex gap="small" align="center" wrap>
        <Button onClick={close}>{t('返回列表', 'Back')}</Button>
        <div>{doc?.title ?? item.title}</div>
        {doc && (
          <Typography.Text
            type="secondary"
            copyable={{
              text:
                location.origin +
                location.pathname +
                '#' +
                location.hash.slice(1).split('?')[0] +
                '?doc=' +
                encodeURIComponent(item.key),
            }}
          >
            {t('分享给有权限的人', 'Share with authorized viewers')}
          </Typography.Text>
        )}
        {item.canSubscribe && (
          <Select
            className="ds-end"
            aria-label={t('站内订阅', 'Inbox schedule')}
            disabled={task.busy}
            value={interval}
            onChange={subscribe}
            options={[
              { value: 0, label: t('不订阅', 'No subscription') },
              { value: 60, label: t('每小时站内摘要', 'Hourly inbox digest') },
              { value: 1440, label: t('每日站内摘要', 'Daily inbox digest') },
              { value: 10080, label: t('每周站内摘要', 'Weekly inbox digest') },
            ]}
          />
        )}
        {item.canExport && (
          <Button onClick={download} disabled={task.busy}>
            {t('导出 Excel', 'Export Excel')}
          </Button>
        )}
      </Flex>
      <LoadError request={data} lang={lang} />
      {data.loading && <Spin />}
      {doc?.description && <Typography.Text type="secondary">{doc.description}</Typography.Text>}
      {doc?.kind === 'form' && (
        <>
          {item.canSubmit && (
            <Tabs
              activeKey={tab}
              onChange={select}
              items={[
                { key: 'form', label: t('在线填写', 'Fill form') },
                { key: 'entries', label: t('提交记录', 'Submissions') },
              ]}
            />
          )}
          {tab === 'form' && item.canSubmit ? (
            <EntryForm
              canUpload={canUpload}
              media={media}
              lang={lang}
              client={client}
              doc={doc}
              submit={() => select('entries')}
            />
          ) : (
            <Entries lang={lang} client={client} doc={doc} />
          )}
        </>
      )}
      {doc?.kind === 'report' && <Report client={client} lang={lang} doc={doc} />}
    </div>
  );
}
