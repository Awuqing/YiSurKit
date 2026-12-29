import {
  Alert,
  Button,
  Checkbox,
  Dropdown,
  Flex,
  Input,
  InputNumber,
  Modal,
  Progress,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useRef, useState } from 'react';
import type {
  OxsAsset,
  OxsChange,
  OxsLink,
  OxsSearch,
  OxsTicketInfo,
} from '../../../../sdk/typescript/src';
import { bytes } from '../../resources/shared';
import { date, LoadError, tr, useAction, useLoad, type Lang } from '../../system/shared';
import type { FeatureProps } from '../shared';
import {
  content,
  documentPreview,
  inlinePreview,
  maxSize,
  previewable,
  save,
  send,
  type ProgressState,
} from './transfer';

import { archive } from './archive';
import { Folders, UploadCode } from './Directory';
import { ImageOptions } from './ImageOptions';

type Assets = OxsAsset[];
type Basic = Pick<FeatureProps, 'client' | 'lang'>;
type Operation = { key: string; items: Assets };
type Version = { parent: OxsAsset; history: OxsAsset };

function Preview({
  asset,
  blob,
  close,
  lang,
}: {
  lang: Lang;
  asset: OxsAsset;
  blob: Blob;
  close: () => void;
}) {
  const [url, setUrl] = useState('');
  const [text, setText] = useState('');
  useEffect(() => {
    const u = URL.createObjectURL(blob);
    setUrl(u);
    if (blob.type === 'text/plain')
      void blob
        .slice(0, 256 * 1024)
        .text()
        .then(setText);
    return () => URL.revokeObjectURL(u);
  }, [blob]);
  return (
    <Modal open footer={null} width={800} title={asset.file.name} onCancel={close}>
      {documentPreview(asset) && (
        <Alert
          type="info"
          title={tr(lang)(
            '仅预览部分文字，表格显示首个工作表的前 500 行和 64 列。',
            'Partial text preview. First 500 rows and 64 columns of the first sheet.',
          )}
        />
      )}
      {blob.type.startsWith('image/') ? (
        <img className="oxs-preview" alt={asset.file.name} src={url} />
      ) : blob.type.startsWith('video/') ? (
        <video className="oxs-preview" src={url} controls />
      ) : blob.type.startsWith('audio/') ? (
        <audio className="oxs-preview" src={url} controls />
      ) : blob.type === 'application/pdf' ? (
        <iframe className="oxs-preview" src={url} title={asset.file.name} />
      ) : (
        <pre className="oxs-text">
          {text}
          {blob.size > 256 * 1024 ? '…' : ''}
        </pre>
      )}
    </Modal>
  );
}
function Uploader({
  client,
  lang,
  target,
  folder: initial,
  close,
  mobile,
}: {
  mobile?: OxsTicketInfo & { ticket: string };
  target?: OxsAsset;
  folder?: string;
  close: () => void;
} & Basic) {
  const t = tr(lang);
  const [files, setFiles] = useState<File[]>([]);
  const [editing, edit] = useState(false);
  const [folder, setFolder] = useState(initial || '');
  const [category, setCategory] = useState('');
  const [temporary, markTemporary] = useState(false);
  const [progress, update] = useState<ProgressState>();
  const [finished, complete] = useState(0);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const stop = useRef(false);
  useEffect(
    () => () => {
      stop.current = true;
    },
    [],
  );
  async function upload() {
    setBusy(true);
    setError('');
    stop.current = false;
    try {
      for (let i = finished; i < files.length; i++) {
        if (
          !(await send(
            client,
            files[i],
            folder.trim(),
            category.trim(),
            target,
            () => stop.current,
            update,
            mobile?.ticket,
            temporary,
          ))
        )
          return;
        complete(i + 1);
      }
      close();
    } catch (e) {
      setError(e instanceof Error ? e.message : t('上传中断，请重试', 'Upload interrupted. Retry.'));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      open
      title={target ? t('上传新版本', 'Upload new version') : t('上传文件', 'Upload files')}
      onCancel={() => {
        stop.current = true;
        close();
      }}
      footer={
        <Flex gap="small" justify="end" wrap>
          {progress?.id && !busy && (
            <Button
              danger
              onClick={async () => {
                try {
                  await client.oxsAbort(progress.id!);
                  close();
                } catch {
                  setError(t('取消失败，请重试。', 'Cannot cancel. Please retry.'));
                }
              }}
            >
              {t('取消并清理', 'Cancel and clean up')}
            </Button>
          )}
          {busy ? (
            <Button
              onClick={() => {
                stop.current = true;
              }}
            >
              {t('暂停', 'Pause')}
            </Button>
          ) : (
            <Button
              type="primary"
              disabled={editing || !files.length || files.some((f) => f.size < 1 || f.size > maxSize)}
              onClick={() => void upload()}
            >
              {progress ? t('继续上传', 'Resume upload') : t('开始上传', 'Upload')}
            </Button>
          )}
        </Flex>
      }
    >
      <div className="oxs-uploader">
        <Typography.Text type="secondary">
          {t(
            '单个文件不超过 128 MiB。分片保留 24 小时，重新选择同一文件和目录即可续传。',
            'Up to 128 MiB per file. Select the same file and folder to resume within 24 hours.',
          )}
        </Typography.Text>
        {mobile && (
          <Alert
            type="info"
            title={t('扫码上传', 'Mobile upload') + ' · ' + (mobile.folder || '/')}
            description={
              (mobile.reference ? mobile.reference + ' · ' : '') + date(mobile.expiresAt, lang)
            }
          />
        )}
        <input
          type="file"
          multiple={!target && !mobile}
          disabled={busy || !!progress}
          aria-label={t('选择本地文件', 'Select local files')}
          onChange={(e) => {
            const next = Array.from(e.target.files ?? []);
            setFiles(next);
            edit(false);
            setError(
              next.some((f) => !f.size || f.size > maxSize)
                ? t('文件为空或超过 128 MiB', 'File is empty or exceeds 128 MiB')
                : '',
            );
          }}
        />
        {!target &&
          !busy &&
          !progress &&
          files.length === 1 &&
          /^image\/(jpeg|png|webp)$/.test(files[0].type) &&
          files[0].size <= 16 << 20 && (
            <>
              <Button onClick={() => edit(!editing)}>
                {editing ? t('返回原图', 'Use original') : t('处理图片', 'Edit image')}
              </Button>
              {editing && (
                <ImageOptions
                  key={files[0].name + files[0].lastModified}
                  file={files[0]}
                  lang={lang}
                  apply={(f) => {
                    setFiles([f]);
                    edit(false);
                  }}
                />
              )}
              {!editing && (
                <Typography.Text type="secondary">
                  {files[0].name} · {bytes(files[0].size)}
                </Typography.Text>
              )}
            </>
          )}
        {!target && !mobile && (
          <>
            <Input
              placeholder={t('目录，例如 项目/合同', 'Folder, e.g. project/contracts')}
              maxLength={256}
              disabled={busy || !!progress}
              value={folder}
              onChange={(e) => setFolder(e.target.value)}
            />
            <Input
              placeholder={t('分类，可留空', 'Category (optional)')}
              maxLength={48}
              disabled={busy || !!progress}
              value={category}
              onChange={(e) => setCategory(e.target.value)}
            />
            <Checkbox
              checked={temporary}
              disabled={busy || !!progress}
              onChange={(e) => markTemporary(e.target.checked)}
            >
              {t(
                '标记为临时文件。无引用时按站点策略移到回收站。',
                'Temporary file. Unused files may move to trash under the site policy.',
              )}
            </Checkbox>
          </>
        )}
        {error && <Alert type="error" title={error} />}
        {progress && (
          <div>
            {finished + 1}/{files.length} · {progress.name}
            <Progress
              percent={Math.floor((progress.done * 100) / progress.size)}
              status={error ? 'exception' : busy ? 'active' : 'normal'}
            />
            <Typography.Text type="secondary">
              {progress.reused
                ? t('已匹配自己的文件，正在校验', 'Verifying an existing copy')
                : progress.rate
                ? bytes(Math.round(progress.rate)) +
                  '/s · ' +
                  t('预计剩余 ', 'Remaining ') +
                  Math.ceil((progress.size - progress.done) / progress.rate) +
                  ' s'
                : t('正在计算文件校验值', 'Computing checksum')}
            </Typography.Text>
          </div>
        )}
      </div>
    </Modal>
  );
}

function History({
  client,
  lang,
  asset,
  close,
  recover,
}: Basic & { asset: OxsAsset; close: () => void; recover: (v: Version) => void }) {
  const t = tr(lang);
  const [page, setPage] = useState(1);
  const data = useLoad(
    () =>
      client.oxsAssets({ view: 'versions', parent: asset.file.id, offset: (page - 1) * 10, limit: 10 }),
    asset.file.id + '-' + page,
    lang,
  );
  return (
    <Modal
      open
      title={t('历史版本', 'Previous versions') + ' · ' + asset.file.name}
      footer={null}
      onCancel={close}
    >
      <LoadError request={data} lang={lang} />
      <Table
        size="small"
        rowKey={(a) => a.file.id}
        dataSource={data.data?.items}
        loading={data.loading}
        pagination={{
          total: data.data?.total,
          pageSize: 10,
          current: page,
          hideOnSinglePage: true,
          onChange: setPage,
        }}
        columns={[
          { title: t('上传时间', 'Uploaded'), render: (_, a) => date(a.file.createdAt, lang) },
          { title: t('大小', 'Size'), render: (_, a) => bytes(a.file.size) },
          { title: 'SHA-256', render: (_, a) => a.file.digest.slice(0, 10) },
          {
            title: t('操作', 'Action'),
            render: (_, a) => (
              <Button size="small" onClick={() => recover({ parent: asset, history: a })}>
                {t('恢复', 'Restore')}
              </Button>
            ),
          },
        ]}
      />
    </Modal>
  );
}

function Editor({
  client,
  lang,
  op,
  close,
  done,
  parentRevision,
}: Basic & { op: Operation; close: () => void; done: () => void; parentRevision?: number }) {
  const { items, key } = op;
  const t = tr(lang);
  const task = useAction(lang);
  const a = items[0];
  const [value, setValue] = useState(
    (key === 'reference' ? a.reference : key === 'access' ? a.subject : '') || '',
  );
  const [ttl, setTtl] = useState(24);
  const [reads, setReads] = useState(1);
  const [preview, setPreview] = useState(false);
  const [link, setLink] = useState<OxsLink>();
  const [publish, setPublish] = useState(false);
  const details = useLoad(
    () =>
      ['reference', 'share', 'access'].includes(key)
        ? client.oxsReferences(a.file.id)
        : Promise.resolve(undefined),
    a.file.id + '/' + key,
    lang,
  );
  const referenceLabels: Record<string, string> = {
    manual: t('业务标记', 'Reference'),
    form: t('表单提交', 'Form entry'),
    ticket: t('工单', 'Ticket'),
    message: t('消息附件', 'Message'),
    job: t('任务', 'Job'),
    schedule: t('任务计划', 'Schedule'),
  };
  const [access, setAccess] = useState(a.access);
  const labels: Record<string, string> = {
    move: t('移动到目录', 'Move to folder'),
    category: t('设置分类', 'Set category'),
    rename: t('重命名', 'Rename'),
    access: t('访问权限', 'Access'),
    reference: t('业务引用', 'Reference'),
    expires: t('过期时间', 'Expiration'),
    trash: t('移到回收站', 'Move to trash'),
    restore: t('还原', 'Restore'),
    recover: t('恢复历史版本', 'Restore previous version'),
    purge: t('永久删除', 'Delete permanently'),
    share: t('临时链接', 'Temporary link'),
  };
  const accessOptions = [
    ['scope', t('继承角色范围', 'Role scope')],
    ['private', t('仅本人及管理员', 'Owner and admins')],
    ['tenant', t('本站文件用户', 'File users on this site')],
    ['user', t('指定用户', 'Specific user')],
    ['role', t('指定角色', 'Specific role')],
    ['unit', t('指定部门', 'Specific department')],
    ...(a.access === 'ticket' || details.data?.items.some((v) => v.kind === 'ticket')
      ? [['ticket', t('关联工单的可见人员', 'Users with access to the linked ticket')]]
      : []),
  ];
  const share = (revoke = false) =>
    void task.run(async () => {
      const v = await client.oxsShare(a.file.id, {
        revision: a.revision,
        revoke,
        public: publish && !revoke,
        expiresIn: publish ? 0 : ttl * 3600,
        uses: publish ? 0 : reads,
        previewOnly: preview,
      });
      if (revoke) {
        done();
        return;
      }
      setLink(v);
    });
  const submit = () =>
    void task.run(async () => {
      const input: OxsChange = {
        action: key,
        items: items.map((x) => ({ id: x.file.id, revision: x.revision })),
        parentRevision,
      };
      const clean = value.trim();
      if (key === 'move') input.folder = clean;
      if (key === 'category') input.category = clean;
      if (key === 'rename') input.name = clean;
      if (key === 'reference') input.reference = clean;
      if (key === 'access') {
        input.access = access;
        input.subject = clean;
      }
      if (key === 'expires') input.expiresAt = ttl ? Math.floor(Date.now() / 1000) + ttl * 3600 : 0;
      await client.oxsChange(input);
      done();
    }, t('文件已更新', 'Files updated'));
  return (
    <Modal
      open
      title={labels[key]}
      onCancel={close}
      onOk={key === 'share' ? () => (link ? done() : share()) : submit}
      confirmLoading={task.busy}
      okButtonProps={{ danger: key === 'purge' || (publish && !link) }}
      okText={
        key === 'share'
          ? link
            ? t('完成', 'Done')
            : publish
            ? t('确认公开', 'Publish')
            : t('生成链接', 'Create link')
          : t('确认', 'Confirm')
      }
    >
      <Space orientation="vertical" style={{ width: '100%' }}>
        <Typography.Text>
          {items.length === 1 ? a.file.name : t('已选文件 ', 'Selected files ') + items.length}
        </Typography.Text>
        <LoadError request={details} lang={lang} />
        {details.data?.published && (
          <Alert
            type="warning"
            title={t(
              '已启用长期公开链接，重新公开将替换原链接。',
              'A public link is active. Publishing again replaces it.',
            )}
          />
        )}
        {details.data?.incomplete && (
          <Alert
            type="warning"
            title={t(
              '历史附件无法完整核对，暂不可删除。',
              'Historical references are unavailable. Deletion is blocked.',
            )}
          />
        )}
        {key === 'reference' && details.data && (
          <div>
            {details.data.items.length === 0 &&
              !details.data.incomplete &&
              t('未发现已登记的业务关联', 'No registered references')}
            {details.data.items.map((item, i) => (
              <div key={i}>
                <Tag>{referenceLabels[item.kind] || item.kind}</Tag>
                {item.key ? (
                  <Typography.Text copyable>{item.key}</Typography.Text>
                ) : (
                  t('已关联，需原业务权限查看', 'Restricted business reference')
                )}
              </div>
            ))}
            {details.data.more && t('仅显示前 100 项', 'Showing first 100')}
          </div>
        )}
        {key === 'purge' && (
          <Alert
            type="warning"
            title={t(
              '文件和全部历史版本将永久删除。',
              'This will permanently delete the files and all previous versions.',
            )}
          />
        )}
        {key === 'recover' && (
          <Alert
            type="info"
            title={t(
              '当前内容将保留为历史版本。',
              'The current content will be retained as a previous version.',
            )}
          />
        )}
        {['move', 'rename', 'category', 'reference'].includes(key) && (
          <>
            {key === 'reference' && (
              <Typography.Text type="secondary">
                {t(
                  '手动业务标记。自动关联需在原业务中维护。',
                  'Manual reference. Manage automatic references at the source.',
                )}
              </Typography.Text>
            )}
            <Input
              autoFocus
              maxLength={key === 'move' ? 256 : key === 'category' ? 48 : 128}
              value={value}
              onChange={(e) => setValue(e.target.value)}
              placeholder={
                key === 'rename'
                  ? t('保留原扩展名', 'Keep the file extension')
                  : key === 'move'
                  ? t('用 / 分隔目录，留空回到根目录', 'Use / for folders, leave blank for root')
                  : t('留空可解除设置', 'Leave blank to clear')
              }
            />
          </>
        )}
        {key === 'access' && (
          <>
            <Select
              style={{ width: '100%' }}
              value={access}
              options={accessOptions.map(([value, label]) => ({ value, label }))}
              onChange={(v) => {
                setAccess(v);
                setValue('');
              }}
            />
            {access === 'ticket' && (
              <Select
                style={{ width: '100%' }}
                value={value || undefined}
                placeholder={t('选择该文件已关联的工单', 'Select a linked ticket')}
                onChange={setValue}
                options={details.data?.items
                  .filter((v) => v.kind === 'ticket' && v.key)
                  .map((v) => ({ value: v.key!, label: v.key }))}
              />
            )}
            {['user', 'role', 'unit'].includes(access) && (
              <Input
                value={value}
                onChange={(e) => setValue(e.target.value)}
                placeholder={t('用户 ID、角色或部门标识', 'User ID, role key or unit key')}
              />
            )}
          </>
        )}
        {key === 'share' && !link && details.data?.canPublish && (
          <Checkbox checked={publish} onChange={(e) => setPublish(e.target.checked)}>
            {t(
              '长期公开，不限制次数，直到撤销或修改文件',
              'Public access until revoked or the file changes',
            )}
          </Checkbox>
        )}
        {(key === 'expires' || key === 'share') && !link && !publish && (
          <Flex gap="small" wrap align="center">
            {t('有效小时', 'Hours')}
            <InputNumber
              min={key === 'expires' ? 0 : 1}
              max={key === 'share' ? 168 : 87600}
              precision={0}
              value={ttl}
              onChange={(n) => setTtl(n ?? 1)}
            />
            {key === 'expires' && t('0 表示永不过期', '0 means no expiration')}
            {key === 'share' && (
              <>
                {t('次数', 'Uses')}
                <InputNumber
                  min={1}
                  max={100}
                  precision={0}
                  value={reads}
                  onChange={(n) => setReads(n ?? 1)}
                />
              </>
            )}
          </Flex>
        )}
        {key === 'share' &&
          (link ? (
            <Typography.Text copyable>{location.origin + link.path}</Typography.Text>
          ) : (
            <>
              {inlinePreview(a) && (
                <Checkbox checked={preview} onChange={(e) => setPreview(e.target.checked)}>
                  {t('浏览器内预览', 'Open inline')}
                </Checkbox>
              )}
              <Alert
                type="info"
                title={t(
                  '任何持有链接的人都能访问。链接仅显示一次，预览也会消耗次数，且无法阻止保存。',
                  'Anyone with the link can access it. The link is shown once. Previews count as uses and cannot prevent saving.',
                )}
              />
              <Button danger onClick={() => share(true)}>
                {t('撤销该文件全部链接', 'Revoke all links')}
              </Button>
            </>
          ))}
      </Space>
    </Modal>
  );
}

export function Media({ client, lang, choose }: Basic & { choose?: (item: OxsAsset) => void }) {
  const t = tr(lang);
  const [search, setSearch] = useState<OxsSearch>({ view: 'active' });
  const [filters, updateFilters] = useState<OxsSearch>({});
  const [page, setPage] = useState(1);
  const [selected, select] = useState<Assets>([]);
  const [edit, setEdit] = useState<Operation>();
  const [replacement, setReplacement] = useState<OxsAsset>();
  const [upload, setUpload] = useState(false);
  const [panel, openPanel] = useState<'code' | 'folders'>();
  const [mobile, link] = useState<OxsTicketInfo & { ticket: string }>();
  const [ticket] = useState(() =>
    choose ? null : new URL(location.href).searchParams.get('oxs_ticket'),
  );
  const [ticketError, deny] = useState(false);
  useEffect(() => {
    if (!ticket) return;
    const url = new URL(location.href);
    url.searchParams.delete('oxs_ticket');
    window.history.replaceState(null, '', url);
    let active = true;
    client.oxsTicket({ ticket }).then(
      (info) => {
        if (active) {
          link({ ...info, ticket });
          setUpload(true);
        }
      },
      () => {
        if (active) deny(true);
      },
    );
    return () => {
      active = false;
    };
  }, [client, ticket]);
  const [history, setHistory] = useState<OxsAsset>();
  const [previous, setPrevious] = useState<Version>();
  const [preview, show] = useState<{ asset: OxsAsset; blob: Blob }>();
  const task = useAction(lang);
  const trash = search.view === 'trash';
  const rows = useLoad(
    () => client.oxsAssets({ ...search, offset: (page - 1) * 20, limit: 20 }),
    JSON.stringify([page, search]),
    lang,
  );
  function refresh() {
    select([]);
    rows.reload();
  }
  function filter(v: OxsSearch) {
    setPage(1);
    select([]);
    setSearch(v);
  }
  function operation(key: string, items = selected) {
    const a = items[0];
    switch (key) {
      case 'history':
        setHistory(a);
        return;
      case 'replace':
        setReplacement(a);
        setUpload(true);
        return;
      case 'preview':
        void task.run(async () => show({ asset: a, blob: await content(client, a, true) }));
        return;
      case 'archive':
        void task.run(async () => save('media.zip', await archive(client, items)));
        return;
      case 'download':
        void task.run(async () => {
          for (const x of items) save(x.file.name, await content(client, x));
        });
        return;
      default:
        setEdit({ key, items });
    }
  }
  function more(a: OxsAsset) {
    const actions = trash
      ? [
          ['restore', t('还原', 'Restore')],
          ['reference', t('业务引用', 'Reference')],
          ['purge', t('永久删除', 'Delete permanently')],
        ]
      : [
          ['move', t('移动', 'Move')],
          ['category', t('分类', 'Category')],
          ['rename', t('重命名', 'Rename')],
          ['replace', t('上传新版本', 'Upload new version')],
          ['history', t('历史版本', 'Version history')],
          ['access', t('访问权限', 'Access')],
          ['share', t('分享链接', 'Share link')],
          ['reference', t('业务引用', 'Reference')],
          ['expires', t('有效期', 'Expiration')],
          ['trash', t('移到回收站', 'Move to trash')],
        ];
    return (
      <Dropdown
        trigger={['click']}
        menu={{
          items: actions.map(([key, label]) => ({
            key,
            label,
            disabled: key === 'share' && a.file.size > 4 * 1024 * 1024,
            danger: ['trash', 'purge'].includes(key),
          })),
          onClick: ({ key }) => operation(key, [a]),
        }}
      >
        <Button size="small">{t('管理', 'Manage')}</Button>
      </Dropdown>
    );
  }
  return (
    <div className="oxs-stack">
      {ticketError && (
        <Alert
          type="warning"
          title={t(
            '上传码过期、已使用或账号不符。',
            'Upload code expired, used or for a different account.',
          )}
        />
      )}
      {!choose && (
        <Tabs
          activeKey={trash ? 'trash' : 'active'}
          onChange={(v) => filter({ ...filters, view: v })}
          items={[
            { key: 'active', label: t('全部文件', 'All files') },
            { key: 'trash', label: t('回收站', 'Trash') },
          ]}
        />
      )}
      <form
        onSubmit={(e) => {
          e.preventDefault();
          filter({ ...filters, view: search.view });
        }}
      >
        <Flex align="center" gap="small" wrap>
          {(['name', 'folder', 'category', 'reference'] as const).map((k, i) => {
            const label = [
              t('文件名', 'Filename'),
              t('目录', 'Folder'),
              t('分类', 'Category'),
              t('业务引用', 'Reference'),
            ][i];
            return (
              <Input
                key={k}
                className="oxs-filter"
                aria-label={label}
                placeholder={label}
                allowClear
                value={filters[k] ?? ''}
                onChange={(e) => updateFilters({ ...filters, [k]: e.target.value || undefined })}
              />
            );
          })}
          <Button htmlType="submit">{t('查询', 'Search')}</Button>
          <Button
            onClick={() => {
              updateFilters({});
              filter({ view: search.view });
            }}
          >
            {t('重置', 'Reset')}
          </Button>
          {!trash && !choose && (
            <>
              <Button className="oxs-end" onClick={() => openPanel('folders')}>
                {t('我的目录', 'My folders')}
              </Button>
              <Button onClick={() => openPanel('code')}>{t('扫码上传', 'Mobile upload')}</Button>
              <Button
                type="primary"
                onClick={() => {
                  setReplacement(undefined);
                  setUpload(true);
                }}
              >
                {t('上传文件', 'Upload files')}
              </Button>
            </>
          )}
        </Flex>
      </form>
      {!!selected.length && (
        <Flex gap="small" wrap align="center">
          {t('已选择 ', 'Selected ')}
          {selected.length}
          {!trash && (
            <>
              <Button onClick={() => operation('download')} loading={task.busy}>
                {t('批量下载', 'Download selected')}
              </Button>
              <Button
                loading={task.busy}
                disabled={selected.reduce((n, x) => n + x.file.size, 0) > maxSize}
                onClick={() => operation('archive')}
              >
                {t('打包 ZIP（最多 128 MiB）', 'ZIP (up to 128 MiB)')}
              </Button>
              <Button onClick={() => operation('move')}>{t('移动', 'Move')}</Button>
              <Button onClick={() => operation('category')}>{t('分类', 'Category')}</Button>
            </>
          )}
          {trash && <Button onClick={() => operation('restore')}>{t('还原', 'Restore')}</Button>}
          <Button danger onClick={() => operation(trash ? 'purge' : 'trash')}>
            {trash ? t('永久删除', 'Delete permanently') : t('移到回收站', 'Move to trash')}
          </Button>
        </Flex>
      )}
      <LoadError request={rows} lang={lang} />
      <Table
        size="small"
        rowKey={(a) => a.file.id}
        loading={rows.loading}
        dataSource={rows.data?.items}
        scroll={{ x: choose ? 510 : 790 }}
        rowSelection={
          choose
            ? undefined
            : {
                getCheckboxProps: (a) => ({ disabled: !a.file.canDelete }),
                selectedRowKeys: selected.map((a) => a.file.id),
                onChange: (_, items) => select(items),
              }
        }
        pagination={{
          current: page,
          pageSize: 20,
          total: rows.data?.total,
          showSizeChanger: false,
          hideOnSinglePage: true,
          onChange: (p) => {
            setPage(p);
            select([]);
          },
        }}
        columns={[
          {
            title: t('文件名', 'Filename'),
            render: (_, a) => (
              <details>
                <summary>{a.file.name}</summary>
                {a.module === 'temporary' && <Tag>{t('临时文件', 'Temporary')}</Tag>}
                <Typography.Text copyable>{a.file.id}</Typography.Text>
                <br />
                <Typography.Text type="secondary">{a.media || '—'} · SHA-256</Typography.Text>
                <br />
                <Typography.Text copyable>{a.file.digest}</Typography.Text>
                {a.reference && (
                  <div>
                    {t('业务引用', 'Reference')} · {a.reference}
                  </div>
                )}
                {a.expiresAt && (
                  <div>
                    {t('到期', 'Expires')} · {date(a.expiresAt, lang)}
                  </div>
                )}
              </details>
            ),
          },
          {
            title: t('位置 / 分类', 'Folder / category'),
            width: 165,
            render: (_, a) => (
              <>
                {a.folder ? (
                  <Button
                    type="link"
                    size="small"
                    onClick={() => {
                      updateFilters({ folder: a.folder });
                      filter({ folder: a.folder, view: search.view });
                    }}
                  >
                    {a.folder}
                  </Button>
                ) : (
                  '/'
                )}
                {a.category && (
                  <div>
                    <Tag>{a.category}</Tag>
                  </div>
                )}
              </>
            ),
          },
          { title: t('大小', 'Size'), width: 104, render: (_, a) => bytes(a.file.size) },
          {
            title: trash ? t('移除时间', 'Removed') : t('上传时间', 'Uploaded'),
            width: 166,
            hidden: !!choose,
            render: (_, a) => date(trash ? a.trashedAt || a.expiresAt || 0 : a.file.createdAt, lang),
          },
          {
            title: t('操作', 'Actions'),
            width: choose ? 86 : 204,
            render: (_, a) =>
              choose ? (
                <Button size="small" onClick={() => choose(a)}>
                  {t('选择', 'Select')}
                </Button>
              ) : (
                <Flex gap="small" wrap>
                  {!trash && previewable(a) && (
                    <Button size="small" disabled={task.busy} onClick={() => operation('preview', [a])}>
                      {t('预览', 'Preview')}
                    </Button>
                  )}
                  {!trash && (
                    <Button size="small" disabled={task.busy} onClick={() => operation('download', [a])}>
                      {t('下载', 'Download')}
                    </Button>
                  )}
                  {a.file.canDelete && more(a)}
                </Flex>
              ),
          },
        ]}
      />
      {panel === 'code' && (
        <UploadCode
          client={client}
          lang={lang}
          folder={search.folder}
          close={() => openPanel(undefined)}
        />
      )}
      {panel === 'folders' && (
        <Folders
          client={client}
          lang={lang}
          folder={search.folder}
          close={() => {
            openPanel(undefined);
            refresh();
          }}
          enter={(folder) => {
            openPanel(undefined);
            updateFilters({ folder });
            filter({ folder, view: search.view });
          }}
        />
      )}
      {upload && (
        <Uploader
          mobile={mobile}
          client={client}
          lang={lang}
          folder={search.folder}
          target={replacement}
          close={() => {
            setUpload(false);
            link(undefined);
            refresh();
          }}
        />
      )}
      {preview && <Preview lang={lang} {...preview} close={() => show(undefined)} />}
      {history && (
        <History
          client={client}
          lang={lang}
          asset={history}
          close={() => setHistory(undefined)}
          recover={(v) => {
            setPrevious(v);
            setHistory(undefined);
          }}
        />
      )}
      {(edit || previous) && (
        <Editor
          lang={lang}
          client={client}
          op={edit ?? { key: 'recover', items: [previous!.history] }}
          parentRevision={previous?.parent.revision}
          close={() => {
            setEdit(undefined);
            setPrevious(undefined);
          }}
          done={() => {
            setEdit(undefined);
            setPrevious(undefined);
            refresh();
          }}
        />
      )}
    </div>
  );
}

export function FilePicker({
  client,
  lang,
  choose,
  close,
}: Basic & { choose: (item: OxsAsset) => void; close: () => void }) {
  return (
    <Modal
      open
      width={830}
      title={tr(lang)('从媒体库选择文件', 'Select from media library')}
      onCancel={close}
      footer={null}
    >
      <div className="yk-oxs">
        <Media
          client={client}
          lang={lang}
          choose={(item) => {
            choose(item);
            close();
          }}
        />
      </div>
    </Modal>
  );
}
