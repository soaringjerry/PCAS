// Package orders builds the delivery/courier-style order tracking view and
// area/shop directory over canonical turns, deputy runs, model calls, and action receipts.
package orders

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

// RoleBadge identifies a named team member on an order or logistics hop.
type RoleBadge struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Title string `json:"title"`
	Color string `json:"color"`
}

// StageStep represents one milestone on the 4-stage delivery progress bar.
type StageStep struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	State string `json:"state"` // done, active, pending, failed, undone
}

// LogisticsHop is one auditable step in an order's vertical delivery waybill.
type LogisticsHop struct {
	RecoveryState  string `json:"recoveryState,omitempty"`
	RecoveryReason string `json:"recoveryReason,omitempty"`
	ErrorDetail    string `json:"errorDetail,omitempty"`

	At                time.Time `json:"at"`
	Role              RoleBadge `json:"role"`
	Label             string    `json:"label"`
	Detail            string    `json:"detail,omitempty"`
	Stage             string    `json:"stage"`
	Provider          string    `json:"provider,omitempty"`
	Model             string    `json:"model,omitempty"`
	Outcome           string    `json:"outcome"`
	ErrorCode         string    `json:"errorCode,omitempty"`
	DurationMS        *int64    `json:"durationMs,omitempty"`
	InputTokens       int       `json:"inputTokens,omitempty"`
	CachedInputTokens int       `json:"cachedInputTokens,omitempty"`
	OutputTokens      int       `json:"outputTokens,omitempty"`
	Cost              float64   `json:"cost,omitempty"`
	CacheSavings      float64   `json:"cacheSavings,omitempty"`
	CallID            string    `json:"callId,omitempty"`
	UsageID           string    `json:"usageId,omitempty"`
	HasPayload        bool      `json:"hasPayload,omitempty"`
	RoutingTier       string    `json:"routingTier,omitempty"`
	RoutingReason     string    `json:"routingReason,omitempty"`
	RoutingSticky     bool      `json:"routingSticky,omitempty"`
	ToolCalls         int       `json:"toolCalls,omitempty"`
	ToolRounds        int       `json:"toolRounds,omitempty"`
}

// CostReceipt is the itemized billing and prompt-cache savings receipt for one order.
type CostReceipt struct {
	Calls             int     `json:"calls"`
	TotalInputTokens  int     `json:"totalInputTokens"`
	CachedInputTokens int     `json:"cachedInputTokens"`
	CacheHitRatePct   float64 `json:"cacheHitRatePct"`
	OutputTokens      int     `json:"outputTokens"`
	GrossCost         float64 `json:"grossCost"`
	CacheSavings      float64 `json:"cacheSavings"`
	NetCost           float64 `json:"netCost"`
}

// OrderAction summarizes a persisted workspace mutation produced by an order.
type OrderAction struct {
	ID       string   `json:"id"`
	Summary  string   `json:"summary"`
	Undone   bool     `json:"undone"`
	Undoable bool     `json:"undoable"`
	ItemIDs  []string `json:"itemIds"`
}

// Order is a unified delivery-tracking view of a user request or deputy run.
type Order struct {
	ErrorCode       string         `json:"errorCode,omitempty"`
	ErrorDetail     string         `json:"errorDetail,omitempty"`
	ID              string         `json:"id"`
	OrderCode       string         `json:"orderCode"`
	Kind            string         `json:"kind"` // turn, deputy_run
	Status          string         `json:"status"`
	StatusLabel     string         `json:"statusLabel"`
	Title           string         `json:"title"`
	Summary         string         `json:"summary"`
	CreatedAt       time.Time      `json:"createdAt"`
	UpdatedAt       time.Time      `json:"updatedAt"`
	ShopID          string         `json:"shopId,omitempty"`
	ShopName        string         `json:"shopName,omitempty"`
	AreaName        string         `json:"areaName,omitempty"`
	FrontDoor       RoleBadge      `json:"frontDoor"`
	Shopkeeper      *RoleBadge     `json:"shopkeeper,omitempty"`
	Roles           []RoleBadge    `json:"roles"`
	Stepper         []StageStep    `json:"stepper"`
	Hops            []LogisticsHop `json:"hops"`
	Receipt         CostReceipt    `json:"receipt"`
	Actions         []OrderAction  `json:"actions"`
	ItemIDs         []string       `json:"itemIds"`
	RunID           string         `json:"runId,omitempty"`
	RootExecutionID string         `json:"rootExecutionId,omitempty"`
}

