package command

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

type drawerUnit struct {
	*fakeUnit
	savedDrawer string
}

func (u *drawerUnit) MemoryCommand(_ context.Context, c workspace.Command) error {
	u.savedDrawer = c.Drawer
	return nil
}
func TestOwnerDrawerMoveRejectsInvalidDrawerAndForgedMCPActor(t *testing.T) {
	u := &drawerUnit{fakeUnit: newFake()}
	cmd := workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(memory.NewID()), Drawer: "vault"}
	if err := Apply(t.Context(), u, cmd, time.Now()); err != nil || u.savedDrawer != "vault" {
		t.Fatal(err)
	}
	cmd.Drawer = "unknown"
	if err := Apply(t.Context(), u, cmd, time.Now()); !errors.Is(err, memory.ErrInvalid) {
		t.Fatal(err)
	}
	cmd.Type = "saveMCPMemory"
	cmd.Drawer = "work"
	cmd.Text = "Example"
	if err := Apply(t.Context(), u, cmd, time.Now()); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
}
