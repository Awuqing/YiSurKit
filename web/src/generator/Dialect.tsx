import { Alert, Button, Flex, Modal, Select, Spin, theme } from 'antd';
import { useState } from 'react';
import type { Spec } from '../../../sdk/typescript/src/generated';
import type { ToolClient } from './Delta';
import { LoadError, tr, useLoad, type Lang } from '../system/shared';

const engines = [
  { value: 'sqlite', label: 'SQLite' },
  { value: 'mysql', label: 'MySQL' },
  { value: 'postgres', label: 'PostgreSQL' },
  { value: 'sqlserver', label: 'SQL Server' },
  { value: 'oracle', label: 'Oracle 19c' },
  { value: 'dm8', label: 'DM8' },
  { value: 'kingbase', label: 'KingbaseES V8' },
  { value: 'opengauss', label: 'openGauss' },
];

export function Dialect({
  client,
  lang,
  spec,
  close,
}: {
  client: ToolClient;
  lang: Lang;
  spec: Spec;
  close: () => void;
}) {
  const t = tr(lang);
  const { token } = theme.useToken();
  const [driver, choose] = useState('sqlite');
  const request = useLoad(
    () => client.generatorDialect({ spec, driver }),
    JSON.stringify([spec, driver]),
    lang,
  );
  const file = request.data;
  const native = ['sqlite', 'mysql', 'postgres'].includes(driver);
  function save() {
    if (!file) return;
    const url = URL.createObjectURL(new Blob([file.content], { type: 'text/plain;charset=utf-8' }));
    const a = document.createElement('a');
    a.href = url;
    a.download = file.path;
    a.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  return (
    <Modal open title={t('数据库脚本', 'Database scripts')} onCancel={close} footer={null} width={880}>
      <div className="ys-gen-detail">
        <Flex gap="small" align="center" wrap>
          <Select
            value={driver}
            style={{ width: 190 }}
            aria-label={t('目标数据库', 'Target database')}
            options={engines}
            onChange={choose}
          />
          <Button onClick={save} disabled={!file}>
            {t('下载 SQL', 'Download SQL')}
          </Button>
          {file && <span>{file.path}</span>}
        </Flex>
        <Alert
          type={native ? 'info' : 'warning'}
          title={
            native
              ? t(
                  '与源码包中的迁移一致。预览和下载不会执行 SQL。',
                  'Same migration as the source package. Preview and download do not execute SQL.',
                )
              : t(
                  '仅供离线建新表。请在目标库核对兼容模式、字符集、字段长度和索引限制。',
                  'Offline schema for a new table only. Check compatibility mode, character set, lengths and index limits first.',
                )
          }
        />
        <LoadError request={request} lang={lang} />
        {request.loading && <Spin />}
        {file && (
          <pre
            className="ys-gen-code"
            style={{ borderColor: token.colorBorderSecondary, maxHeight: '60vh', flex: 'auto' }}
          >
            {file.content}
          </pre>
        )}
      </div>
    </Modal>
  );
}
