import { Button, Checkbox, Flex, Input, Modal, Popconfirm, Select, Spin, Typography } from 'antd';
import { useState } from 'react';
import type { GeneratorPattern, Spec } from '../../../sdk/typescript/src/generated';
import { LoadError, tr, useAction, useLoad, type Lang } from '../system/shared';
import type { ToolClient } from './Delta';

export function Patterns({
  lang,
  client,
  spec,
  close,
  copy,
}: {
  lang: Lang;
  client: ToolClient;
  spec: Spec;
  close: () => void;
  copy: (v: Spec) => void;
}) {
  const t = tr(lang);
  const task = useAction(lang);
  const list = useLoad(() => client.generatorPatterns(), 'all', lang);
  const [form, edit] = useState<GeneratorPattern>({
    key: '',
    title: spec.title,
    category: t('通用', 'General'),
    spec,
    arguments: [],
    revision: 0,
  });
  const patch = (v: Partial<GeneratorPattern>) => edit({ ...form, ...v });
  const [saved, choose] = useState<GeneratorPattern>();
  const select = saved?.key || '';
  const [name, setName] = useState('');
  const [title, setTitle] = useState('');
  const versions = useLoad(
    () => (select ? client.generatorPatternVersions(select) : Promise.resolve({ items: [] })),
    select,
    lang,
  );
  const open = (item: GeneratorPattern) => {
    edit(item);
    choose(item);
    setName('');
    setTitle(item.spec.title);
  };
  const fields = form.arguments ?? [];
  const pending =
    !!saved &&
    (saved.body !== form.body ||
      saved.spec !== form.spec ||
      fields.length !== (saved.arguments?.length ?? 0) ||
      fields.some(
        (arg, i) =>
          arg.key !== saved.arguments?.[i]?.key || arg.constant !== saved.arguments?.[i]?.constant,
      ));
  const setArg = (i: number, key: string, value: string) =>
    patch({ arguments: fields.map((f, index) => (i === index ? { ...f, key, value } : f)) });
  const apply = () =>
    void task.run(async () => {
      const model = await client.generatorCompose(form.key, {
        revision: form.revision,
        name,
        title,
        arguments: fields,
      });
      copy(model);
    });
  const save = () =>
    void task.run(async () => {
      const item = await client.generatorPatternSave(form.key, form);
      open(item);
      list.reload();
      versions.reload();
    }, t('模板版本已保存', 'Template version saved'));
  const initial = () => {
    choose(undefined);
    edit({
      key: '',
      title: spec.title,
      category: t('通用', 'General'),
      spec,
      arguments: [],
      revision: 0,
    });
  };
  return (
    <Modal open title={t('生成模板', 'Generation templates')} onCancel={close} width={790} footer={null}>
      <div className="ys-gen-detail">
        <LoadError request={list} lang={lang} />
        <Flex wrap align="center" gap="small">
          <Select
            aria-label={t('已保存模板', 'Saved template')}
            placeholder={t('选择分类与模板', 'Select a template')}
            style={{ flex: '1 1 185px' }}
            value={select || undefined}
            loading={list.loading}
            showSearch={{ optionFilterProp: 'label' }}
            options={list.data?.items.map((item) => ({
              value: item.key,
              label: item.category + ' / ' + item.title + ' · ' + item.key,
            }))}
            onSelect={(key) => {
              const item = list.data?.items.find((v) => v.key === key);
              if (item) open(item);
            }}
          />
          {select && (
            <Select
              aria-label={t('模板版本', 'Version')}
              value={form.revision}
              style={{ width: 110 }}
              options={versions.data?.items.map((v) => ({ label: 'v' + v.revision, value: v.revision }))}
              onSelect={(n) => {
                const item = versions.data?.items.find((v) => v.revision === n);
                if (item) open(item);
              }}
            />
          )}
          <Button onClick={initial}>{t('从当前字段创建', 'From editor')}</Button>
          {select && (
            <Button
              onClick={() => {
                choose(undefined);
                patch({ key: '', revision: 0 });
              }}
            >
              {t('复制模板', 'Duplicate')}
            </Button>
          )}
        </Flex>
        <LoadError request={versions} lang={lang} />
        {versions.loading && <Spin />}
        <Flex gap="small" wrap>
          <Input
            className="ys-gen-param"
            maxLength={63}
            placeholder={t('模板标识', 'Template key')}
            disabled={!!select}
            value={form.key}
            onChange={(e) => patch({ key: e.target.value })}
          />
          <Input
            className="ys-gen-param"
            maxLength={60}
            placeholder={t('模板名称', 'Name')}
            value={form.title}
            onChange={(e) => patch({ title: e.target.value })}
          />
          <Input
            className="ys-gen-param"
            maxLength={40}
            placeholder={t('分类', 'Category')}
            value={form.category}
            onChange={(e) => patch({ category: e.target.value })}
          />
        </Flex>
        <Flex gap="small" wrap align="center">
          <span>{form.spec.fields.map((f) => f.label + ' · ' + f.name).join(' / ')}</span>
          {select && (
            <Button size="small" onClick={() => patch({ spec })}>
              {t('使用编辑区字段', 'Replace with editor fields')}
            </Button>
          )}
        </Flex>
        <Typography.Text type="secondary">
          {t(
            '模板保存字段定义和 README 说明。可用占位符 {{module}}、{{title}}、{{route}} 或下方自定义参数。不会保存原表绑定、关联关系、菜单目录和角色。',
            'Templates store fields and a README note. Use {{module}}, {{title}}, {{route}} or a parameter below. Table bindings, relations, folders and roles are omitted.',
          )}
        </Typography.Text>
        <Input
          placeholder={t(
            '模板说明，如 {{team}} 维护 {{title}}',
            'Note, e.g. {{team}} maintains {{title}}',
          )}
          maxLength={1024}
          value={form.body ?? ''}
          onChange={(e) => patch({ body: e.target.value })}
        />
        {!!fields.length && (
          <Typography.Text type="secondary">
            {t(
              '勾选后会在 Go 与 TypeScript 中生成 Kit_参数名 字符串常量，任何能访问模块的用户均可读取。请勿填写密钥或内部资料。',
              'Checked parameters become public Kit_ string constants in Go and TypeScript. Never include secrets or private data.',
            )}
          </Typography.Text>
        )}
        {fields.map((v, i) => (
          <Flex key={i} gap="small" wrap>
            <Input
              className="ys-gen-param"
              maxLength={63}
              placeholder={t('参数名', 'Key')}
              value={v.key}
              onChange={(e) => setArg(i, e.target.value, v.value)}
            />
            <Input
              className="ys-gen-param"
              maxLength={120}
              placeholder={t('参数值', 'Value')}
              value={v.value}
              onChange={(e) => setArg(i, v.key, e.target.value)}
            />
            <Checkbox
              checked={v.constant ?? false}
              onChange={(e) =>
                patch({
                  arguments: fields.map((arg, j) =>
                    j === i ? { ...arg, constant: e.target.checked } : arg,
                  ),
                })
              }
            >
              {t('生成为公开常量', 'Export public constant')}
            </Checkbox>
            <Button onClick={() => patch({ arguments: fields.filter((_, index) => index !== i) })}>
              {t('移除', 'Remove')}
            </Button>
          </Flex>
        ))}
        <Flex gap="small" wrap justify="space-between">
          <Button
            disabled={fields.length >= 12}
            onClick={() => patch({ arguments: [...fields, { key: '', value: '' }] })}
          >
            {t('添加参数', 'Add parameter')}
          </Button>
          <Button
            type="primary"
            onClick={save}
            disabled={
              !form.key ||
              task.busy ||
              (!!select && form.revision !== list.data?.items.find((v) => v.key === select)?.revision)
            }
          >
            {t('保存模板版本', 'Save version')}
          </Button>
        </Flex>
        {select && (
          <>
            <Typography.Text>
              {pending
                ? t(
                    '字段、说明或参数名已修改，请先保存模板版本。',
                    'Save the edited fields, note or keys before applying.',
                  )
                : t(
                    '从已保存版本创建模块，可覆盖参数值。',
                    'Create a module from the saved version. Parameter values may be overridden.',
                  )}
            </Typography.Text>
            <Flex gap="small" wrap>
              <Input
                className="ys-gen-param"
                placeholder={t('新模块标识', 'New module name')}
                maxLength={40}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
              <Input
                className="ys-gen-param"
                placeholder={t('新页面标题', 'New page title')}
                maxLength={80}
                value={title}
                onChange={(e) => setTitle(e.target.value)}
              />
              <Popconfirm
                title={t('替换当前编辑区内容？', 'Replace the current editor contents?')}
                onConfirm={apply}
              >
                <Button disabled={pending || !name || !title || task.busy}>
                  {t('载入模板', 'Use template')}
                </Button>
              </Popconfirm>
            </Flex>
          </>
        )}
      </div>
    </Modal>
  );
}
