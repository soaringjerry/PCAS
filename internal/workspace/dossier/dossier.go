// Package dossier synthesizes any task, project, or idea into a structured
// Six-Element Case File ("时间 · 地点 · 人物 · 起因 · 经过 · 结果").
package dossier

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/workspace/orders"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

// When captures every temporal coordinate of an item ("时间").
type When struct {
	CreatedAt      time.Time  `json:"createdAt"`
	ExpressedAt    *time.Time `json:"expressedAt,omitempty"`
	DueAt          *time.Time `json:"dueAt,omitempty"`
	ScheduledAt    *time.Time `json:"scheduledAt,omitempty"`
	StartDate      string     `json:"startDate,omitempty"`
	EstimatedHours *float64   `json:"estimatedHours,omitempty"`
	CompletedAt    *time.Time `json:"completedAt,omitempty"`
	Urgent         bool       `json:"urgent"`
	Overdue        bool       `json:"overdue"`
	Summary        string     `json:"summary"`
}

// Where captures physical and workspace locations ("地点").
type Where struct {
	ShopID         string   `json:"shopId,omitempty"`
	ShopName       string   `json:"shopName,omitempty"`
	AreaName       string   `json:"areaName,omitempty"`
	Places         []string `json:"places"`
	ActiveGeofence string   `json:"activeGeofence,omitempty"`
	Summary        string   `json:"summary"`
}

// PersonRef identifies a real-world person linked to the item.
type PersonRef struct {
	Name     string `json:"name"`
	Relation string `json:"relation"`
}

// Who captures both real-world people and AI team members ("人物").
type Who struct {
	RealPeople []PersonRef        `json:"realPeople"`
	AITeam     []orders.RoleBadge `json:"aiTeam"`
	Summary    string             `json:"summary"`
}

// Origin explains why and from what source this item came into existence ("起因").
type Origin struct {
	SourceID     string     `json:"sourceId,omitempty"`
	SourceTitle  string     `json:"sourceTitle,omitempty"`
	Channel      string     `json:"channel,omitempty"`
	Excerpt      string     `json:"excerpt,omitempty"`
	TurnQuestion string     `json:"turnQuestion,omitempty"`
	ExpressedAt  *time.Time `json:"expressedAt,omitempty"`
	Summary      string     `json:"summary"`
}

// JourneyStep is one chronological event in the item's history ("经过").
type JourneyStep struct {
	At                time.Time         `json:"at"`
	Kind              string            `json:"kind"` // action, run, call, document
	Title             string            `json:"title"`
	Detail            string            `json:"detail,omitempty"`
	Status            string            `json:"status"`
	Role              *orders.RoleBadge `json:"role,omitempty"`
	DurationMS        *int64            `json:"durationMs,omitempty"`
	InputTokens       int               `json:"inputTokens,omitempty"`
	CachedInputTokens int               `json:"cachedInputTokens,omitempty"`
	Cost              float64           `json:"cost,omitempty"`
	CacheSavings      float64           `json:"cacheSavings,omitempty"`
	CallID            string            `json:"callId,omitempty"`
	UsageID           string            `json:"usageId,omitempty"`
	HasPayload        bool              `json:"hasPayload,omitempty"`
	ActionID          string            `json:"actionId,omitempty"`
	Undoable          bool              `json:"undoable,omitempty"`
	Undone            bool              `json:"undone,omitempty"`
}

// DocRef points to a delivered document version.
type DocRef struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Version int    `json:"version"`
}

// Outcome summarizes the current or final result ("结果").
type Outcome struct {
	Status             string   `json:"status"`
	StatusLabel        string   `json:"statusLabel"`
	Summary            string   `json:"summary"`
	HandoverConclusion string   `json:"handoverConclusion,omitempty"`
	HandoverBlockers   string   `json:"handoverBlockers,omitempty"`
	HandoverNext       string   `json:"handoverNext,omitempty"`
	ChecklistDone      int      `json:"checklistDone"`
	ChecklistTotal     int      `json:"checklistTotal"`
	Documents          []DocRef `json:"documents"`
	UndoableActionID   string   `json:"undoableActionId,omitempty"`
}

// TaskDossier is the complete 6-element case file returned by GET /v1/workspace/items/{id}/dossier.
type TaskDossier struct {
	ItemID     string            `json:"itemId"`
	Kind       string            `json:"kind"`
	Title      string            `json:"title"`
	Shopkeeper *orders.RoleBadge `json:"shopkeeper,omitempty"`
	When       When              `json:"when"`
	Where      Where             `json:"where"`
	Who        Who               `json:"who"`
	Origin     Origin            `json:"origin"`
	Journey    []JourneyStep     `json:"journey"`
	Outcome    Outcome           `json:"outcome"`
}

