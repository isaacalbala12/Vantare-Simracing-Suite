package launcherresident

import (
	"vantare/core/internal/hubhost/calendar"
	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/ipc"
)

type scheduler struct {
	resident *state
	apps     *launcher.Module
	observe  func() any
}

// ForCalendar es el Lanzador que arma y dispara el Calendario. apps pone el
// discovery y observe la cuenta vigente (un ipc.AccountObservation o nil).
func (m *Module) ForCalendar(apps *launcher.Module, observe func() any) calendar.Launcher {
	return scheduler{&m.state, apps, observe}
}

func (s scheduler) Resident() calendar.Resident {
	var out calendar.Resident
	if !localOrRelative(s.resident.path) {
		out.Protected = true
		return out
	}
	out.Protected, _ = s.resident.document.read(s.resident.path)
	if status := s.resident.status(); status != nil {
		out.Online, out.Running, out.Execution = true, status.Running, status.Extension
	}
	return out
}

func (s scheduler) Profile(id, revision string) (calendar.LaunchProfile, error) {
	name, empty, decision, err := s.apps.Scheduled(id, revision)
	return calendar.LaunchProfile{Name: name, Empty: empty, DecisionRequired: decision}, err
}

func (s scheduler) Launch(generation, profile, revision, instance string) (string, error) {
	var observation *ipc.AccountObservation
	if value, ok := s.observe().(ipc.AccountObservation); ok {
		observation = &value
	}
	request, err := s.apps.LaunchForInstance(observation, generation, profile, revision, instance)
	return string(request), err
}
