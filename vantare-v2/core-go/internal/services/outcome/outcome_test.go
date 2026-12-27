package outcome

import (
	"math"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

func ptr(v uint64) *uint64 { return &v }

func TestRenewalWindows(t *testing.T) {
	const hour, wall = 60 * 60_000, 1_000_000
	at := func(left uint64) ipc.Policy { return ipc.Policy{SignedUntilMs: ptr(wall + left)} }
	for _, c := range []struct {
		left        uint64
		due, urgent bool
	}{{36*hour + 1, false, false}, {36 * hour, true, false}, {hour + 1, true, false}, {hour, true, true}, {0, true, true}} {
		if RenewalDue(at(c.left), wall) != c.due || RenewalUrgent(at(c.left), wall) != c.urgent {
			t.Error(c.left)
		}
	}
	if RenewalDue(ipc.Policy{}, wall) || RenewalUrgent(ipc.Policy{}, wall) || !RenewalDue(at(0), math.MaxUint64) {
		t.Fatal("sin fecha o desbordamiento")
	}
}

func TestOnlyExplicitActionsRevoke(t *testing.T) {
	for _, action := range []Revocation{Logout, IdentityChange, DeviceReset} {
		e := Action(action)
		if !e.Revoke || e.SignOut != (action == Logout) || e.NeedsSignIn {
			t.Error(action)
		}
	}
	failures := []error{services.ErrAuthentication, services.ErrDenied, services.ErrConflict, services.ErrDeviceLimit,
		services.ErrInvalidCredential, services.ErrExpired, services.ErrOffline, services.ErrProtocol, services.ErrStorage,
		services.ErrClock, services.ErrAccountConflict, services.CoreError{Failure: services.CoreRejected}}
	for _, err := range failures {
		for i, origin := range []Origin{Renewal(false), Renewal(true), OAuth(false), OAuth(true)} {
			e := Failure(err, origin)
			if e.Revoke || e.SignOut || e.NeedsSignIn != (i > 0 && err == services.ErrAuthentication) {
				t.Error(err, i, e)
			}
		}
	}
}

func TestRepliesKeepTheReportedResult(t *testing.T) {
	denied := []string{ipc.AccessStateNoCredential, ipc.AccessStateRecoveryRequired, ipc.AccessStateClockBehind,
		ipc.AccessStateExpired, ipc.AccessStateRevoked, ipc.AccessStateUnavailable, ipc.AccessStateUnconfigured, ipc.AccessStateUpdateRequired}
	policy := func(kind string) ipc.Policy {
		return ipc.Policy{Version: ipc.ControlVersion, Revision: 1, CheckedAtMs: 1000, State: ipc.AccessState{Kind: kind}, SignedUntilMs: ptr(2000), GraceUntilMs: ptr(3_602_000)}
	}
	for _, kind := range denied {
		if Reply(ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: policy(kind)}).Renewal != ipc.RenewalOutcomeTransient {
			t.Error(kind)
		}
	}
	for _, kind := range []string{ipc.AccessStateActive, ipc.AccessStateGrace} {
		if Reply(ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: policy(kind)}).Renewal != ipc.RenewalOutcomeVerified {
			t.Error(kind)
		}
	}
	for _, renewal := range []ipc.RenewalOutcome{ipc.RenewalOutcomeVerified, ipc.RenewalOutcomeTransient, ipc.RenewalOutcomeDefinitive} {
		if got := Reply(ipc.ServicesReply{Result: ipc.ServicesReplyLicenseFailure, Outcome: renewal}); got != (Outcome{Renewal: renewal}) {
			t.Error(renewal, got)
		}
	}
	if Reply(ipc.ServicesReply{Result: ipc.ServicesReplyDeviceLimit}).Renewal != ipc.RenewalOutcomeDefinitive ||
		Reply(ipc.ServicesReply{Result: ipc.ServicesReplyError}).Renewal != ipc.RenewalOutcomeTransient {
		t.Fatal("clasificación")
	}
}
