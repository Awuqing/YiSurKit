import { useRef } from 'react';
import { App, Button, Space } from 'antd';
import type { Client } from '../../../sdk/typescript/src';
import { tr, useAction, useLoad, type Lang } from '../system/feedback';

async function thumbnail(file: File) {
  if (
    !['image/png', 'image/jpeg', 'image/webp'].includes(file.type) ||
    file.size > 3 * 1024 * 1024
  )
    throw new Error('image');
  const image = await createImageBitmap(file);
  try {
    const side = Math.min(image.width, image.height);
    const canvas = document.createElement('canvas');
    canvas.height = canvas.width = 80;
    const context = canvas.getContext('2d');
    if (!context || !side) throw new Error('image');
    context.drawImage(
      image,
      (image.width - side) / 2,
      (image.height - side) / 2,
      side,
      side,
      0,
      0,
      80,
      80
    );
    return canvas.toDataURL('image/png');
  } finally {
    image.close();
  }
}

export default function AvatarEditor({
  client,
  lang,
  saved,
}: {
  client: Client;
  lang: Lang;
  saved: (data: string) => void;
}) {
  const picker = useRef<HTMLInputElement>(null);
  const t = tr(lang);
  const { message } = App.useApp();
  const { run, busy } = useAction(lang);
  const q = useLoad(() => client.avatar(), 'avatar', lang);
  const update = (file?: File) =>
    void run(async () => {
      if (!q.data) return;
      let data = '';
      if (file)
        try {
          data = await thumbnail(file);
        } catch {
          message.error(
            t(
              '请选择 3 MB 以内的 PNG、JPG 或 WebP 图片',
              'Choose a PNG, JPEG or WebP image up to 3 MB.'
            )
          );
          return;
        }
      try {
        const v = await client.saveAvatar({ data, revision: q.data.revision });
        saved(v.data);
        message.success(t('头像已更新', 'Avatar updated'));
      } finally {
        q.reload();
      }
    });
  return (
    <div className="yk-avatar-editor">
      <Space>
        {q.data?.data && (
          <img
            src={q.data.data}
            width={44}
            height={44}
            alt={t('头像', 'Avatar')}
          />
        )}
        <input
          ref={picker}
          type="file"
          hidden
          aria-label={t('头像图片', 'Avatar image')}
          accept="image/png,image/jpeg,image/webp"
          onChange={(event) => {
            const file = event.target.files?.[0];
            event.target.value = '';
            if (file) update(file);
          }}
        />
        {q.error ? (
          <Button onClick={q.reload}>
            {t('重试读取头像', 'Retry avatar')}
          </Button>
        ) : (
          <Button
            loading={busy}
            disabled={!q.data}
            onClick={() => picker.current?.click()}
          >
            {t('更换头像', 'Change avatar')}
          </Button>
        )}
        {q.data?.data && (
          <Button type="text" disabled={busy} onClick={() => update()}>
            {t('移除头像', 'Remove avatar')}
          </Button>
        )}
      </Space>
    </div>
  );
}
