package butler

import (
	"context"
	"errors"
	"testing"
)

func TestVaultSubjectOrBodyPreventsApproval(t *testing.T) {
	for _, subject := range []bool{true, false} {
		scope, f, r := reviewSetup()
		f.connected = true
		if subject {
			f.action.Subject = "passport: E1234567"
		} else {
			f.action.Body = "[vault] secret"
		}
		if _, err := r.Act(context.Background(), scope, f.action.Key(), "ok", ""); !errors.Is(err, ErrVaultOutboundBlocked) || f.count.Load() != 0 || f.action.State != Awaiting {
			t.Fatal(err, f.action.State)
		}
	}
}
