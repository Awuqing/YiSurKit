import { Alert, Button, Flex, Input } from 'antd';
import { useCallback, useRef, useState } from 'react';
import type { File as StoredFile, FileQuery, Page } from '../../../sdk/typescript/src';
import {
  bytes,
  Confirm,
  date,
  Failure,
  Reference,
  Rows,
  useAction,
  useRows,
  type BaseProps,
} from './shared';

import { contents, download, limit, validName } from './fileData';

export function Files({ client, text: t }: BaseProps) {
  const [query, setQuery] = useState<FileQuery>({});
  const [name, setName] = useState('');
  const [owner, setOwner] = useState('');
  const [target, setTarget] = useState<StoredFile>();
  const [invalid, setInvalid] = useState('');
  const [loading, setLoading] = useState('');
  const chooser = useRef<HTMLInputElement>(null);
  const action = useAction();
  const rows = useRows(useCallback((page: Page) => client.files({ ...page, ...query }), [client, query]));
  const filename = t('文件名', 'Filename');
  const ownerId = t('上传者 ID', 'Uploader ID');
  function search(reset = false) {
    if (reset) {
      setName('');
      setOwner('');
    }
    setQuery(reset ? {} : { name: name.trim() || undefined, ownerId: owner.trim() || undefined });
    rows.change(1);
  }
  function upload(file: File) {
    action.clear();
    setInvalid('');
    if (!validName(file.name))
      return setInvalid(
        t('请重新命名文件，最多 128 个字符', 'Rename the file using up to 128 characters.'),
      );
    if (!file.size) return setInvalid(t('文件为空，请重新选择', 'This file is empty. Choose another.'));
    if (file.size > limit) return setInvalid(t('文件不能超过 4 MiB', 'Choose a file up to 4 MiB.'));
    setLoading('upload');
    void action.run(async () => {
      await client.upload({ name: file.name, data: await contents(file) });
      search(true);
    });
  }
  function save(row: StoredFile) {
    setLoading(row.id);
    setInvalid('');
    void action.run(async () => {
      const result = await client.download(row.id);
      if (result.file.id !== row.id || result.file.digest !== row.digest) throw new Error('file_changed');
      download(row, result.data);
    });
  }
  return (
    <>
      <form
        className="yk-resource-toolbar"
        onSubmit={(event) => {
          event.preventDefault();
          search();
        }}
      >
        <Input
          aria-label={filename}
          placeholder={filename}
          value={name}
          allowClear
          maxLength={128}
          onChange={(e) => setName(e.target.value)}
        />
        <Input
          aria-label={ownerId}
          placeholder={ownerId}
          value={owner}
          allowClear
          maxLength={64}
          onChange={(e) => setOwner(e.target.value)}
        />
        <Button htmlType="submit" loading={rows.busy}>
          {t('查询', 'Search')}
        </Button>
        {(query.name || query.ownerId || name || owner) && (
          <Button onClick={() => search(true)}>{t('重置', 'Reset')}</Button>
        )}
        <Flex align="center" gap="small" wrap className="yk-resource-end">
          <input
            ref={chooser}
            type="file"
            aria-label={t('选择文件', 'Choose file')}
            hidden
            onChange={(e) => {
              const file = e.target.files?.[0];
              e.target.value = '';
              if (file) upload(file);
            }}
          />
          <Button
            type="primary"
            title={t('单个文件最多 4 MiB', 'Up to 4 MiB per file')}
            loading={action.busy && loading === 'upload'}
            disabled={action.busy}
            onClick={() => chooser.current?.click()}
          >
            {t('上传文件', 'Upload file')}
          </Button>
        </Flex>
      </form>
      {invalid && <Alert type="error" title={invalid} />}
      <Failure error={action.error} text={t} />
      <Rows<StoredFile>
        text={t}
        state={rows}
        rowKey={(row) => row.id}
        columns={[
          [
            filename,
            (row) => (
              <details>
                <summary title={t('查看文件校验值', 'Show checksum')}>{row.name}</summary>
                <div className="yk-resource-muted">{t('文件校验值', 'Checksum')} · SHA-256</div>
                <span className="yk-resource-value">{row.digest}</span>
              </details>
            ),
          ],
          [t('大小', 'Size'), (row) => bytes(row.size), 100],
          [t('上传时间', 'Uploaded'), (row) => date(row.createdAt), 174],
          [ownerId, (row) => <Reference value={row.ownerId} />],
        ]}
        actions={(row) => (
          <Flex gap="small" wrap>
            <Button
              size="small"
              loading={action.busy && loading === row.id}
              disabled={action.busy}
              onClick={() => save(row)}
            >
              {t('下载', 'Download')}
            </Button>
            {row.canDelete && (
              <Button size="small" danger disabled={action.busy} onClick={() => setTarget(row)}>
                {t('删除', 'Delete')}
              </Button>
            )}
          </Flex>
        )}
      />
      {target?.canDelete && (
        <Confirm
          text={t}
          danger
          title={t('删除这个文件？', 'Delete this file?')}
          content={target.name + ' · ' + bytes(target.size)}
          onCancel={() => setTarget(undefined)}
          onConfirm={async () => {
            await client.deleteFile(target.id);
            setTarget(undefined);
            rows.refresh();
          }}
        />
      )}
    </>
  );
}