// Summary aggregates top-line order and cache-savings metrics across returned orders.
type Summary struct {
	TotalOrders            int     `json:"totalOrders"`
	ActiveOrders           int     `json:"activeOrders"`
	DeliveredOrders        int     `json:"deliveredOrders"`
	FailedOrders           int     `json:"failedOrders"`
	UndoneOrders           int     `json:"undoneOrders"`
	TotalNetCost           float64 `json:"totalNetCost"`
	TotalCacheSavings      float64 `json:"totalCacheSavings"`
	OverallCacheHitRatePct float64 `json:"overallCacheHitRatePct"`
}

// Response is returned by GET /v1/workspace/orders.
type Response struct {
	Orders  []Order `json:"orders"`
	Summary Summary `json:"summary"`
}

// Filter constrains GET /v1/workspace/orders.
type Filter struct {
	Status  string
	ShopID  string
	RoleKey string
	Limit   int
}

// Raw records supplied by read-only storage.
type RawTurn struct {
	CaptureErrorCode   string
	CaptureErrorReason string
	CaptureReceiptText string
	ID                 string
	RequestID          string
	ThingID            string
	Question           string
	Answer             string
	CreatedAt          time.Time
}

type RawRun struct {
	ID        string
	ThingID   string
	Kind      string
	Status    string
	Prompt    string
	Output    string
	Error     string
	CreatedAt time.Time
}

type RawCall struct {
	RecoveryState     string
	RecoveryReason    string
	ErrorDetail       string
	ID                string
	ExecutionID       string
	RootExecutionID   string
	Function          string
	Stage             string
	Provider          string
	Model             string
	Outcome           string
	ErrorCode         string
	DurationMS        *int64
	InputTokens       int
	CachedInputTokens int
	OutputTokens      int
	Cost              float64
	CacheSavings      float64
	UsageID           string
	HasPayload        bool
	RoutingTier       string
	RoutingReason     string
	RoutingSticky     bool
	ToolCalls         int
	ToolRounds        int
	At                time.Time
}

type RawAction struct {
	ID        string
	TurnID    string
	Source    string
	Summary   string
	CreatedAt time.Time
	UndoneAt  *time.Time
	ExpiredAt *time.Time
	ItemIDs   []string
}

type RawShopMeta struct {
	ID        string
	Title     string
	Kind      string
	ProjectID string
	AreaName  string
}

type RawData struct {
	Turns     []RawTurn
	Runs      []RawRun
	Calls     []RawCall
	Actions   []RawAction
	Items     map[string]RawShopMeta
	Overrides map[string]roles.StoredOverride
}

func makeBadge(roleKey string, overrides map[string]roles.StoredOverride, fallbackShopName string) RoleBadge {
	name, title, color := roles.ResolveBadge(roleKey, overrides)
	if strings.HasPrefix(roleKey, "shop:") && fallbackShopName != "" {
		if ov, ok := overrides[roleKey]; !ok || ov.CustomName == "" {
			name = fallbackShopName + " 掌门"
		}
	}
	return RoleBadge{Key: roleKey, Name: name, Title: title, Color: color}
}

func orderCodeFrom(id string) string {
	clean := strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(id)), "-", "")
	if len(clean) >= 6 {
		return "ORD-" + clean[:6]
	}
	if clean == "" {
		return "ORD-000000"
	}
	return "ORD-" + clean
}

func clipText(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes]) + "…"
}

func statusLabel(status string) string {
	switch status {
	case "queued":
		return "排队接单中"
	case "dispatching":
		return "总台派单中"
	case "working":
		return "门店制作中"
	case "reviewing":
		return "品控核验中"
	case "delivered":
		return "已送达签收"
	case "failed":
		return "异常待处理"
	case "undone":
		return "已退单撤销"
	default:
		return "处理中"
	}
}

