package orders

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

// ShopCard represents one active project workspace ("门店") managed by its shopkeeper.
type ShopCard struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Status         string     `json:"status"`
	AreaID         string     `json:"areaId,omitempty"`
	AreaName       string     `json:"areaName,omitempty"`
	Shopkeeper     RoleBadge  `json:"shopkeeper"`
	Headline       string     `json:"headline"`
	NextAction     string     `json:"nextAction,omitempty"`
	OpenTasks      int        `json:"openTasks"`
	OverdueTasks   int        `json:"overdueTasks"`
	DueIn7Days     int        `json:"dueIn7Days"`
	EstimatedHours float64    `json:"estimatedHours"`
	ActiveRuns     int        `json:"activeRuns"`
	Health         string     `json:"health"` // calm, busy, critical
	HealthLabel    string     `json:"healthLabel"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	HandoverAt     *time.Time `json:"handoverAt,omitempty"`
}

// AreaGroup aggregates shops under one Area Manager ("区域经理") using deterministic 0-LLM metrics.
type AreaGroup struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Manager        RoleBadge  `json:"manager"`
	Briefing       string     `json:"briefing"`
	Health         string     `json:"health"`
	HealthLabel    string     `json:"healthLabel"`
	ShopCount      int        `json:"shopCount"`
	OpenTasks      int        `json:"openTasks"`
	OverdueTasks   int        `json:"overdueTasks"`
	DueIn7Days     int        `json:"dueIn7Days"`
	EstimatedHours float64    `json:"estimatedHours"`
	Shops          []ShopCard `json:"shops"`
}

// ShopsResponse is returned by GET /v1/workspace/shops.
type ShopsResponse struct {
	Areas      []AreaGroup `json:"areas"`
	TotalShops int         `json:"totalShops"`
}

// RawShopRow is read from storage for one project workspace.
type RawShopRow struct {
	ID             string
	Name           string
	Status         string
	Goal           string
	AreaID         string
	AreaName       string
	Conclusion     string
	NextStep       string
	OpenTasks      int
	OverdueTasks   int
	DueIn7Days     int
	EstimatedHours float64
	ActiveRuns     int
	UpdatedAt      time.Time
	HandoverAt     *time.Time
}

// RawShopsData bundles storage rows for BuildShops.
type RawShopsData struct {
	Shops     []RawShopRow
	Overrides map[string]roles.StoredOverride
}

func shopHealth(overdue, due7, open int, hours float64) (string, string) {
	if overdue > 0 || due7 >= 3 || hours >= 20 {
		return "critical", "紧急推进"
	}
	if due7 > 0 || open >= 5 || hours >= 8 {
		return "busy", "节奏紧凑"
	}
	return "calm", "平稳运行"
}

// BuildShops groups project workspaces under their Area Managers with 0-LLM health briefings.
func BuildShops(raw RawShopsData) ShopsResponse {
	areaOrder := []string{}
	byArea := map[string]*AreaGroup{}

	for _, sh := range raw.Shops {
		h, hLabel := shopHealth(sh.OverdueTasks, sh.DueIn7Days, sh.OpenTasks, sh.EstimatedHours)
		headline := strings.TrimSpace(sh.Conclusion)
		if headline == "" {
			headline = strings.TrimSpace(sh.Goal)
		}
		if headline == "" {
			if sh.OpenTasks > 0 {
				headline = fmt.Sprintf("当前有 %d 项待推进事项", sh.OpenTasks)
			} else {
				headline = "暂无阻塞，可随时向掌门人下单推进"
			}
		}

		card := ShopCard{
			ID:             sh.ID,
			Name:           sh.Name,
			Status:         sh.Status,
			AreaID:         sh.AreaID,
			AreaName:       sh.AreaName,
			Shopkeeper:     makeBadge("shop:"+sh.ID, raw.Overrides, sh.Name),
			Headline:       clipText(headline, 96),
			NextAction:     clipText(sh.NextStep, 80),
			OpenTasks:      sh.OpenTasks,
			OverdueTasks:   sh.OverdueTasks,
			DueIn7Days:     sh.DueIn7Days,
			EstimatedHours: sh.EstimatedHours,
			ActiveRuns:     sh.ActiveRuns,
			Health:         h,
			HealthLabel:    hLabel,
			UpdatedAt:      sh.UpdatedAt,
			HandoverAt:     sh.HandoverAt,
		}

		areaKey := sh.AreaID
		areaName := strings.TrimSpace(sh.AreaName)
		if areaKey == "" || areaName == "" {
			areaKey = "unassigned"
			areaName = "独立门店"
		}
		grp, exists := byArea[areaKey]
		if !exists {
			mgrKey := "area:" + areaKey
			if areaKey == "unassigned" {
				mgrKey = "secretary"
			}
			mgr := makeBadge(mgrKey, raw.Overrides, "")
			if areaKey != "unassigned" {
				if ov, ok := raw.Overrides[mgrKey]; !ok || ov.CustomName == "" {
					mgr.Name = areaName + " 经理"
				}
			}
			grp = &AreaGroup{
				ID:      areaKey,
				Name:    areaName,
				Manager: mgr,
				Shops:   []ShopCard{},
			}
			byArea[areaKey] = grp
			areaOrder = append(areaOrder, areaKey)
		}
		grp.Shops = append(grp.Shops, card)
		grp.ShopCount++
		grp.OpenTasks += card.OpenTasks
		grp.OverdueTasks += card.OverdueTasks
		grp.DueIn7Days += card.DueIn7Days
		grp.EstimatedHours += card.EstimatedHours
	}

	areas := make([]AreaGroup, 0, len(areaOrder))
	for _, k := range areaOrder {
		g := byArea[k]
		sort.Slice(g.Shops, func(i, j int) bool {
			rank := map[string]int{"critical": 0, "busy": 1, "calm": 2}
			if rank[g.Shops[i].Health] != rank[g.Shops[j].Health] {
				return rank[g.Shops[i].Health] < rank[g.Shops[j].Health]
			}
			return g.Shops[i].OpenTasks > g.Shops[j].OpenTasks
		})
		g.Health, g.HealthLabel = shopHealth(g.OverdueTasks, g.DueIn7Days, g.OpenTasks, g.EstimatedHours)
		parts := []string{fmt.Sprintf("%d 家门店", g.ShopCount)}
		if g.OpenTasks > 0 {
			parts = append(parts, fmt.Sprintf("%d 项进行中", g.OpenTasks))
		}
		if g.OverdueTasks > 0 {
			parts = append(parts, fmt.Sprintf("%d 项已超期", g.OverdueTasks))
		} else if g.DueIn7Days > 0 {
			parts = append(parts, fmt.Sprintf("7天内 %d 项到期", g.DueIn7Days))
		}
		if g.EstimatedHours > 0 {
			parts = append(parts, fmt.Sprintf("约 %.1fh 工作量", g.EstimatedHours))
		}
		g.Briefing = strings.Join(parts, " · ")
		areas = append(areas, *g)
	}

	sort.Slice(areas, func(i, j int) bool {
		if areas[i].ID == "unassigned" && areas[j].ID != "unassigned" {
			return false
		}
		if areas[j].ID == "unassigned" && areas[i].ID != "unassigned" {
			return true
		}
		rank := map[string]int{"critical": 0, "busy": 1, "calm": 2}
		if rank[areas[i].Health] != rank[areas[j].Health] {
			return rank[areas[i].Health] < rank[areas[j].Health]
		}
		return areas[i].OpenTasks > areas[j].OpenTasks
	})

	return ShopsResponse{
		Areas:      areas,
		TotalShops: len(raw.Shops),
	}
}
