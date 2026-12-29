import { useState } from 'react';
import { Button, Drawer, Form, Input, Modal, Select } from 'antd';
import type {
  ModuleInfo,
  ModuleChange,
  ScaffoldFiles,
} from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import {
  Rows,
  LoadError,
  useLoad,
  useAction,
  tr,
  pageSize,
  date,
} from '../../system/shared';

type Props = Pick<FeatureProps, 'client' | 'lang'> & { close(): void };

export function ModuleHistory({
  client,
  lang,
  items,
  close,
}: Props & { items: ModuleInfo[] }) {
  const t = tr(lang);
  const [module, filter] = useState<string>();
  const [page, move] = useState(1);
  const q = useLoad(
    () =>
      client.moduleHistory({
        module,
        limit: pageSize,
        offset: (page - 1) * pageSize,
      }),
    JSON.stringify([module, page]),
    lang
  );
  const actions: Record<string, string> = {
    install: t('安装', 'Installed'),
    upgrade: t('升级', 'Updated'),
    disable: t('停用', 'Disabled'),
    enable: t('启用', 'Enabled'),
    uninstall: t('卸载', 'Uninstalled'),
  };
  const version = (v: ModuleChange) =>
    v.previous && v.previous !== v.version
      ? v.previous + ' → ' + v.version
      : v.version;
  return (
    <Drawer
      title={t('模块变更记录', 'Module changes')}
      open
      onClose={close}
      size="large"
    >
      <div className="yk-toolbar">
        <Select
          aria-label={t('选择模块', 'Filter modules')}
          style={{ minWidth: 168 }}
          showSearch={{ optionFilterProp: 'label' }}
          value={module}
          allowClear
          placeholder={t('全部模块', 'All modules')}
          options={items.map((v) => ({
            label: t(v.name, v.key),
            value: v.key,
          }))}
          onChange={(value) => {
            filter(value);
            move(1);
          }}
        />
        <Button onClick={q.reload} loading={q.loading}>
          {t('刷新', 'Refresh')}
        </Button>
      </div>
      <LoadError request={q} lang={lang} />
      <Rows<ModuleChange>
        lang={lang}
        page={page}
        onChange={move}
        rows={q.data?.items}
        total={q.data?.total}
        loading={q.loading}
        rowKey={(v) => v.id}
        columns={[
          { title: t('变更时间', 'Time'), render: (_, v) => date(v.at, lang) },
          { title: t('模块', 'Module'), render: (_, v) => t(v.name, v.key) },
          {
            title: t('操作', 'Action'),
            render: (_, v) => actions[v.action] || v.action,
          },
          { title: t('版本', 'Version'), render: (_, v) => version(v) },
        ]}
        compact={(v) => (
          <>
            <div>
              {t(v.name, v.key)} · {actions[v.action] || v.action} ·{' '}
              {version(v)}
            </div>
            <span className="yk-muted">{date(v.at, lang)}</span>
          </>
        )}
      />
    </Drawer>
  );
}

export function NewPlugin({ client, lang, close }: Props) {
  const t = tr(lang);
  const [form] = Form.useForm<{ title: string; key: string }>();
  const { run, busy } = useAction(lang);
  const [preview, show] = useState<ScaffoldFiles>();
  const submit = (values: { title: string; key: string }) =>
    void run(
      async () => {
        const next = await client.scaffoldPlugin({
          ...values,
          preview: !preview,
        });
        if (!preview) show(next);
        else close();
      },
      preview
        ? t('已生成，重新构建后可选择插件', 'Rebuild to use the new plugin')
        : undefined
    );
  return (
    <Modal
      title={t('新建插件', 'Create plugin')}
      open
      onCancel={busy ? undefined : close}
      onOk={() => form.submit()}
      confirmLoading={busy}
      okText={
        preview ? t('确认生成', 'Generate') : t('预览文件', 'Preview files')
      }
      cancelText={t('取消', 'Cancel')}
    >
      <Form
        layout="vertical"
        form={form}
        onFinish={submit}
        onValuesChange={() => show(undefined)}
        disabled={busy}
        requiredMark={false}
      >
        <Form.Item
          name="title"
          label={t('插件名称', 'Plugin name')}
          rules={[
            {
              required: true,
              whitespace: true,
              message: t('请填写名称', 'Enter a name'),
            },
          ]}
        >
          <Input placeholder={t('如 工作便笺', 'Work notes')} maxLength={32} />
        </Form.Item>
        <Form.Item
          name="key"
          label={t('插件标识', 'Plugin key')}
          rules={[
            {
              required: true,
              pattern: /^[a-z][a-z0-9]*(?:_[a-z0-9]+)*$/,
              message: t(
                '用小写字母开头，可含数字或下划线',
                'Start with a lowercase letter, use digits and underscores as needed'
              ),
            },
          ]}
        >
          <Input placeholder="work_notes" maxLength={40} />
        </Form.Item>
      </Form>
      {preview ? (
        <div style={{ overflowWrap: 'anywhere' }}>
          {preview.files.map((f) => (
            <div key={f}>{f}</div>
          ))}
          <p>GET / PUT · {preview.route}</p>
          <div className="yk-muted">{preview.permissions.join(' · ')}</div>
        </div>
      ) : (
        <span className="yk-muted">
          {t(
            '用个人便笺示例生成页面、接口和权限。已有文件会保留。',
            'Start with a personal notes page, API and permissions. Existing files are preserved.'
          )}
        </span>
      )}
    </Modal>
  );
}
