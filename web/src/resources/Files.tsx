import { Alert, Button, Flex, Input } from 'antd';
import { useCallback, useRef, useState } from 'react';
import type { File as StoredFile, FileQuery, Page } from '../../../sdk/typescript/src';
import { bytes, Confirm, date, Failure, Refresh, Rows, useAction, useRows, type BaseProps } from './shared';

const limit = 4 * 1024 * 1024;

function validName(name: string) {
  return (
    name.trim() !== '' &&
    name !== '.' &&
    name !== '..' &&
    !/[\\/\r\n\0]/.test(name) &&
    [...name].length <= 128
  );
}

function contents(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = reader.onabort = () => reject(new Error('read_failed'));
    reader.onload = () => {
      const data = String(reader.result).split(',')[1];
      if (!data) reject(new Error('read_failed'));
      else resolve(data);
    };
    reader.readAsDataURL(file);
  });
}

function download(file: StoredFile, encoded: string) {
  if (
    !validName(file.name) ||
    !file.size ||
    file.size > limit ||
    encoded.length > Math.ceil(limit / 3) * 4
  ) {
    throw new Error('invalid_file');
  }
  const binary = atob(encoded);
  if (binary.length !== file.size) throw new Error('invalid_size');
  const data = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) data[i] = binary.charCodeAt(i);
  const href = URL.createObjectURL(new Blob([data], { type: 'application/octet-stream' }));
  const anchor = document.createElement('a');
  try {
    anchor.href = href;
    anchor.download = file.name;
    document.body.append(anchor);
    anchor.click();
  } finally {
    anchor.remove();
    setTimeout(() => URL.revokeObjectURL(href), 30_000);
  }
}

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
  const ownerId = t('所有者 ID', 'Owner ID');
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
        t('请检查文件名，最多 128 个字符', 'Check the filename. Use up to 128 characters.'),
      );
    if (!file.size || file.size > limit)
      return setInvalid(t('请选择 4 MiB 以内的非空文件', 'Choose a non-empty file of up to 4 MiB.'));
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
          <Refresh text={t} state={rows} />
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
          [filename, (row) => row.name],
          [t('大小', 'Size'), (row) => bytes(row.size), 100],
          [ownerId, (row) => row.ownerId],
          [t('上传时间', 'Uploaded'), (row) => date(row.createdAt), 172],
          [
            t('校验信息', 'Integrity'),
            (row) => (
              <details>
                <summary>SHA-256</summary>
                <span>{row.digest}</span>
              </details>
            ),
            132,
          ],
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
          title={t('确认删除私有文件？', 'Delete this private file?')}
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
