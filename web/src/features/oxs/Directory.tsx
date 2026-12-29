import {
  Alert,
  Button,
  Checkbox,
  Flex,
  Form,
  Input,
  InputNumber,
  Modal,
  QRCode,
  Select,
  Typography,
} from 'antd';
import { useState } from 'react';
import type { OxsFolder, OxsTicketInfo } from '../../../../sdk/typescript/src';
import { date, LoadError, tr, useAction, useLoad } from '../../system/shared';
import type { FeatureProps } from '../shared';

type Props = Pick<FeatureProps, 'client' | 'lang'> & { folder?: string; close: () => void };

export function Folders({
  client,
  lang,
  folder,
  close,
  enter,
}: Props & { enter: (path: string) => void }) {
  const t = tr(lang);
  const initial: OxsFolder = { path: folder ?? '', access: 'private', revision: 0 };
  const [chosen, setCurrent] = useState<OxsFolder>();
  const [multi, batch] = useState(false);
  const [picked, select] = useState<string[]>([]);
  const [target, setTarget] = useState('');
  const [action, setAction] = useState('set');
  const list = useLoad(() => client.oxsFolders(), 'directories', lang);
  const task = useAction(lang);
  const values = list.data?.items ?? [];
  const current = chosen ?? values.find((x) => x.path === initial.path) ?? initial;
  const original = values.find((x) => x.path === current.path);
  const mode = current.access;
  const needs = ['user', 'unit', 'role'].includes(mode);
  const update = (path: string) => {
    setCurrent(values.find((x) => x.path === path) ?? { ...initial, path });
    setAction('set');
    setTarget('');
  };
  const submit = () =>
    void task.run(async () => {
      await client.oxsFolder({
        path: multi ? '' : current.path,
        revision: multi ? 0 : original?.revision ?? 0,
        items: multi
          ? values
              .filter((v) => picked.includes(v.path))
              .map((v) => ({ path: v.path, revision: v.revision }))
          : undefined,
        action,
        target: action === 'move' ? target : '',
        access: mode,
        subject: needs ? current.subject : '',
      });
      close();
    }, t('目录已更新', 'Folder updated'));
  const options = [
    ['private', t('本人和管理员', 'Owner and admins')],
    ['scope', t('继承角色范围', 'Role scope')],
    ['tenant', t('本站文件用户', 'File users on this site')],
    ['user', t('指定用户', 'Specific user')],
    ['unit', t('指定部门', 'Specific department')],
    ['role', t('指定角色', 'Specific role')],
  ].map(([value, label]) => ({ value, label }));
  return (
    <Modal
      open
      title={t('我的目录', 'My folders')}
      onCancel={close}
      okText={action === 'remove' ? t('移除空目录', 'Remove empty folder') : t('应用', 'Apply')}
      onOk={submit}
      confirmLoading={task.busy}
      okButtonProps={{
        disabled:
          (multi ? !picked.length : !current.path) ||
          list.loading ||
          !!list.error ||
          (action === 'set' && needs && !current.subject) ||
          (!multi && action === 'move' && !target),
        danger: action === 'remove',
      }}
    >
      <LoadError request={list} lang={lang} />
      <Form layout="vertical">
        {!!values.length && (
          <Form.Item>
            <Checkbox
              checked={multi}
              onChange={(e) => {
                batch(e.target.checked);
                setAction('set');
                setTarget('');
                setCurrent(initial);
                select([]);
              }}
            >
              {t('批量处理目录', 'Batch folders')}
            </Checkbox>
          </Form.Item>
        )}
        {multi ? (
          <Form.Item
            label={t('选择目录', 'Select folders')}
            extra={t(
              '最多 20 个独立目录。请勿同时选中父子目录。任一目录冲突会取消整批变更。',
              'Up to 20 independent folders. Do not mix parent and child folders. A conflict cancels the entire batch.',
            )}
          >
            <Select
              aria-label={t('批量选择目录', 'Select multiple folders')}
              mode="multiple"
              maxCount={20}
              showSearch={{ optionFilterProp: 'label' }}
              value={picked}
              onChange={select}
              options={values.map((x) => ({ value: x.path, label: x.path }))}
            />
          </Form.Item>
        ) : (
          <>
            <Form.Item label={t('选择目录', 'Select folder')}>
              <Flex gap="small">
                <Select
                  showSearch={{ optionFilterProp: 'label' }}
                  style={{ flex: 1 }}
                  placeholder={t('新建或登记目录', 'New or existing path')}
                  onChange={update}
                  value={original?.path}
                  options={values.map((x) => ({ value: x.path, label: x.path }))}
                />
                <Button disabled={!current.path} onClick={() => enter(current.path)}>
                  {t('查看文件', 'Open files')}
                </Button>
              </Flex>
            </Form.Item>
            <Form.Item label={t('完整路径', 'Full path')}>
              <Input
                maxLength={256}
                value={current.path}
                onChange={(e) => update(e.target.value)}
                placeholder="project/2026"
              />
            </Form.Item>
          </>
        )}
        {(original || multi) && (
          <Form.Item label={t('操作', 'Action')}>
            <Select
              value={action}
              onChange={setAction}
              options={[
                { value: 'set', label: t('设置权限', 'Set access') },
                { value: 'move', label: t('移动整个目录', 'Move directory tree') },
                { value: 'remove', label: t('移除空目录', 'Remove empty folder') },
              ]}
            />
          </Form.Item>
        )}
        {action === 'move' && (
          <Form.Item
            label={
              multi
                ? t('目标父目录（留空为根目录）', 'Target parent (empty for root)')
                : t('目标完整路径', 'Destination path')
            }
          >
            <Input value={target} onChange={(e) => setTarget(e.target.value)} maxLength={256} />
          </Form.Item>
        )}
        {action === 'set' && (
          <>
            <Form.Item label={t('目录权限', 'Access')}>
              <Select
                options={options}
                value={mode}
                onChange={(v) => setCurrent({ ...current, access: v, subject: '' })}
              />
            </Form.Item>
            {needs && (
              <Form.Item label={t('用户 ID、部门或角色标识', 'User ID, department or role key')}>
                <Input
                  value={current.subject ?? ''}
                  onChange={(e) => setCurrent({ ...current, subject: e.target.value })}
                />
              </Form.Item>
            )}
            <Alert
              type="warning"
              title={t(
                '将更新本人在该目录及所有子目录中的文件权限。新文件沿用最近一级目录的设置。',
                'Applies to your files in this folder and its subfolders. New files inherit the closest folder setting.',
              )}
            />
          </>
        )}
      </Form>
    </Modal>
  );
}

