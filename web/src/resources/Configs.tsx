import { Alert, Button, Drawer, Flex, Input, Pagination, Segmented, Select } from 'antd';
import { useCallback, useState } from 'react';
import { newKey, type Config, type Page } from '../../../sdk/typescript/src';
import { Confirm, Failure, Refresh, Rows, useAction, useRows, type BaseProps, type Text } from './shared';

const validKey = /^[a-z][a-z0-9_-]{0,62}$/;
const pageSize = 10;
type Pair = { id: string; key: string; label: string };
type Mode = 'string' | 'number' | 'boolean' | 'json';

function pair(key = '', label = ''): Pair {
  return { id: newKey(), key, label };
}
function title(kind: string, t: Text) {
  if (kind === 'dictionary') return t('字典', 'Dictionary');
  return kind === 'parameter' ? t('参数', 'Parameter') : t('设置', 'Setting');
}
function dictionary(value: unknown) {
  return Object.entries((value ?? {}) as Record<string, string>);
}
function brief(config: Config, t: Text) {
  if (config.kind === 'dictionary') {
    const entries = dictionary(config.value);
    const preview = entries
      .slice(0, 3)
      .map(([, value]) => value)
      .join(' / ');
    return (
      t(entries.length + ' 项', entries.length + ' items') +
      ' · ' +
      preview.slice(0, 96) +
      (entries.length > 3 || preview.length > 96 ? ' …' : '')
    );
  }
  const data = JSON.stringify(config.value);
  return data.length > 110 ? data.slice(0, 110) + '…' : data;
}

export function Configs({
  client,
  text: t,
  dictionary: isDict,
  writable,
}: BaseProps & {
  dictionary: boolean;
  writable: boolean;
}) {
  const [key, setKey] = useState('');
  const [match, setMatch] = useState('');
  const [kind, setKind] = useState(isDict ? 'dictionary' : 'settings');
  const [editor, setEditor] = useState<Config>();
  const [target, setTarget] = useState<Config>();
  const rows = useRows(
    useCallback(
      (page: Page) => client.configs({ ...page, kind, key: match || undefined }),
      [client, kind, match],
    ),
  );
  const search = (value: string) => {
    const next = value.trim();
    if (next === match && rows.page === 1) rows.refresh();
    setMatch(next);
    rows.change(1);
  };
  function create() {
    setEditor({ kind: kind === 'settings' ? 'parameter' : kind, key: '', revision: 0, value: '' });
  }
  return (
    <>
      <div className="yk-resource-toolbar">
        {!isDict && (
          <Segmented
            aria-label={t('配置类别', 'Category')}
            value={kind}
            options={['settings', 'parameter', 'setting'].map((v) => ({
              value: v,
              label: v === 'settings' ? t('全部', 'All') : title(v, t),
            }))}
            onChange={(v) => {
              setKind(v);
              rows.change(1);
            }}
          />
        )}
        <Input.Search
          value={key}
          maxLength={63}
          allowClear
          aria-label={t('搜索标识', 'Search keys')}
          placeholder={t('搜索标识', 'Search keys')}
          onChange={(e) => setKey(e.target.value)}
          onSearch={search}
        />
        <Flex className="yk-resource-end" gap="small" wrap>
          <Refresh text={t} state={rows} />
          {writable && (
            <Button type="primary" onClick={create}>
              {isDict ? t('新增字典', 'New dictionary') : t('新增配置', 'New configuration')}
            </Button>
          )}
        </Flex>
      </div>
      <Rows<Config>
        state={rows}
        text={t}
        rowKey={(row) => row.kind + '/' + row.key}
        columns={[
          [t('标识', 'Key'), (row) => row.key],
          ...(isDict ? [] : [[t('类别', 'Category'), (row: Config) => title(row.kind, t), 110] as const]),
          [isDict ? t('字典项', 'Entries') : t('值', 'Value'), (row) => brief(row, t)],
          [t('版本', 'Revision'), (row) => row.revision, 92],
        ]}
        actions={(row) => (
          <Flex gap="small" wrap>
            <Button size="small" onClick={() => setEditor(row)}>
              {writable ? t('编辑', 'Edit') : t('查看', 'View')}
            </Button>
            {writable && (
              <Button size="small" danger onClick={() => setTarget(row)}>
                {t('删除', 'Delete')}
              </Button>
            )}
          </Flex>
        )}
      />
      {editor && (
        <Editor
          client={client}
          text={t}
          config={editor}
          writable={writable}
          close={() => setEditor(undefined)}
          saved={(item) => {
            setEditor(undefined);
            if (!editor.revision) {
              if (kind !== 'settings' && kind !== item.kind) setKind(item.kind);
              if ((match && !item.key.includes(match)) || (rows.data?.total || 0) >= rows.size) {
                setKey(item.key);
                setMatch(item.key);
                rows.change(1);
              }
            }
            rows.refresh();
          }}
        />
      )}
      {target && writable && (
        <Confirm
          text={t}
          danger
          title={t('确认删除配置？', 'Delete this configuration?')}
          content={title(target.kind, t) + ' · ' + target.key}
          onCancel={() => setTarget(undefined)}
          onConfirm={async () => {
            await client.deleteConfig(target.kind, target.key, { revision: target.revision });
            setTarget(undefined);
            rows.refresh();
          }}
        />
      )}
    </>
  );
}