func hopLabel(function, stage string) string {
	fn := strings.ToLower(function)
	st := strings.ToLower(stage)
	switch {
	case strings.HasPrefix(st, "specialist:") || fn == "specialist":
		target := strings.TrimPrefix(st, "specialist:")
		switch {
		case target == "archivist":
			return "司卷档案深度检索与研判"
		case target == "butler":
			return "度支日程与管家会诊"
		case target == "scout":
			return "驿使情报会诊"
		case target == "deputy":
			return "执笔方案深度评估"
		case strings.HasPrefix(target, "shop:"):
			return "项目掌门专题研判"
		default:
			return "团队专家同步会诊"
		}
	case fn == "query_embedding":
		return "问题检索向量化"
	case fn == "vision":
		return "附件图片识图"
	case fn == "transcription":
		return "附件语音转写"
	case st == "reader" || fn == "memory_reader":
		return "档案调档与记忆检索"
	case st == "selfcheck" || strings.Contains(fn, "selfcheck"):
		return "品控自查与约束核验"
	case fn == "secretary":
		return "前台总管接单与拆解"
	case fn == "deputy":
		return "门店/文书副手深度产出"
	case fn == "project_handover":
		return "更新门店交接单"
	case fn == "effort":
		return "估算工作量与开工日"
	case fn == "ontology" || fn == "organize":
		return "整理知识图谱与实体"
	case fn == "date_tidy":
		return "复核日程与期限"
	default:
		if stage != "" {
			return fmt.Sprintf("%s · %s", function, stage)
		}
		return function
	}
}

func buildStepper(status string, hasPrep, hasReview bool) []StageStep {
	s1 := StageStep{Key: "accepted", Label: "前台接单", State: "done"}
	s2 := StageStep{Key: "preparing", Label: "备料调档", State: "done"}
	s3 := StageStep{Key: "processing", Label: "处理制作", State: "done"}
	s4 := StageStep{Key: "delivered", Label: "送达签收", State: "done"}

	if !hasPrep && status == "delivered" {
		s2.Label = "快速直办"
	}
	if hasReview && status == "reviewing" {
		s3.State = "done"
		s4 = StageStep{Key: "delivered", Label: "品控核验", State: "active"}
		return []StageStep{s1, s2, s3, s4}
	}
	switch status {
	case "queued", "dispatching":
		s1.State = "active"
		s2.State = "pending"
		s3.State = "pending"
		s4.State = "pending"
	case "working":
		s3.State = "active"
		s4.State = "pending"
	case "failed":
		s3.State = "failed"
		s4 = StageStep{Key: "delivered", Label: "异常卡单", State: "failed"}
	case "undone":
		s4 = StageStep{Key: "delivered", Label: "已退单撤销", State: "undone"}
	}
	return []StageStep{s1, s2, s3, s4}
}

func resolveShop(thingID string, items map[string]RawShopMeta) (shopID, shopName, areaName string) {
	if thingID == "" {
		return "", "", ""
	}
	meta, ok := items[thingID]
	if !ok {
		return "", "", ""
	}
	if meta.Kind == "project" {
		return meta.ID, meta.Title, meta.AreaName
	}
	if meta.ProjectID != "" {
		if proj, ok := items[meta.ProjectID]; ok {
			return proj.ID, proj.Title, proj.AreaName
		}
	}
	return "", "", ""
}

func accumulateReceipt(hops []LogisticsHop) CostReceipt {
	var r CostReceipt
	seenCalls := map[string]bool{}
	for _, h := range hops {
		if h.CallID != "" {
			if seenCalls[h.CallID] {
				continue
			}
			seenCalls[h.CallID] = true
		}
		if h.CallID == "" && h.UsageID == "" && h.InputTokens == 0 && h.Cost == 0 {
			continue
		}
		r.Calls++
		r.TotalInputTokens += h.InputTokens
		r.CachedInputTokens += h.CachedInputTokens
		r.OutputTokens += h.OutputTokens
		r.NetCost += h.Cost
		r.CacheSavings += h.CacheSavings
	}
	r.GrossCost = r.NetCost + r.CacheSavings
	if r.TotalInputTokens > 0 && r.CachedInputTokens > 0 {
		pct := float64(r.CachedInputTokens) * 100.0 / float64(r.TotalInputTokens)
		if pct > 100 {
			pct = 100
		}
		r.CacheHitRatePct = pct
	}
	return r
}