// Raw storage structures supplied by workspacestore / activitystore.
type RawDocVersion struct {
	DocID     string
	Title     string
	Version   int
	Author    string
	WrittenAt time.Time
}

type RawDossierData struct {
	ItemID             string
	Kind               string
	Title              string
	Status             string
	Notes              string
	Goal               string
	Progress           string
	Urgent             bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
	DueAt              *time.Time
	ScheduledAt        *time.Time
	CompletedAt        *time.Time
	StartDate          string
	EstimatedHours     *float64
	OwedTo             string
	WaitingFor         string
	ChecklistDone      int
	ChecklistTotal     int
	ShopID             string
	ShopName           string
	AreaName           string
	Places             []string
	ActiveGeofence     string
	People             []string
	SourceID           string
	SourceTitle        string
	SourceChannel      string
	SourceExcerpt      string
	SourceExpressedAt  *time.Time
	OriginTurnQuestion string
	HandoverConclusion string
	HandoverBlockers   string
	HandoverNext       string
	Documents          []DocRef
	DocVersions        []RawDocVersion
	Actions            []orders.RawAction
	Runs               []orders.RawRun
	Calls              []orders.RawCall
	Overrides          map[string]roles.StoredOverride
}

func clip(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes]) + "…"
}

func badge(key string, overrides map[string]roles.StoredOverride, shopName string) orders.RoleBadge {
	name, title, color := roles.ResolveBadge(key, overrides)
	if strings.HasPrefix(key, "shop:") && shopName != "" {
		if ov, ok := overrides[key]; !ok || ov.CustomName == "" {
			name = shopName + " 掌门"
		}
	}
	return orders.RoleBadge{Key: key, Name: name, Title: title, Color: color}
}

func itemStatusLabel(kind, status string) string {
	switch status {
	case "todo":
		return "待开始"
	case "doing":
		return "进行中"
	case "waiting":
		return "等待中"
	case "done":
		return "已完成"
	case "cancelled":
		return "已取消"
	case "active":
		if kind == "idea" {
			return "活跃想法"
		}
		return "推进中"
	case "paused":
		return "已暂停"
	case "shelved":
		return "暂存中"
	case "awakened":
		return "已唤醒"
	case "promoted":
		return "已转为待办"
	case "dropped":
		return "已放弃"
	default:
		return status
	}
}

