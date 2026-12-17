package mcp

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
)

type KeyInput struct {
	Name           string   `json:"name"`
	AllowedDrawers []string `json:"allowedDrawers"`
	AllowWrite     bool     `json:"allowWrite"`
}
type Key struct {
	KeyInput
	OwnerID    memory.ID  `json:"-"`
	ID         memory.ID  `json:"id"`
	Prefix     string     `json:"keyPrefix"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	RevokedAt  *time.Time `json:"revokedAt,omitempty"`
}

func (k Key) Allows(drawer string) bool {
	return k.RevokedAt == nil && k.OwnerID.Valid() && memorypolicy.DrawerRank(drawer) >= 0 && slices.Contains(k.AllowedDrawers, drawer)
}

type Arguments struct {
	Query, Kind, ProjectID, Status, Title, Due, Notes, TaskID, StepID, Note, Text, Drawer string
	BaseVersion, Limit                                                                    int
	Done                                                                                  *bool
	StepIndex                                                                             *int
}

type Record struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Drawer  string `json:"drawer"`
	Kind    string `json:"kind"`
	Origin  string `json:"-"`
	Version int    `json:"recordVersion"`
}

type Item struct {
	ID        string            `json:"id"`
	Title     string            `json:"title"`
	Status    string            `json:"status"`
	Kind      string            `json:"kind"`
	ProjectID string            `json:"projectId,omitempty"`
	Notes     string            `json:"notes,omitempty"`
	Due       string            `json:"due,omitempty"`
	Checklist []workspace.Check `json:"checklist,omitempty"`
	Version   int               `json:"baseVersion"`
}

func (k Key) Visible(i Item) bool {
	text := i.Title + "\n" + i.Notes
	for _, step := range i.Checklist {
		text += "\n" + step.Text
	}
	_, d, _ := memorypolicy.ScoreSensitivity(memorypolicy.SensitivityInput{Text: text})
	return k.Allows("work") && (d == "public" || k.Allows(d))
}

type Store interface {
	AuthenticateMCPKey(context.Context, string) (Key, error)
	Memories(context.Context, Key, Arguments, bool) ([]Record, error)
	Items(context.Context, Key, string, string, Arguments) ([]Item, error)
	Handover(context.Context, Key, string) (workspace.ProjectHandover, error)
	Execute(context.Context, Key, workspace.Command) (string, error)
}
type Server struct{ Store Store }

func (s Server) call(ctx context.Context, k Key, t tool, a Arguments) (any, error) {
	if k.RevokedAt != nil || !k.OwnerID.Valid() || (t.write && !k.AllowWrite) {
		return nil, memory.ErrForbidden
	}
	if a.Limit < 0 || a.Limit > 100 || a.BaseVersion < 0 || a.ProjectID != "" && !memory.ID(a.ProjectID).Valid() {
		return nil, memory.ErrInvalid
	}
	if a.Limit == 0 {
		a.Limit = 30
	}
	if t.Name == "recall_memories" || t.Name == "search_memories" {
		if strings.TrimSpace(a.Query) == "" {
			return nil, memory.ErrInvalid
		}
		rows, err := s.Store.Memories(ctx, k, a, t.Name == "recall_memories")
		if err != nil {
			return nil, err
		}
		visible := []Record{}
		for _, r := range rows {
			if k.Allows(r.Drawer) && (r.Origin == "owner" || r.Origin == "external") {
				visible = append(visible, r)
			}
		}
		return visible, nil
	}
	if t.Name != "save_memory" && !k.Allows("work") {
		return nil, memory.ErrForbidden
	}
	if a.Status != "" && !slices.Contains([]string{"todo", "doing", "waiting", "done", "cancelled"}, a.Status) {
		return nil, memory.ErrInvalid
	}
	if t.Name == "list_tasks" || t.Name == "list_projects" {
		kind := "task"
		if t.Name == "list_projects" {
			kind = "project"
			a.Limit = 100
		}
		return s.items(ctx, k, kind, "", a)
	}
	if a.ProjectID != "" || t.Name == "get_project_context" {
		if a.ProjectID == "" || !k.Allows("work") {
			return nil, memory.ErrInvalid
		}
		projects, err := s.items(ctx, k, "project", a.ProjectID, Arguments{Limit: 1})
		if err != nil || len(projects) != 1 {
			return nil, memory.ErrForbidden
		}
		if t.Name == "get_project_context" {
			h, err := s.Store.Handover(ctx, k, a.ProjectID)
			if err != nil {
				return nil, err
			}
			a.Status = "open"
			a.Limit = 100
			tasks, err := s.items(ctx, k, "task", "", a)
			return map[string]any{"project": projects[0], "handover": h, "openTasks": tasks}, err
		}
	}
	c := workspace.Command{RequestID: string(memory.NewID()), ProjectID: a.ProjectID, Summary: "MCP " + t.Name, Reason: "MCP " + t.Name}
	switch t.Name {
	case "save_memory":
		if strings.TrimSpace(a.Text) == "" {
			return nil, memory.ErrInvalid
		}
		if a.Kind == "" {
			a.Kind = "fact"
		}
		if !slices.Contains([]string{"fact", "decision", "plan", "intention", "preference"}, a.Kind) {
			return nil, memory.ErrInvalid
		}
		_, drawer, _ := memorypolicy.ScoreSensitivity(memorypolicy.SensitivityInput{Text: a.Text})
		if a.Drawer != "" && memorypolicy.DrawerRank(a.Drawer) < 0 {
			return nil, memory.ErrForbidden
		}
		if memorypolicy.DrawerRank(a.Drawer) > memorypolicy.DrawerRank(drawer) {
			drawer = a.Drawer
		}
		if !k.Allows(drawer) {
			// Move upward only. A key can never declassify content to make it fit.
			selected := ""
			for _, d := range k.AllowedDrawers {
				if memorypolicy.DrawerRank(d) >= memorypolicy.DrawerRank(drawer) && (selected == "" || memorypolicy.DrawerRank(d) < memorypolicy.DrawerRank(selected)) {
					selected = d
				}
			}
			if selected == "" {
				return nil, memory.ErrForbidden
			}
			drawer = selected
		}
		c.Type, c.Text, c.Kind, c.Drawer = "saveMCPMemory", a.Text, a.Kind, drawer
	case "create_task":
		if strings.TrimSpace(a.Title) == "" || (a.Kind != "" && a.Kind != "task" && a.Kind != "idea") || !k.Visible(Item{Title: a.Title, Notes: a.Notes}) {
			return nil, memory.ErrInvalid
		}
		c.Type, c.ID, c.Title, c.Text, c.Due = "addTask", string(memory.NewID()), a.Title, a.Notes, a.Due
		if a.Kind == "idea" {
			if a.Due != "" {
				return nil, memory.ErrInvalid
			}
			c.Type = "addIdea"
		}
	default:
		if !memory.ID(a.TaskID).Valid() {
			return nil, memory.ErrInvalid
		}
		tasks, err := s.items(ctx, k, "task", a.TaskID, Arguments{Limit: 1})
		if err != nil || len(tasks) != 1 {
			return nil, memory.ErrForbidden
		}
		task := tasks[0]
		if a.BaseVersion > 0 && task.Version != a.BaseVersion {
			return nil, memory.ErrConflict
		}
		c.ID, c.ExpectedItemVersion = task.ID, task.Version
		switch t.Name {
		case "update_task_status":
			if a.Status == "" {
				return nil, memory.ErrInvalid
			}
			if task.Status == a.Status {
				return map[string]any{"id": task.ID, "changed": false}, nil
			}
			c.Type, c.Status = "setTaskStatus", a.Status
		case "append_task_note":
			if strings.TrimSpace(a.Note) == "" {
				return nil, memory.ErrInvalid
			}
			if task.Notes != "" && !strings.HasSuffix(task.Notes, "\n") {
				task.Notes += "\n"
			}
			task.Notes += a.Note
			if !k.Visible(task) {
				return nil, memory.ErrForbidden
			}
			c.Type, c.Text = "setNotes", task.Notes
		case "toggle_checklist_item":
			if (a.StepID == "") == (a.StepIndex == nil) || a.Done == nil {
				return nil, memory.ErrInvalid
			}
			for i, step := range task.Checklist {
				if (a.StepIndex != nil && *a.StepIndex == i) || (a.StepID != "" && a.StepID == step.ID) {
					if step.Done == *a.Done {
						return map[string]any{"id": task.ID, "changed": false}, nil
					}
					c.Type, c.ItemID = "toggleCheck", step.ID
					break
				}
			}
			if c.ItemID == "" {
				return nil, memory.ErrNotFound
			}
		default:
			return nil, memory.ErrInvalid
		}
	}
	id, err := s.Store.Execute(ctx, k, c)
	if err != nil {
		return nil, err
	}
	return map[string]string{"id": id, "actionId": c.RequestID}, nil
}

func (s Server) items(ctx context.Context, k Key, kind, id string, a Arguments) ([]Item, error) {
	rows, err := s.Store.Items(ctx, k, kind, id, a)
	if err != nil {
		return nil, err
	}
	visible := []Item{}
	for _, row := range rows {
		if row.Kind == kind && (id == "" || id == row.ID) && k.Visible(row) {
			visible = append(visible, row)
		}
	}
	return visible, nil
}