// BuildOrders synthesizes delivery-style orders from turns, deputy runs, model calls, and actions.
func BuildOrders(raw RawData, filter Filter) Response {
	limit := filter.Limit
	if limit <= 0 || limit > 100 {
		limit = 30
	}

	callsByRoot := map[string][]RawCall{}
	for _, c := range raw.Calls {
		key := c.RootExecutionID
		if key == "" {
			key = c.ExecutionID
		}
		if key != "" {
			callsByRoot[key] = append(callsByRoot[key], c)
		}
	}
	actionsByTurn := map[string][]RawAction{}
	for _, a := range raw.Actions {
		if a.TurnID != "" {
			actionsByTurn[a.TurnID] = append(actionsByTurn[a.TurnID], a)
		}
	}

	frontDoor := makeBadge("secretary", raw.Overrides, "")
	allOrders := make([]Order, 0, len(raw.Turns)+len(raw.Runs))

	// 1. Build Turn-based Orders (Front-Door Concierge Orders).
	for _, turn := range raw.Turns {
		rootID := turn.RequestID
		if rootID == "" {
			rootID = turn.ID
		}
		calls := append([]RawCall(nil), callsByRoot[rootID]...)
		sort.Slice(calls, func(i, j int) bool { return calls[i].At.Before(calls[j].At) })

		acts := actionsByTurn[turn.ID]
		itemSet := map[string]bool{}
		if turn.ThingID != "" {
			itemSet[turn.ThingID] = true
		}
		orderActions := make([]OrderAction, 0, len(acts))
		allUndone := len(acts) > 0
		for _, a := range acts {
			undone := a.UndoneAt != nil
			if !undone {
				allUndone = false
			}
			undoable := !undone && a.ExpiredAt == nil
			orderActions = append(orderActions, OrderAction{
				ID:       a.ID,
				Summary:  a.Summary,
				Undone:   undone,
				Undoable: undoable,
				ItemIDs:  append([]string(nil), a.ItemIDs...),
			})
			for _, id := range a.ItemIDs {
				itemSet[id] = true
			}
		}

		// Determine shop from turn.ThingID or first affected item.
		shopID, shopName, areaName := resolveShop(turn.ThingID, raw.Items)
		if shopID == "" {
			for id := range itemSet {
				if sid, sn, an := resolveShop(id, raw.Items); sid != "" {
					shopID, shopName, areaName = sid, sn, an
					break
				}
			}
		}

		hops := make([]LogisticsHop, 0, len(calls)+len(acts)+1)
		roleMap := map[string]RoleBadge{frontDoor.Key: frontDoor}
		hasPrep, hasReview, hasFailed := false, false, false
		latestAt := turn.CreatedAt

		for _, c := range calls {
			if c.At.After(latestAt) {
				latestAt = c.At
			}
			rk := roles.FunctionToRoleKey(c.Function, c.Stage)
			if rk == "deputy" && shopID != "" {
				rk = "shop:" + shopID
			}
			badge := makeBadge(rk, raw.Overrides, shopName)
			roleMap[badge.Key] = badge
			if rk == "archivist" || c.Stage == "reader" {
				hasPrep = true
			}
			if rk == "auditor" || c.Stage == "selfcheck" {
				hasReview = true
			}
			if failedCall(c.Outcome, c.RecoveryState) {
				hasFailed = true
			}
			hops = append(hops, LogisticsHop{
				At:                c.At,
				Role:              badge,
				Label:             hopLabel(c.Function, c.Stage),
				Stage:             c.Stage,
				Provider:          c.Provider,
				Model:             c.Model,
				Outcome:           c.Outcome,
				ErrorCode:         c.ErrorCode,
				ErrorDetail:       c.ErrorDetail,
				RecoveryState:     c.RecoveryState,
				RecoveryReason:    c.RecoveryReason,
				DurationMS:        c.DurationMS,
				InputTokens:       c.InputTokens,
				CachedInputTokens: c.CachedInputTokens,
				OutputTokens:      c.OutputTokens,
				Cost:              c.Cost,
				CacheSavings:      c.CacheSavings,
				CallID:            c.ID,
				UsageID:           c.UsageID,
				HasPayload:        c.HasPayload,
				RoutingTier:       c.RoutingTier,
				RoutingReason:     c.RoutingReason,
				RoutingSticky:     c.RoutingSticky,
				ToolCalls:         c.ToolCalls,
				ToolRounds:        c.ToolRounds,
			})
		}

		for _, a := range acts {
			if a.CreatedAt.After(latestAt) {
				latestAt = a.CreatedAt
			}
			outcome := "executed"
			if a.UndoneAt != nil {
				outcome = "undone"
			}
			hops = append(hops, LogisticsHop{
				At:      a.CreatedAt,
				Role:    frontDoor,
				Label:   "落库签收",
				Detail:  a.Summary,
				Stage:   "action",
				Outcome: outcome,
			})
		}

		if len(hops) == 0 {
			hops = append(hops, LogisticsHop{
				At:      turn.CreatedAt,
				Role:    frontDoor,
				Label:   "前台总管已受理",
				Detail:  clipText(turn.Answer, 80),
				Stage:   "answer",
				Outcome: "returned",
			})
		}

		status := "delivered"
		if allUndone && len(orderActions) > 0 {
			status = "undone"
		} else if (hasFailed && (strings.TrimSpace(turn.Answer) == "" || turn.CaptureErrorReason != "")) || (turn.CaptureErrorCode != "" && strings.TrimSpace(turn.Answer) == "") {
			status = "failed"
		}

		var shopkeeper *RoleBadge
		if shopID != "" {
			sk := makeBadge("shop:"+shopID, raw.Overrides, shopName)
			shopkeeper = &sk
		}

		roleList := make([]RoleBadge, 0, len(roleMap))
		for _, rb := range roleMap {
			roleList = append(roleList, rb)
		}
		sort.Slice(roleList, func(i, j int) bool {
			if roleList[i].Key == "secretary" {
				return true
			}
			if roleList[j].Key == "secretary" {
				return false
			}
			return roleList[i].Key < roleList[j].Key
		})

		itemIDs := make([]string, 0, len(itemSet))
		for id := range itemSet {
			itemIDs = append(itemIDs, id)
		}
		sort.Strings(itemIDs)

		title := clipText(turn.Question, 56)
		if title == "" {
			title = "前台指令处理"
		}
		order := Order{
			ID:              turn.ID,
			OrderCode:       orderCodeFrom(rootID),
			Kind:            "turn",
			Status:          status,
			StatusLabel:     statusLabel(status),
			Title:           title,
			Summary:         clipText(turn.Answer, 120),
			CreatedAt:       turn.CreatedAt,
			UpdatedAt:       latestAt,
			ShopID:          shopID,
			ShopName:        shopName,
			AreaName:        areaName,
			FrontDoor:       frontDoor,
			Shopkeeper:      shopkeeper,
			Roles:           roleList,
			Stepper:         buildStepper(status, hasPrep, hasReview),
			Hops:            hops,
			Receipt:         accumulateReceipt(hops),
			Actions:         orderActions,
			ItemIDs:         itemIDs,
			RootExecutionID: rootID,
		}
		order.diagnose(turn.CaptureErrorCode, turn.CaptureErrorReason, turn.CaptureReceiptText)
		allOrders = append(allOrders, order)
	}

	// 2. Build Deputy Run Orders (Workshop specialist orders).
	for _, run := range raw.Runs {
		calls := append([]RawCall(nil), callsByRoot[run.ID]...)
		sort.Slice(calls, func(i, j int) bool { return calls[i].At.Before(calls[j].At) })
		shopID, shopName, areaName := resolveShop(run.ThingID, raw.Items)

		primaryKey := "deputy"
		if shopID != "" {
			primaryKey = "shop:" + shopID
		}
		primaryBadge := makeBadge(primaryKey, raw.Overrides, shopName)
		roleMap := map[string]RoleBadge{primaryBadge.Key: primaryBadge}
		hops := make([]LogisticsHop, 0, len(calls)+1)
		hasPrep, hasReview := false, false
		latestAt := run.CreatedAt

		for _, c := range calls {
			if c.At.After(latestAt) {
				latestAt = c.At
			}
			rk := roles.FunctionToRoleKey(c.Function, c.Stage)
			if rk == "deputy" && shopID != "" {
				rk = "shop:" + shopID
			}
			badge := makeBadge(rk, raw.Overrides, shopName)
			roleMap[badge.Key] = badge
			if rk == "archivist" || c.Stage == "reader" {
				hasPrep = true
			}
			if rk == "auditor" || c.Stage == "selfcheck" {
				hasReview = true
			}
			hops = append(hops, LogisticsHop{
				At:                c.At,
				Role:              badge,
				Label:             hopLabel(c.Function, c.Stage),
				Stage:             c.Stage,
				Provider:          c.Provider,
				Model:             c.Model,
				Outcome:           c.Outcome,
				ErrorCode:         c.ErrorCode,
				ErrorDetail:       c.ErrorDetail,
				RecoveryState:     c.RecoveryState,
				RecoveryReason:    c.RecoveryReason,
				DurationMS:        c.DurationMS,
				InputTokens:       c.InputTokens,
				CachedInputTokens: c.CachedInputTokens,
				OutputTokens:      c.OutputTokens,
				Cost:              c.Cost,
				CacheSavings:      c.CacheSavings,
				CallID:            c.ID,
				UsageID:           c.UsageID,
				HasPayload:        c.HasPayload,
				RoutingTier:       c.RoutingTier,
				RoutingReason:     c.RoutingReason,
				RoutingSticky:     c.RoutingSticky,
				ToolCalls:         c.ToolCalls,
				ToolRounds:        c.ToolRounds,
			})
		}

		if len(hops) == 0 {
			hops = append(hops, LogisticsHop{
				At:        run.CreatedAt,
				Role:      primaryBadge,
				Label:     "门店委托单 · " + run.Kind,
				Detail:    clipText(run.Prompt, 80),
				Stage:     "run",
				Outcome:   run.Status,
				ErrorCode: run.Error,
			})
		}

		status := "working"
		switch run.Status {
		case "queued":
			status = "queued"
		case "running", "waiting":
			status = "working"
		case "done":
			status = "delivered"
		case "failed":
			status = "failed"
		}

		var shopkeeper *RoleBadge
		if shopID != "" {
			sk := makeBadge("shop:"+shopID, raw.Overrides, shopName)
			shopkeeper = &sk
		}

		roleList := make([]RoleBadge, 0, len(roleMap))
		for _, rb := range roleMap {
			roleList = append(roleList, rb)
		}
		sort.Slice(roleList, func(i, j int) bool { return roleList[i].Key < roleList[j].Key })

		itemIDs := []string{}
		if run.ThingID != "" {
			itemIDs = append(itemIDs, run.ThingID)
		}
		title := clipText(run.Prompt, 56)
		if title == "" {
			title = "深度委托 · " + run.Kind
		}
		summary := clipText(run.Output, 120)

		order := Order{
			ID:              run.ID,
			OrderCode:       orderCodeFrom(run.ID),
			Kind:            "deputy_run",
			Status:          status,
			StatusLabel:     statusLabel(status),
			Title:           title,
			Summary:         summary,
			CreatedAt:       run.CreatedAt,
			UpdatedAt:       latestAt,
			ShopID:          shopID,
			ShopName:        shopName,
			AreaName:        areaName,
			FrontDoor:       frontDoor,
			Shopkeeper:      shopkeeper,
			Roles:           roleList,
			Stepper:         buildStepper(status, hasPrep, hasReview),
			Hops:            hops,
			Receipt:         accumulateReceipt(hops),
			Actions:         []OrderAction{},
			ItemIDs:         itemIDs,
			RunID:           run.ID,
			RootExecutionID: run.ID,
		}
		order.diagnose("", run.Error, "")
		allOrders = append(allOrders, order)
	}

	sort.Slice(allOrders, func(i, j int) bool {
		if !allOrders[i].CreatedAt.Equal(allOrders[j].CreatedAt) {
			return allOrders[i].CreatedAt.After(allOrders[j].CreatedAt)
		}
		return allOrders[i].ID > allOrders[j].ID
	})

	filtered := make([]Order, 0, min(limit, len(allOrders)))
	for _, o := range allOrders {
		if filter.Status != "" && o.Status != filter.Status {
			continue
		}
		if filter.ShopID != "" && o.ShopID != filter.ShopID {
			continue
		}
		if filter.RoleKey != "" {
			matched := false
			for _, r := range o.Roles {
				if r.Key == filter.RoleKey {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		filtered = append(filtered, o)
		if len(filtered) >= limit {
			break
		}
	}

	var sum Summary
	var totalIn, totalCached int
	sum.TotalOrders = len(filtered)
	for _, o := range filtered {
		switch o.Status {
		case "queued", "dispatching", "working", "reviewing":
			sum.ActiveOrders++
		case "delivered":
			sum.DeliveredOrders++
		case "failed":
			sum.FailedOrders++
		case "undone":
			sum.UndoneOrders++
		}
		sum.TotalNetCost += o.Receipt.NetCost
		sum.TotalCacheSavings += o.Receipt.CacheSavings
		totalIn += o.Receipt.TotalInputTokens
		totalCached += o.Receipt.CachedInputTokens
	}
	if totalIn > 0 && totalCached > 0 {
		pct := float64(totalCached) * 100.0 / float64(totalIn)
		if pct > 100 {
			pct = 100
		}
		sum.OverallCacheHitRatePct = pct
	}

	return Response{Orders: filtered, Summary: sum}
}