function Editor({
  client,
  text: t,
  config,
  writable,
  close,
  saved,
}: BaseProps & {
  config: Config;
  writable: boolean;
  close(): void;
  saved(item: Config): void;
}) {
  const creating = config.revision === 0;
  const [kind, setKind] = useState(config.kind);
  const [key, setKey] = useState(config.key);
  const [entries, setEntries] = useState<Pair[]>(() => {
    if (config.kind !== 'dictionary' || creating) return [pair()];
    return dictionary(config.value).map(([name, label]) => pair(name, label));
  });
  const [page, setPage] = useState(1);
  const [mode, setMode] = useState<Mode>(() => {
    if (typeof config.value === 'number') return 'number';
    if (typeof config.value === 'boolean') return 'boolean';
    return typeof config.value === 'string' ? 'string' : 'json';
  });
  const [raw, setRaw] = useState(() =>
    typeof config.value === 'string' ? config.value : JSON.stringify(config.value, null, 2),
  );
  const [checked, setChecked] = useState(config.value === true);
  const [error, setError] = useState('');
  const action = useAction();
  const start = (page - 1) * pageSize;
  const isDict = kind === 'dictionary';
  const keyLabel = t('标识', 'Key');
  const valueLabel = t('配置值', 'Value');
  const invalid = t(
    '标识需以小写字母开头，只能使用小写字母、数字、下划线和短横线，最多 63 个字符',
    'Start with a lowercase letter. Use up to 63 lowercase letters, digits, underscores or hyphens.',
  );
  const edit = (id: string, change: Partial<Pair>) =>
    setEntries(entries.map((e) => (e.id === id ? { ...e, ...change } : e)));
  const types = [
    { label: t('文本', 'Text'), value: 'string' },
    { label: t('数字', 'Number'), value: 'number' },
    { label: t('布尔', 'Boolean'), value: 'boolean' },
    ...(kind === 'setting' ? [{ label: 'JSON', value: 'json' }] : []),
  ];
  function save() {
    setError('');
    action.clear();
    if (!writable || action.busy) return;
    if (!validKey.test(key)) return setError(invalid);
    let value: unknown = raw;
    if (isDict) {
      const seen = new Set<string>();
      for (const [index, entry] of entries.entries()) {
        const row = t('第 ' + (index + 1) + ' 项 · ', 'Entry ' + (index + 1) + ' · ');
        const reject = (reason: string) => {
          setPage(Math.floor(index / pageSize) + 1);
          setError(row + reason);
        };
        if (!validKey.test(entry.key)) return reject(invalid);
        if (seen.has(entry.key)) return reject(t('字典项标识重复', 'Duplicate entry key.'));
        if (!entry.label.trim() || /[\r\n\0]/.test(entry.label) || [...entry.label].length > 128) {
          return reject(t('请填写 1 至 128 个字符的名称', 'Use a label of 1–128 characters.'));
        }
        seen.add(entry.key);
      }
      value = Object.fromEntries(entries.map((entry) => [entry.key, entry.label]));
    } else if (mode === 'boolean') {
      value = checked;
    } else if (mode !== 'string') {
      try {
        value = JSON.parse(raw, (_, item) => {
          if (
            typeof item === 'number' &&
            (!Number.isFinite(item) || (Number.isInteger(item) && !Number.isSafeInteger(item)))
          ) {
            throw new RangeError();
          }
          return item;
        });
        if (value === null || (mode === 'number' && typeof value !== 'number')) throw new Error();
      } catch {
        return setError(
          mode === 'number'
            ? t('请输入有效数字', 'Enter a valid number.')
            : t(
                '请输入有效的非空 JSON，长整数建议使用字符串',
                'Use valid, non-null JSON. Quote large integers.',
              ),
        );
      }
    }
    if (new TextEncoder().encode(JSON.stringify(value)).byteLength > 65536) {
      return setError(t('配置值不能超过 64 KiB', 'The value must not exceed 64 KiB.'));
    }
    void action.run(async () => {
      saved(await client.saveConfig(kind, key, { revision: config.revision, value }));
    });
  }
  const footer = (
    <Flex vertical gap="small">
      {error && <Alert type="error" title={error} />}
      <Failure text={t} error={action.error} />
      <Flex justify="end" gap="small">
        <Button disabled={action.busy} onClick={close}>
          {writable ? t('取消', 'Cancel') : t('关闭', 'Close')}
        </Button>
        {writable && (
          <Button type="primary" loading={action.busy} onClick={save}>
            {t('保存', 'Save')}
          </Button>
        )}
      </Flex>
    </Flex>
  );
  return (
    <Drawer
      open
      size="min(100%, 560px)"
      footer={footer}
      onClose={() => {
        if (!action.busy) close();
      }}
      title={
        creating
          ? isDict
            ? t('新增字典', 'New dictionary')
            : t('新增配置', 'New configuration')
          : title(config.kind, t) + ' · ' + config.key
      }
    >
      <Flex className="yk-resource-detail" vertical gap="small">
        {creating && !isDict && (
          <Segmented
            aria-label={t('配置类型', 'Configuration type')}
            value={kind}
            disabled={action.busy}
            onChange={(next) => {
              setKind(next);
              if (mode === 'json') setMode('string');
            }}
            options={['parameter', 'setting'].map((value) => ({ value, label: title(value, t) }))}
          />
        )}
        {creating && (
          <Flex vertical gap="small">
            <span>{keyLabel}</span>
            <Input
              aria-label={keyLabel}
              value={key}
              maxLength={63}
              disabled={action.busy}
              placeholder={isDict ? 'item_status' : 'page_size'}
              onChange={(e) => setKey(e.target.value)}
            />
          </Flex>
        )}
        {isDict ? (
          <>
            <Flex align="center" justify="space-between" wrap gap="small">
              <span>
                {t('字典项', 'Entries')} ({entries.length})
              </span>
              {writable && (
                <Button
                  size="small"
                  disabled={action.busy}
                  onClick={() => {
                    setEntries([...entries, pair()]);
                    setPage(Math.ceil((entries.length + 1) / pageSize));
                  }}
                >
                  {t('添加字典项', 'Add entry')}
                </Button>
              )}
            </Flex>
            <div className="yk-resource-dict" aria-hidden="true">
              <span>{t('字典项标识', 'Entry key')}</span>
              <span>{t('显示名称', 'Display label')}</span>
              {writable && <span />}
            </div>
            {entries.slice(start, start + pageSize).map((item, i) => {
              const index = start + i + 1;
              return (
                <div className="yk-resource-dict" key={item.id}>
                  <Input
                    value={item.key}
                    maxLength={63}
                    placeholder={t('标识', 'Key')}
                    aria-label={t('字典项标识 ', 'Entry key ') + index}
                    readOnly={!writable || action.busy}
                    onChange={(e) => edit(item.id, { key: e.target.value })}
                  />
                  <Input
                    value={item.label}
                    maxLength={128}
                    placeholder={t('名称', 'Label')}
                    aria-label={t('字典项名称 ', 'Entry label ') + index}
                    readOnly={!writable || action.busy}
                    onChange={(e) => edit(item.id, { label: e.target.value })}
                  />
                  {writable && (
                    <Button
                      type="link"
                      size="small"
                      disabled={entries.length === 1 || action.busy}
                      aria-label={t('移除字典项 ', 'Remove entry ') + index}
                      onClick={() => {
                        setEntries(entries.filter((e) => e.id !== item.id));
                        setPage(Math.min(page, Math.ceil((entries.length - 1) / pageSize)));
                      }}
                    >
                      {t('移除', 'Remove')}
                    </Button>
                  )}
                </div>
              );
            })}
            <Pagination
              hideOnSinglePage
              size="small"
              simple
              current={page}
              pageSize={pageSize}
              showSizeChanger={false}
              total={entries.length}
              onChange={setPage}
            />
          </>
        ) : (
          <>
            <Flex align="center" justify="space-between" gap="small">
              <span>{valueLabel}</span>
              <Select
                aria-label={t('值类型', 'Value type')}
                value={mode}
                options={types}
                style={{ width: 136 }}
                disabled={!writable || action.busy}
                onChange={setMode}
              />
            </Flex>
            {mode === 'boolean' ? (
              <Segmented
                aria-label={valueLabel}
                disabled={!writable || action.busy}
                options={['true', 'false']}
                value={String(checked)}
                onChange={(v) => setChecked(v === 'true')}
              />
            ) : mode === 'number' ? (
              <Input
                aria-label={valueLabel}
                value={raw}
                inputMode="decimal"
                readOnly={!writable || action.busy}
                onChange={(e) => setRaw(e.target.value)}
              />
            ) : (
              <Input.TextArea
                aria-label={valueLabel}
                value={raw}
                onChange={(e) => setRaw(e.target.value)}
                readOnly={!writable || action.busy}
                spellCheck={false}
                autoSize={{ minRows: mode === 'json' ? 8 : 3, maxRows: 15 }}
              />
            )}
          </>
        )}
      </Flex>
    </Drawer>
  );
}
