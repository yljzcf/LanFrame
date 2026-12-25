package store

import (
	"testing"
)

// 三个人：A 是视频主人，B、C 是同事。
func TestInbox(t *testing.T) {
	a, b, c := newTestIdentity(t), newTestIdentity(t), newTestIdentity(t)
	st, err := Open(t.TempDir(), testProject)
	if err != nil {
		t.Fatal(err)
	}
	video := &VideoRef{FP: "f", Owner: a.ID, OwnerName: "A"}
	clock := int64(0)
	add := func(id *Identity, r *Record) *Record {
		t.Helper()
		clock++
		r.Clock, r.Time = clock, clock*1000
		if r.Type == "create" {
			r.Ann = AuthorTag(id.ID) + RandomHex(8)
			r.ID = r.Ann
		} else {
			r.ID = RandomHex(16)
		}
		if r.Video == nil {
			r.Video = video
		}
		signed(t, id, r)
		if ok, err := st.Add(r); !ok || err != nil {
			t.Fatalf("添加记录失败：%v", err)
		}
		return r
	}
	kinds := func(me string) map[string]string {
		out := map[string]string{}
		for _, it := range st.Inbox(me) {
			out[it.ID] = it.Kind
		}
		return out
	}

	byB := add(b, &Record{Type: "create", AuthorName: "B", Content: &Content{Text: "B 的批注"}})
	byA := add(a, &Record{Type: "create", AuthorName: "A", Content: &Content{Text: "A 自己的批注"}})
	mentionC := add(b, &Record{Type: "create", AuthorName: "B", Content: &Content{Text: "@C 看一下", Mentions: []string{c.ID}}})
	// C 回复 B 的批注：B 收到"回复"，A 是视频主人收到"批注"
	replyC := add(c, &Record{Type: "create", AuthorName: "C", ReplyTo: byB.ID, Quote: &Quote{Author: b.ID, Text: "B 的批注"}, Content: &Content{Text: "同意"}})
	// B 再回复 C 的回复：C 收到"回复"，A 是视频主人收到"批注"
	replyB := add(b, &Record{Type: "create", AuthorName: "B", ReplyTo: byB.ID, Quote: &Quote{Author: c.ID, Text: "同意"}, Content: &Content{Text: "好的"}})

	ka := kinds(a.ID)
	if ka[byB.ID] != "comment" || ka[mentionC.ID] != "comment" || ka[replyC.ID] != "comment" || ka[replyB.ID] != "comment" {
		t.Fatalf("视频主人的提醒不对：%v", ka)
	}
	if _, ok := ka[byA.ID]; ok {
		t.Fatal("自己写的不应该提醒")
	}
	kb := kinds(b.ID)
	if len(kb) != 1 || kb[replyC.ID] != "reply" {
		t.Fatalf("B 的提醒不对：%v", kb)
	}
	kc := kinds(c.ID)
	if len(kc) != 2 || kc[mentionC.ID] != "mention" || kc[replyB.ID] != "reply" {
		t.Fatalf("C 的提醒不对：%v", kc)
	}

	// 修改时新 @ 了 A：多一条 @ 提醒；再改一次、仍然 @ A 不再重复提醒
	edit1 := add(b, &Record{Type: "edit", Ann: byB.ID, AuthorName: "B", Content: &Content{Text: "@A 改了", Mentions: []string{a.ID}}})
	add(b, &Record{Type: "edit", Ann: byB.ID, AuthorName: "B", Content: &Content{Text: "@A 又改了", Mentions: []string{a.ID}}})
	ka = kinds(a.ID)
	if ka[edit1.ID] != "mention" || ka[byB.ID] != "comment" || len(ka) != 5 {
		t.Fatalf("修改时新 @ 的提醒不对：%v", ka)
	}
	for _, it := range st.Inbox(a.ID) {
		if it.ID == byB.ID && it.Text != "@A 又改了" {
			t.Fatalf("提醒里应该显示最新的内容：%q", it.Text)
		}
	}

	// 删除以后，这条批注的提醒都没了
	add(b, &Record{Type: "delete", Ann: byB.ID, AuthorName: "B"})
	ka = kinds(a.ID)
	if _, ok := ka[byB.ID]; ok {
		t.Fatal("删除的批注不应该再提醒")
	}
	if _, ok := ka[edit1.ID]; ok {
		t.Fatal("删除的批注，修改时的 @ 也不应该再提醒")
	}
	// 原批注删了，回复还在：靠回复里带的被回复人判断
	if kinds(b.ID)[replyC.ID] != "reply" {
		t.Fatal("原批注删了以后，回复我的仍然要提醒")
	}

	if got := st.People()[c.ID].Name; got != "C" {
		t.Fatalf("记录里的昵称不对：%q", got)
	}
	if got := st.People()[a.ID].Name; got != "A" {
		t.Fatalf("视频主人的昵称不对：%q", got)
	}
}

