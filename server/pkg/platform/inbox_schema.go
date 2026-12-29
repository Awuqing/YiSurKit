package platform

// 保留初始收件箱迁移，升级时既有消息默认为不置顶、无需确认、不设过期时间。
const messageSchema = `
ALTER TABLE kit_inbox ADD COLUMN expires_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE kit_inbox ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0;
ALTER TABLE kit_inbox ADD COLUMN needs_confirm INTEGER NOT NULL DEFAULT 0;
ALTER TABLE kit_inbox ADD COLUMN delivery_id VARCHAR(64) NOT NULL DEFAULT '';
CREATE INDEX kit_inbox_source ON kit_inbox(notice_id,user_id);
CREATE INDEX kit_inbox_delivery ON kit_inbox(delivery_id);
CREATE TABLE kit_message_settings(
 user_id VARCHAR(128) PRIMARY KEY,preferences TEXT NOT NULL,phone_box TEXT NOT NULL,push_box TEXT NOT NULL,
 FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE TABLE kit_message_templates(
 template_key VARCHAR(64) NOT NULL,version_no INTEGER NOT NULL,published INTEGER NOT NULL,
 created_at BIGINT NOT NULL,payload TEXT NOT NULL,PRIMARY KEY(template_key,version_no)
);
CREATE TABLE kit_announcements(
 id VARCHAR(64) PRIMARY KEY,sender_id VARCHAR(128) NOT NULL,kind VARCHAR(64) NOT NULL,
 title VARCHAR(255) NOT NULL,audience VARCHAR(16) NOT NULL,channels VARCHAR(255) NOT NULL,
 created_at BIGINT NOT NULL,next_at BIGINT NOT NULL,expires_at BIGINT NOT NULL,state VARCHAR(16) NOT NULL,
 occurrence INTEGER NOT NULL,last_id VARCHAR(128) NOT NULL,payload TEXT NOT NULL,
 alert_key VARCHAR(128) NOT NULL,merged INTEGER NOT NULL,closed INTEGER NOT NULL
);
CREATE INDEX kit_announcement_due ON kit_announcements(state,next_at);
CREATE INDEX kit_announcement_alert ON kit_announcements(sender_id,alert_key,created_at);
CREATE TABLE kit_message_events(
 sender_id VARCHAR(128) NOT NULL,event_key VARCHAR(128) NOT NULL,content_hash VARCHAR(128) NOT NULL,notice_id VARCHAR(64) NOT NULL,
 PRIMARY KEY(sender_id,event_key),FOREIGN KEY(notice_id) REFERENCES kit_announcements(id)
);
CREATE TABLE kit_message_deliveries(
 id VARCHAR(64) PRIMARY KEY,notice_id VARCHAR(64) NOT NULL,user_id VARCHAR(128) NOT NULL,occurrence INTEGER NOT NULL,
 channel VARCHAR(32) NOT NULL,route VARCHAR(64) NOT NULL,state VARCHAR(16) NOT NULL,reason VARCHAR(64) NOT NULL,
 subject VARCHAR(255) NOT NULL,body TEXT NOT NULL,attempts INTEGER NOT NULL,generation INTEGER NOT NULL,due_at BIGINT NOT NULL,
 sent_at BIGINT NOT NULL,duration_ms BIGINT NOT NULL,cost_micros BIGINT NOT NULL,
 UNIQUE(notice_id,occurrence,user_id,channel),
 FOREIGN KEY(notice_id) REFERENCES kit_announcements(id)
);
CREATE INDEX kit_message_due ON kit_message_deliveries(state,due_at);
CREATE INDEX kit_message_recipient ON kit_message_deliveries(user_id,channel,sent_at);
`
