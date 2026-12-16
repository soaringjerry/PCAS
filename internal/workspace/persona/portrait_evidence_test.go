package persona

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestPortraitSeparatesCreatorsFromSyncedAccountAndSelfAliases(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	rs := []ObservationRecord{
		{Connector: "x", SubKind: "like", Text: "【X 点赞 · 原作者 @Maker (Mika)】\n发布时间：2026-12-13\n交互设计如何支持单手操作和不同的阅读节奏 https://t.co/abc\nhttps://x.com/i/status/13"},
		{Connector: "x", SubKind: "bookmark", Title: "X 收藏 (@maker): User research", Text: "User research from the field https://x.com/maker/status/548"},
		{Connector: "x", SubKind: "repost", Text: "【X 转推 · 原作者 @Pilot】\n城市交通和设计中的无障碍需求"},
		{Connector: "x", SubKind: "like", Title: "X 点赞 (@my_account): My work", Text: "A prototype I published this week"},
		{Connector: "x", SubKind: "like", Text: "An old post with no byline, mentioning (@Other)"},
		{Connector: "gmail", AuthorOrPeer: "sean.wong+mail@example.com", Text: "Automatic renewal payment confirmation"},
		{Connector: "desk", Category: "identity", Text: "我叫 Yifan Wu，英文名是 Jerry，目前在读心理学。我是 Allie 的同事。", Entities: []EntityTag{{Kind: "self", Name: "林夏"}}},
		{Connector: "desk", Category: "other_person", Text: "Allie 和 Jerry Lee 跟我一起整理下一批研究数据。"},
	}
	for _, name := range []string{"我", "本人", "owner", "林夏", "YIFAN WU", "jerry", "Sean Wong", "@MY_ACCOUNT", "Allie", "Jerry Lee"} {
		rs[7].Entities = append(rs[7].Entities, EntityTag{Kind: "person", Name: name})
	}
	for i := range rs {
		r := &rs[i]
		r.Ref = ref(i)
		r.At = now
		if r.Connector == "x" {
			r.AuthorOrPeer = "my_account"
			r.SpeakerRole = "x_reference"
		}
		ClassifyObservation(r, "direct")
	}
	if rs[0].AuthorOrPeer != "@Maker" || rs[4].AuthorOrPeer != "" {
		t.Fatal(rs)
	}
	d := BuildConceptualizationDossier(Dataset{Records: rs})
	if c := d.RelationalGravity.Creators; len(c) != 2 || c[0].Name != "@Maker" || c[0].Count != 2 || c[1].Name != "@Pilot" {
		t.Fatal(c)
	}
	if p := d.RelationalGravity.People; len(p) != 2 || p[0].Name != "Allie" || p[1].Name != "Jerry Lee" {
		t.Fatal(p)
	}
	if !strings.Contains(d.PromptJSON, "@Maker: 交互设计如何支持单手操作和不同的阅读节奏") || containsAny(d.PromptJSON, "发布时间", "https://", "原作者", "@my_account") {
		t.Fatal(d.PromptJSON)
	}
	if !strings.HasPrefix(rs[0].Text, "【X") || len(rs[7].Entities) != 10 {
		t.Fatal("mutated source data")
	}
}