export function UploadCode({ client, lang, folder, close }: Props) {
  const t = tr(lang);
  const [path, setPath] = useState(folder ?? '');
  const [reference, bind] = useState('');
  const [minutes, duration] = useState(10);
  const [ticket, save] = useState<OxsTicketInfo>();
  const task = useAction(lang);
  const create = () =>
    void task.run(async () =>
      save(
        await client.oxsTicket({
          folder: path.trim(),
          reference: reference.trim(),
          expiresIn: minutes * 60,
        }),
      ),
    );
  return (
    <Modal
      open
      title={t('扫码上传', 'Mobile upload')}
      onCancel={close}
      onOk={ticket ? close : create}
      okText={ticket ? t('完成', 'Done') : t('生成上传码', 'Generate QR code')}
      confirmLoading={task.busy}
    >
      {ticket?.path ? (
        <Flex vertical gap="middle" align="center">
          <QRCode value={location.origin + ticket.path} size={224} />
          <Typography.Text>
            {t(
              '请在手机上用同一账号登录后上传一个文件。',
              'Sign in with the same account on mobile to upload one file.',
            )}
          </Typography.Text>
          <Typography.Text type="secondary">
            {t('有效期至 ', 'Expires ')}
            {date(ticket.expiresAt, lang)}
          </Typography.Text>
        </Flex>
      ) : (
        <Form layout="vertical">
          <Form.Item label={t('目标目录', 'Target folder')}>
            <Input value={path} maxLength={256} onChange={(e) => setPath(e.target.value)} />
          </Form.Item>
          <Form.Item label={t('业务引用（可选）', 'Business reference (optional)')}>
            <Input value={reference} maxLength={128} onChange={(e) => bind(e.target.value)} />
          </Form.Item>
          <Form.Item label={t('有效分钟数', 'Validity in minutes')}>
            <InputNumber
              min={1}
              max={60}
              precision={0}
              value={minutes}
              onChange={(n) => duration(n ?? 10)}
            />
          </Form.Item>
        </Form>
      )}
    </Modal>
  );
}
