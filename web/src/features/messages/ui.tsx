import { Tag } from 'antd';
import { tr, type Lang } from '../../system/shared';

export const reportKey = 'designer_ready';

export const summary = (lang: Lang) => {
  const t = tr(lang);
  const label: Record<string, string> = {
    inbox: t('站内信', 'Inbox'),
    email: t('邮件', 'Email'),
    sms: t('短信', 'SMS'),
    webhook: 'Webhook',
    push: t('移动推送', 'Mobile push'),
    wecom: t('企业微信', 'WeCom'),
    dingtalk: t('钉钉', 'DingTalk'),
    feishu: t('飞书', 'Feishu'),
    all: t('全站用户', 'All users'),
    self: t('仅自己（测试）', 'Only me (test)'),
    role: t('指定角色', 'Roles'),
    user: t('指定用户', 'Users'),
    unit: t('指定部门', 'Departments'),
    group: t('用户组或岗位', 'Groups or positions'),
    waiting: t('等待投递', 'Waiting'),
    queued: t('已入队', 'Queued'),
    sending: t('发送中', 'Sending'),
    submitted: t('已提交', 'Submitted'),
    delivered: t('已送达', 'Delivered'),
    failed: t('失败', 'Failed'),
    skipped: t('已跳过', 'Skipped'),
    canceled: t('已取消', 'Canceled'),
    unknown: t('结果未知', 'Unknown'),
    scheduled: t('待发布', 'Scheduled'),
    published: t('已发布', 'Published'),
    recalled: t('已撤回', 'Recalled'),
    expired: t('已过期', 'Expired'),
    security: t('账号安全', 'Account security'),
    workflow: t('审批', 'Approvals'),
    designer: t('报表订阅', 'Report subscriptions'),
    notice: t('公告', 'Announcement'),
    alarm: t('告警', 'Alert'),
    preference: t('用户偏好', 'User preference'),
    contact: t('未绑定联系方式', 'Contact required'),
    disabled: t('账号已停用', 'Inactive account'),
    unavailable: t('渠道未配置', 'Missing channel'),
    rejected: t('渠道拒绝', 'Rejected'),
    interrupted: t('中断', 'Interrupted'),
    uncertain: t('待核对', 'Check receipt'),
    receipt: t('已核对回执', 'Reconciled'),
    relay: t('已核验中继回执', 'Signed receipt verified'),
    manual: t('手工补发', 'Manual retry'),
    throttled: t('频率限制', 'Rate limit'),
    quiet: t('免打扰', 'Quiet hours'),
    retry: t('安排重试', 'Retry scheduled'),
    attachment: t('附件不可用', 'Attachment unavailable'),
    template: t('模板错误', 'Invalid template'),
  };
  const text = (v: string) => (Object.hasOwn(label, v) ? label[v] : v);
  const options = (keys: string[]) =>
    keys.map((value) => ({ value, label: text(value) }));
  const status = (v: string) => (
    <Tag
      color={
        v === 'failed' || v === 'unknown'
          ? 'red'
          : v === 'delivered' || v === 'published'
          ? 'green'
          : undefined
      }
    >
      {text(v)}
    </Tag>
  );
  const priority = [
    t('普通', 'Normal'),
    t('重要', 'Important'),
    t('紧急', 'Urgent'),
  ];
  return { t, text, options, status, priority };
};
export const emitInbox = () => window.dispatchEvent(new Event('kit:inbox'));
export const languages = [
  { label: '简体中文', value: 'zh-CN' },
  { label: 'English', value: 'en-US' },
];
export const block = {
  whiteSpace: 'pre-wrap',
  overflowWrap: 'anywhere',
} as const;
export const keyRule = { required: true, pattern: /^[a-z][a-z0-9_-]{0,62}$/ };
