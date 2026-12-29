import { Alert, Button, Checkbox, Flex, Input, InputNumber, Select, Space, Typography } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { bytes } from '../../resources/shared';
import { tr, type Lang } from '../../system/shared';

export function ImageOptions({
  file,
  lang,
  apply,
}: {
  file: File;
  lang: Lang;
  apply: (file: File) => void;
}) {
  const t = tr(lang);
  const canvas = useRef<HTMLCanvasElement>(null);
  const [source, load] = useState<ImageBitmap>();
  const [cropped, crop] = useState(false);
  const [size, scale] = useState(1280);
  const [quality, compress] = useState(85);
  const [extension, convert] = useState('webp');
  const [mark, stamp] = useState('');
  const [error, alert] = useState(false);
  const [result, ready] = useState<File>();
  useEffect(() => {
    let active = true;
    let image: ImageBitmap | undefined;
    createImageBitmap(file).then(
      (v) => {
        if (!active || v.width * v.height > 32000000) {
          v.close();
          if (active) alert(true);
          return;
        }
        image = v;
        load(v);
      },
      () => active && alert(true),
    );
    return () => {
      active = false;
      image?.close();
    };
  }, [file]);
  useEffect(() => {
    const el = canvas.current;
    const ctx = el?.getContext('2d');
    if (!source || !el || !ctx) return;
    let active = true;
    const edge = Math.min(source.width, source.height);
    const w = cropped ? edge : source.width,
      h = cropped ? edge : source.height;
    const ratio = Math.min(1, Math.max(16, Math.min(size, 4096)) / Math.max(w, h));
    el.width = Math.max(1, Math.round(w * ratio));
    el.height = Math.max(1, Math.round(h * ratio));
    if (extension === 'jpeg') {
      ctx.fillStyle = '#fff';
      ctx.fillRect(0, 0, el.width, el.height);
    }
    ctx.drawImage(
      source,
      (source.width - w) / 2,
      (source.height - h) / 2,
      w,
      h,
      0,
      0,
      el.width,
      el.height,
    );
    if (mark.trim()) {
      const pad = Math.max(3, Math.round(el.width / 45));
      ctx.font = Math.max(10, Math.round(el.width / 35)) + 'px ' + getComputedStyle(el).fontFamily;
      ctx.fillStyle = 'rgba(255,255,255,.85)';
      ctx.strokeStyle = 'rgba(0,0,0,.65)';
      ctx.textAlign = 'right';
      ctx.textBaseline = 'bottom';
      ctx.strokeText(mark, el.width - pad, el.height - pad, el.width - pad * 2);
      ctx.fillText(mark, el.width - pad, el.height - pad, el.width - pad * 2);
    }
    ready(undefined);
    el.toBlob(
      (blob) => {
        if (!active) return;
        if (!blob || blob.type !== 'image/' + extension) {
          alert(true);
          return;
        }
        ready(
          new File([blob], file.name.replace(/\.[^.]+$/, '') + '.' + extension, { type: blob.type }),
        );
      },
      'image/' + extension,
      quality / 100,
    );
    return () => {
      active = false;
    };
  }, [source, size, mark, quality, cropped, file, extension]);
  return (
    <Space orientation="vertical" size="small">
      {error && (
        <Alert
          type="warning"
          title={t(
            '无法转换该图片，请选择其他格式或直接上传。',
            'Cannot convert. Try another format or upload the original.',
          )}
        />
      )}
      <canvas ref={canvas} className="oxs-thumb" />
      <Flex wrap gap="small" align="center">
        <Checkbox checked={cropped} onChange={(e) => crop(e.target.checked)}>
          {t('居中裁为正方形', 'Crop to square')}
        </Checkbox>
        <Select
          value={extension}
          onChange={(e) => {
            convert(e);
            alert(false);
          }}
          options={['webp', 'jpeg', 'png'].map((value) => ({ value, label: value.toUpperCase() }))}
        />
        <Button size="small" onClick={() => scale(180)}>
          {t('缩略图', 'Thumbnail')}
        </Button>
      </Flex>
      <Flex wrap gap="small" align="center">
        {t('最长边', 'Long side')}{' '}
        <InputNumber value={size} min={16} max={4096} precision={0} onChange={(v) => scale(v ?? 1280)} />{' '}
        px
        {extension !== 'png' && (
          <>
            {t('质量', 'Quality')}
            <InputNumber
              value={quality}
              min={1}
              max={100}
              precision={0}
              onChange={(v) => compress(v ?? 85)}
            />
            %
          </>
        )}
      </Flex>
      <Input
        placeholder={t('右下角水印（可选）', 'Watermark (optional)')}
        value={mark}
        maxLength={48}
        onChange={(e) => stamp(e.target.value)}
      />
      {result && (
        <Flex gap="small" wrap align="center">
          <Typography.Text type="secondary">
            {bytes(file.size)} → {bytes(result.size)} · {result.name}
          </Typography.Text>
          <Button onClick={() => apply(result)}>{t('使用处理结果', 'Use edited image')}</Button>
        </Flex>
      )}
    </Space>
  );
}