func TestPortraitFiltersNoiseBeforeMeasuringRhythmTopicsAndDrift(t *testing.T) {
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	records := []ObservationRecord{
		{Text: "继续", Connector: "desk"}, {Text: " 转文字 ", Connector: "archive"}, {Text: "好的", Connector: "desk"},
		{Text: "我可以帮你把这篇文章重新整理一下。", SpeakerRole: "assistant", Connector: "desk"},
		{Text: "Wise card transaction at Uber Eats for $10", Connector: "gmail"},
		{Text: "DHL Express tracking update", Connector: "email"},
		{Text: "Starlink 自动续费账单提醒", SpeakerRole: "reported"},
		{Text: "Your Zoomo invoice is due", Connector: "gmail"},
		{Text: "YouTrip 消费提醒：Grab 午餐", Connector: "gmail"},
		{Text: "GXS card payment successful", Connector: "gmail"},
	}
	for i := range records {
		records[i].At = now
		records[i].Ref = ref(i)
	}
	for i := range 3 {
		records = append(records, ObservationRecord{Ref: ref(30 + i), At: now.AddDate(0, 0, -i), Connector: "desk", SpeakerRole: "owner", Text: "我想研究不同物流系统的成本与效率"})
	}
	d := BuildConceptualizationDossier(Dataset{Records: records})
	if len(d.CoreMotifs) != 1 || d.CoreMotifs[0].Count != 3 || len(d.RecentDrift) != 1 || d.RecentDrift[0].Share7d != 1 || d.PersonaVsCore.LateNightCount != 3 || len(d.EvidenceMap) != 1 || d.Omitted != 10 {
		t.Fatal(d.PromptJSON)
	}
	if got := keywords("主题 发件人 收件人 时间 邮件 通知 我", "your from subject 发件 收件 件人"); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestPortraitBindsDistinctGroundedLifeFacetsEvenWithoutRecurrence(t *testing.T) {
	var rs []ObservationRecord
	for i, category := range []string{"identity", "opinion", "taste", "goal", "progress", "other_person"} {
		r := ObservationRecord{Ref: ref(i), Connector: "desk", SpeakerRole: "owner", Category: category, Text: fmt.Sprintf("这是我完整表述的人生经历和选择，内容涉及 %s。", category)}
		r.Ref.Kind = memory.ClaimKind
		rs = append(rs, r)
	}
	duplicate := rs[0]
	duplicate.Ref = ref(10)
	duplicate.Text = strings.ReplaceAll(duplicate.Text, " identity。", " IDENTITY !")
	rs = append(rs, duplicate, ObservationRecord{Ref: ref(11), SpeakerRole: "reported", Category: "identity", Text: "这只是其他人的经历，不能当成本人直接陈述的内容。"})
	for i := range 40 {
		body := "robotics control theory and mobile robot navigation"
		if i >= 36 {
			body = []string{"cookbooks seasonal baking and orchard fruits", "landscape photography sunrise seascape", "watercolor painting pigment brushwork", "typography calligraphy handwritten alphabets"}[i-36]
		}
		rs = append(rs, ObservationRecord{Ref: ref(i + 20), Connector: "x", SubKind: "bookmark", Text: body})
	}
	d := BuildConceptualizationDossier(Dataset{Records: rs})
	var payload struct{ Evidence []evidence }
	if err := json.Unmarshal([]byte(d.PromptJSON), &payload); err != nil {
		t.Fatal(err)
	}
	for k, n := range map[string]int{"identityAndTrajectory": 1, "valuesAndWorldview": 1, "aestheticsAndTastes": 1, "ambitionsAndProjects": 2, "relationshipsAndIntimacy": 1, "silentAttentionX": 5} {
		ids := d.LifeFacets[k]
		if len(ids) != n {
			t.Fatalf("%s=%v dossier %s", k, ids, d.PromptJSON)
		}
		for _, id := range ids {
			if !eligible(d.EvidenceMap[id]) || d.EvidenceMap[id] == ref(11) || !slices.ContainsFunc(payload.Evidence, func(e evidence) bool { return e.Alias == id }) {
				t.Fatal(k, id)
			}
		}
	}
	if len(d.EvidenceMap) != 11 || len(payload.Evidence) != 11 {
		t.Fatal(d.PromptJSON)
	}
}

func TestPortraitSeparatesPeopleAliasesFromCreatorHandles(t *testing.T) {
	records := []ObservationRecord{
		{Ref: ref(1), Connector: "x", SubKind: "like", SpeakerRole: "x_reference", AuthorOrPeer: "@jerry1824939", Title: "X 点赞 (@Jerry): Design", Text: "Notes on design leadership and small teams"},
		{Ref: ref(2), Connector: "gmail", AuthorOrPeer: "yifanwu@example.com", Text: "Your invoice is ready"},
		{Ref: ref(3), Connector: "desk", Text: "我和 Amanda 在做一个新项目。", Entities: []EntityTag{{Name: "Jerry", Kind: "person"}, {Name: "Yifan Wu", Kind: "person"}, {Name: "Amanda", Kind: "person"}}},
	}
	for i := range records {
		ClassifyObservation(&records[i], "direct")
	}
	g := BuildConceptualizationDossier(Dataset{Records: records}).RelationalGravity
	if len(g.Creators) != 1 || g.Creators[0].Name != "@Jerry" || len(g.People) != 1 || g.People[0].Name != "Amanda" {
		t.Fatal(g)
	}
}

func TestEvidenceKeepsDistinctQuantities(t *testing.T) {
	var rs []ObservationRecord
	for i, v := range []string{"1.5", "15"} {
		rs = append(rs, ObservationRecord{Ref: ref(i), SpeakerRole: "owner", Category: "goal", Text: "我下个月的目标是每周练习钢琴 " + v + " 小时。"})
	}
	d := BuildConceptualizationDossier(Dataset{Records: rs})
	if len(d.LifeFacets["ambitionsAndProjects"]) != 2 || len(d.EvidenceMap) != 2 {
		t.Fatal(d.PromptJSON)
	}
}
