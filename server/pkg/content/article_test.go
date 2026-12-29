package content

import "testing"

func TestPublicationScheduleAndDraftIsolation(t *testing.T) {
	window := Schedule{Starts: 120, Ends: 180, Pinned: true}
	live, err := (Publication{}).Next("publish", window, 100, true)
	if err != nil || live.Published != 1 || live.DisplayState(119) != "scheduled" ||
		live.DisplayState(120) != "published" || live.DisplayState(180) != "expired" {
		t.Fatalf("发布窗口应含起始秒、不含截止秒 %+v %v", live, err)
	}
	for _, action := range []string{"draft", "restore", "submit"} {
		d, err := live.Next(action, Schedule{}, 130, false)
		if err != nil || d.Revision != 2 || d.Published != 1 || d.Schedule != window {
			t.Fatalf("%s 改动了公开修订或展示期限 %+v %v", action, d, err)
		}
		if action == "submit" {
			d, err = d.Next("return", Schedule{}, 131, true)
			if err != nil || d.State != "draft" || d.Revision != 3 || d.Published != 1 || d.Schedule != window {
				t.Fatalf("退回投稿影响了公开内容 %+v %v", d, err)
			}
		}
	}
	for _, action := range []string{"withdraw", "archive", "publish"} {
		if got, err := live.Next(action, window, 130, false); err != ErrDenied || got != live {
			t.Fatalf("未授权的 %s 应保留旧状态 %+v %v", action, got, err)
		}
	}
	for _, s := range []Schedule{{Starts: -1}, {Ends: 130}, {Starts: 150, Ends: 150}} {
		if got, err := live.Next("publish", s, 130, true); err != ErrWindow || got != live {
			t.Fatalf("接受了无效的发布时间 %+v", s)
		}
	}
	archived, err := live.Next("withdraw", Schedule{}, 130, true)
	if err != nil || archived.Published != 0 || archived.State != "archived" || archived.Schedule != (Schedule{}) {
		t.Fatalf("下架未解除公开版本或置顶 %+v %v", archived, err)
	}
}
