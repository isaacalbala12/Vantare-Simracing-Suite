package launcherresident

import (
	"path/filepath"
	"testing"

	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	engine "vantare/core/internal/launcher"
)

func TestCalendarAdapter(t *testing.T) {
	f := idleState(t, func(d *engine.Document) {
		ask := engine.DefaultPolicy()
		d.Profiles[0].Policy = &ask
		silent := engine.NewProfile("silent", "Sin preguntas")
		d.Profiles = append(d.Profiles, silent)
	})
	f.publish()
	apps := launcher.New(f.path(), nil)
	t.Cleanup(func() { _ = apps.Close() })
	var observed any
	scheduler := New(f.path()).ForCalendar(apps, func() any { return observed })
	resident := scheduler.Resident()
	if !resident.Online || resident.Protected || resident.Running || resident.Execution == nil {
		t.Fatalf("%+v", resident)
	}
	revision := f.revision()
	profile, err := scheduler.Profile("qa", revision)
	must(t, err)
	if profile.Name != "QA" || profile.Empty || !profile.DecisionRequired {
		t.Errorf("%+v", profile)
	}
	profile, err = scheduler.Profile("silent", revision)
	must(t, err)
	if !profile.Empty || profile.DecisionRequired {
		t.Errorf("%+v", profile)
	}
	_, err = scheduler.Profile("missing", revision)
	is(t, err, module.ErrDenied)
	// Los conflictos llevan la vista con discovery: se prueban en launcher.
	_, err = scheduler.Launch("x", "qa", revision, instanceID)
	is(t, err, module.ErrDenied)
	_, err = scheduler.Launch(accountID, "qa", revision, instanceID)
	is(t, err, module.ErrCoreUnavailable)
	observed = *observation()
	_, err = scheduler.Launch(accountID, "qa", revision, instanceID)
	is(t, err, module.ErrBusy) // el discovery aún no ha visto esta revisión
	f.noOrder()
	unc := New(filepath.Join(`\\server\share`, "launcher.json")).ForCalendar(apps, func() any { return (*ipc.AccountObservation)(nil) })
	if !unc.Resident().Protected {
		t.Error("ruta de red")
	}
}