// BuildDossier constructs the structured Six-Element Case File from raw storage data.
func BuildDossier(raw RawDossierData, loc *time.Location, now time.Time) TaskDossier {
	if loc == nil {
		loc = time.UTC
	}

	// 1. When (时间)
	open := raw.Status != "done" && raw.Status != "cancelled" && raw.Status != "dropped"
	overdue := open && raw.DueAt != nil && raw.DueAt.Before(now)
	whenParts := []string{}
	if raw.DueAt != nil {
		lbl := "截止 " + raw.DueAt.In(loc).Format("01-02 15:04")
		if overdue {
			lbl += "（已超期）"
		}
		whenParts = append(whenParts, lbl)
	}
	if raw.StartDate != "" {
		whenParts = append(whenParts, "建议开工 "+raw.StartDate)
	}
	if raw.EstimatedHours != nil && *raw.EstimatedHours > 0 {
		whenParts = append(whenParts, fmt.Sprintf("预估 %.1fh", *raw.EstimatedHours))
	}
	if raw.CompletedAt != nil {
		whenParts = append(whenParts, "完成于 "+raw.CompletedAt.In(loc).Format("01-02 15:04"))
	}
	if len(whenParts) == 0 {
		whenParts = append(whenParts, "建于 "+raw.CreatedAt.In(loc).Format("2006-01-02 15:04"))
	}
	when := When{
		CreatedAt:      raw.CreatedAt,
		ExpressedAt:    raw.SourceExpressedAt,
		DueAt:          raw.DueAt,
		ScheduledAt:    raw.ScheduledAt,
		StartDate:      raw.StartDate,
		EstimatedHours: raw.EstimatedHours,
		CompletedAt:    raw.CompletedAt,
		Urgent:         raw.Urgent,
		Overdue:        overdue,
		Summary:        strings.Join(whenParts, " · "),
	}

	// 2. Where (地点)
	placeSet := map[string]bool{}
	places := []string{}
	for _, p := range raw.Places {
		p = strings.TrimSpace(p)
		if p != "" && !placeSet[p] {
			placeSet[p] = true
			places = append(places, p)
		}
	}
	sort.Strings(places)
	whereParts := []string{}
	if raw.ShopName != "" {
		shopStr := "门店：" + raw.ShopName
		if raw.AreaName != "" {
			shopStr += "（" + raw.AreaName + "）"
		}
		whereParts = append(whereParts, shopStr)
	}
	if len(places) > 0 {
		whereParts = append(whereParts, "关联地点："+strings.Join(places, "、"))
	}
	if raw.ActiveGeofence != "" {
		whereParts = append(whereParts, "当前围栏："+raw.ActiveGeofence)
	}
	if len(whereParts) == 0 {
		whereParts = append(whereParts, "未限定具体地点（工作区通用事项）")
	}
	where := Where{
		ShopID:         raw.ShopID,
		ShopName:       raw.ShopName,
		AreaName:       raw.AreaName,
		Places:         places,
		ActiveGeofence: raw.ActiveGeofence,
		Summary:        strings.Join(whereParts, " · "),
	}

	// 3. Who (人物: 真实相关人 + 经手 AI 团队)
	realPeople := []PersonRef{}
	seenPeople := map[string]bool{}
	addPerson := func(name, rel string) {
		name = strings.TrimSpace(name)
		if name == "" || seenPeople[strings.ToLower(name)] {
			return
		}
		seenPeople[strings.ToLower(name)] = true
		realPeople = append(realPeople, PersonRef{Name: name, Relation: rel})
	}
	addPerson(raw.OwedTo, "在等你交付")
	addPerson(raw.WaitingFor, "正在等待对方")
	for _, p := range raw.People {
		addPerson(p, "关联人物")
	}

	aiTeamMap := map[string]orders.RoleBadge{}
	var shopkeeper *orders.RoleBadge
	if raw.ShopID != "" {
		sk := badge("shop:"+raw.ShopID, raw.Overrides, raw.ShopName)
		shopkeeper = &sk
		aiTeamMap[sk.Key] = sk
	}

	// 4. Origin (起因)
	originSummary := "由主人直接创建"
	if raw.OriginTurnQuestion != "" {
		originSummary = "源自前台交代：「" + clip(raw.OriginTurnQuestion, 90) + "」"
	} else if raw.SourceTitle != "" || raw.SourceExcerpt != "" {
		src := raw.SourceTitle
		if src == "" {
			src = clip(raw.SourceExcerpt, 70)
		}
		originSummary = "源自资料：" + clip(src, 90)
	}
	origin := Origin{
		SourceID:     raw.SourceID,
		SourceTitle:  raw.SourceTitle,
		Channel:      raw.SourceChannel,
		Excerpt:      clip(raw.SourceExcerpt, 220),
		TurnQuestion: clip(raw.OriginTurnQuestion, 180),
		ExpressedAt:  raw.SourceExpressedAt,
		Summary:      originSummary,
	}

	// 5. Journey (经过: actions + runs + model_calls + document versions)
	journey := make([]JourneyStep, 0, len(raw.Actions)+len(raw.Runs)+len(raw.Calls)+len(raw.DocVersions))
	latestUndoable := ""
	var latestUndoableAt time.Time

	for _, a := range raw.Actions {
		rk := "secretary"
		if a.Source == "worker" {
			rk = "butler"
		}
		rb := badge(rk, raw.Overrides, raw.ShopName)
		aiTeamMap[rb.Key] = rb
		undone := a.UndoneAt != nil
		undoable := !undone && a.ExpiredAt == nil
		if undoable && (latestUndoable == "" || a.CreatedAt.After(latestUndoableAt)) {
			latestUndoable = a.ID
			latestUndoableAt = a.CreatedAt
		}
		st := "done"
		if undone {
			st = "undone"
		}
		journey = append(journey, JourneyStep{
			At:       a.CreatedAt,
			Kind:     "action",
			Title:    a.Summary,
			Status:   st,
			Role:     &rb,
			ActionID: a.ID,
			Undoable: undoable,
			Undone:   undone,
		})
	}

	for _, r := range raw.Runs {
		rk := "deputy"
		if raw.ShopID != "" {
			rk = "shop:" + raw.ShopID
		}
		rb := badge(rk, raw.Overrides, raw.ShopName)
		aiTeamMap[rb.Key] = rb
		detail := clip(r.Output, 100)
		if detail == "" && r.Error != "" {
			detail = "异常：" + clip(r.Error, 90)
		}
		journey = append(journey, JourneyStep{
			At:     r.CreatedAt,
			Kind:   "run",
			Title:  "委托执行 · " + r.Kind,
			Detail: detail,
			Status: r.Status,
			Role:   &rb,
		})
	}

	for _, c := range raw.Calls {
		rk := roles.FunctionToRoleKey(c.Function, c.Stage)
		if rk == "deputy" && raw.ShopID != "" {
			rk = "shop:" + raw.ShopID
		}
		rb := badge(rk, raw.Overrides, raw.ShopName)
		aiTeamMap[rb.Key] = rb
		journey = append(journey, JourneyStep{
			At:                c.At,
			Kind:              "call",
			Title:             fmt.Sprintf("模型步骤 · %s/%s", c.Function, c.Stage),
			Detail:            c.Model,
			Status:            c.Outcome,
			Role:              &rb,
			DurationMS:        c.DurationMS,
			InputTokens:       c.InputTokens,
			CachedInputTokens: c.CachedInputTokens,
			Cost:              c.Cost,
			CacheSavings:      c.CacheSavings,
			CallID:            c.ID,
			UsageID:           c.UsageID,
			HasPayload:        c.HasPayload,
		})
	}

	for _, dv := range raw.DocVersions {
		rk := "deputy"
		if dv.Author == "secretary" {
			rk = "secretary"
		} else if raw.ShopID != "" && dv.Author == "deputy" {
			rk = "shop:" + raw.ShopID
		}
		var rb *orders.RoleBadge
		if dv.Author != "user" {
			b := badge(rk, raw.Overrides, raw.ShopName)
			aiTeamMap[b.Key] = b
			rb = &b
		}
		journey = append(journey, JourneyStep{
			At:     dv.WrittenAt,
			Kind:   "document",
			Title:  fmt.Sprintf("文档《%s》v%d", dv.Title, dv.Version),
			Detail: "修订落盘",
			Status: "done",
			Role:   rb,
		})
	}

	sort.Slice(journey, func(i, j int) bool {
		if !journey[i].At.Equal(journey[j].At) {
			return journey[i].At.Before(journey[j].At)
		}
		return journey[i].Kind < journey[j].Kind
	})

	if len(aiTeamMap) == 0 {
		sec := badge("secretary", raw.Overrides, "")
		aiTeamMap[sec.Key] = sec
	}
	aiTeam := make([]orders.RoleBadge, 0, len(aiTeamMap))
	for _, rb := range aiTeamMap {
		aiTeam = append(aiTeam, rb)
	}
	sort.Slice(aiTeam, func(i, j int) bool { return aiTeam[i].Key < aiTeam[j].Key })

	whoParts := []string{}
	if len(realPeople) > 0 {
		names := make([]string, 0, len(realPeople))
		for _, p := range realPeople {
			names = append(names, p.Name+"("+p.Relation+")")
		}
		whoParts = append(whoParts, strings.Join(names, "、"))
	}
	if len(aiTeam) > 0 {
		aiNames := make([]string, 0, len(aiTeam))
		for _, a := range aiTeam {
			aiNames = append(aiNames, a.Name)
		}
		whoParts = append(whoParts, "经手团队："+strings.Join(aiNames, " → "))
	}
	who := Who{
		RealPeople: realPeople,
		AITeam:     aiTeam,
		Summary:    strings.Join(whoParts, " · "),
	}

	// 6. Outcome (结果)
	stLabel := itemStatusLabel(raw.Kind, raw.Status)
	outSummary := stLabel
	if raw.HandoverConclusion != "" {
		outSummary = clip(raw.HandoverConclusion, 140)
	} else if raw.Progress != "" {
		outSummary = clip(raw.Progress, 140)
	} else if raw.ChecklistTotal > 0 {
		outSummary = fmt.Sprintf("%s · 已完成 %d/%d 个子步骤", stLabel, raw.ChecklistDone, raw.ChecklistTotal)
	} else if len(raw.Documents) > 0 {
		outSummary = fmt.Sprintf("%s · 已沉淀 %d 份文档", stLabel, len(raw.Documents))
	} else if raw.Notes != "" {
		outSummary = clip(raw.Notes, 120)
	}

	docs := raw.Documents
	if docs == nil {
		docs = []DocRef{}
	}

	outcome := Outcome{
		Status:             raw.Status,
		StatusLabel:        stLabel,
		Summary:            outSummary,
		HandoverConclusion: clip(raw.HandoverConclusion, 200),
		HandoverBlockers:   clip(raw.HandoverBlockers, 160),
		HandoverNext:       clip(raw.HandoverNext, 160),
		ChecklistDone:      raw.ChecklistDone,
		ChecklistTotal:     raw.ChecklistTotal,
		Documents:          docs,
		UndoableActionID:   latestUndoable,
	}

	return TaskDossier{
		ItemID:     raw.ItemID,
		Kind:       raw.Kind,
		Title:      raw.Title,
		Shopkeeper: shopkeeper,
		When:       when,
		Where:      where,
		Who:        who,
		Origin:     origin,
		Journey:    journey,
		Outcome:    outcome,
	}
}