// 回复讨论里的某一条回复：只提醒被回复的人、批注的作者和视频的主人，加上 @ 到的人；讨论里的其他人不提醒。
func TestInboxReplyToReply(t *testing.T) {
	owner, author, c, d := newTestIdentity(t), newTestIdentity(t), newTestIdentity(t), newTestIdentity(t)
	st, err := Open(t.TempDir(), testProject)
	if err != nil {
		t.Fatal(err)
	}
	clock := int64(0)
	add := func(id *Identity, r *Record) string {
		t.Helper()
		clock++
		r.Clock, r.Time, r.Video = clock, clock*1000, &VideoRef{FP: "f", Owner: owner.ID}
		r.ID = RandomHex(16)
		if r.Type == "" {
			r.Type, r.ID = "create", AuthorTag(id.ID)+RandomHex(8)
			r.Ann = r.ID
		}
		signed(t, id, r)
		if ok, err := st.Add(r); !ok || err != nil {
			t.Fatalf("添加记录失败：%v", err)
		}
		return r.ID
	}
	reply := func(id *Identity, root string, to *Identity, quote, text string, mentions ...string) string {
		return add(id, &Record{ReplyTo: root, Quote: &Quote{Author: to.ID, Text: quote}, Content: &Content{Text: text, Mentions: mentions}})
	}
	// want 按 视频主人、批注作者、C、D 的顺序写各自该收到的提醒
	check := func(name, rec string, want ...string) {
		t.Helper()
		for i, id := range []*Identity{owner, author, c, d} {
			got := ""
			for _, it := range st.Inbox(id.ID) {
				if it.ID == rec {
					got = it.Kind
				}
			}
			if got != want[i] {
				t.Errorf("%s：第 %d 个人收到 %q，应该是 %q", name, i+1, got, want[i])
			}
		}
	}

	root := add(author, &Record{Content: &Content{Text: "原批注"}})
	fromC := reply(c, root, author, "原批注", "C 的回复")
	check("回复原批注", fromC, "comment", "reply", "", "")
	check("回复原批注，讨论里说过话的人也提醒", reply(d, root, author, "原批注", "D 的回复"), "comment", "reply", "reply", "")
	check("D 回复 C 的回复", reply(d, root, c, "C 的回复", "@C 好", c.ID), "comment", "reply", "reply", "")
	check("作者回复 C 的回复，D 说过话也不提醒", reply(author, root, c, "C 的回复", "收到"), "comment", "", "reply", "")
	check("另外 @ 的人照常提醒", reply(author, root, c, "C 的回复", "@D 看", d.ID), "comment", "", "reply", "mention")

	// 作者改了批注：引用旧内容、新内容的都还是回复原批注
	add(author, &Record{Type: "edit", Ann: root, Content: &Content{Text: "改过的批注"}})
	check("引用改过的批注", reply(c, root, author, "改过的批注", "好"), "comment", "reply", "", "reply")
	check("引用改之前的批注", fromC, "comment", "reply", "", "")

	// 作者自己也回复过：回复的是作者的那条回复，不是原批注
	reply(author, root, c, "C 的回复", "作者的回复")
	toAuthor := reply(c, root, author, "作者的回复", "明白")
	check("回复作者的回复", toAuthor, "comment", "reply", "", "")
	// 原批注删了，规则不变
	add(author, &Record{Type: "delete", Ann: root})
	check("原批注删了：回复作者的回复", toAuthor, "comment", "reply", "", "")
	check("原批注删了：D 回复 C", reply(d, root, c, "C 的回复", "还在吗"), "comment", "reply", "reply", "")
}

func TestMentionsMustBeDeviceIDs(t *testing.T) {
	a := newTestIdentity(t)
	st, _ := Open(t.TempDir(), testProject)
	ann := AuthorTag(a.ID) + RandomHex(8)
	r := signed(t, a, &Record{ID: ann, Type: "create", Ann: ann, Clock: 1,
		Video: &VideoRef{FP: "f", Owner: a.ID}, Content: &Content{Text: "x", Mentions: []string{"不是设备"}}})
	if _, err := st.Add(r); err == nil {
		t.Fatal("@ 的不是设备 ID 时应该拒绝")
	}
}
