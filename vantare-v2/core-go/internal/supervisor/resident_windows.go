package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/launcher"
)

const residentVersion = 2
const requestLimit = 4096
const residentEvents = 32

type residentWorker struct {
	feedWorker
	processes     launcher.Processes
	policy        sync.Mutex
	closeProfiles []string
}

func (r *residentWorker) ForceOnExit() {
	r.cancel()
	if !r.policy.TryLock() {
		logf("cierre forzado de apps del Launcher: políticas Launcher ocupadas al cerrar")
		return
	}
	profiles := slices.Clone(r.closeProfiles)
	r.policy.Unlock()
	for n := 0; n < 4; n++ {
		if err := r.processes.Available(); err == nil {
			for _, profile := range profiles {
				if err := r.processes.RequestCloseProfile(profile); err != nil {
					logf("cierre forzado de apps del Launcher: %v", err)
				}
			}
			return
		}
		if n < 3 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	logf("cierre forzado de apps del Launcher: procesos Launcher ocupados al cerrar")
}

type resident struct {
	worker        *residentWorker
	path          string
	startup       bool
	registered    []int
	data          []byte
	document      launcher.Document
	status        ipc.LauncherStatus
	serial        uint64
	localDecision uint64
	active        ipc.RunID
	chain         *launcher.Chain
}

func StartResident(path string, profile *string, startup bool, pipe, image string) (Worker, error) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	worker := &residentWorker{feedWorker: feedWorker{cancel, done}}
	r := resident{worker: worker, path: path, startup: startup, document: launcher.DefaultDocument(), serial: uint64(time.Now().UnixMilli())}
	r.status.Profiles = []ipc.Registration{}
	if id, err := randomID(); err == nil {
		r.status.Extension = &ipc.ExecutionStatus{Instance: ipc.ResidentInstance(id), Capabilities: []ipc.Capability{}, FirstRetainedSeq: 1, Events: []ipc.ExecutionEvent{}}
	}
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		r.reload()
		if profile != nil && ctx.Err() == nil {
			r.launch(*profile)
		}
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for ticks := 0; ; ticks = (ticks + 1) % 10 {
			if ticks == 0 {
				r.reload()
			}
			pendingShortcuts(func(id int) {
				if slices.Contains(r.registered, id) && id > 0 && id <= len(r.document.Profiles) {
					r.launch(r.document.Profiles[id-1].ID)
				}
			})
			r.request()
			r.progress()
			if ticks == 0 {
				r.publish()
			}
			select {
			case <-ctx.Done():
				r.shutdown()
				return
			case <-ticker.C:
			}
		}
	}()
	return worker, nil
}

func (r *resident) clearShortcuts() {
	for _, id := range r.registered {
		unregisterShortcut(id)
	}
	r.registered = r.registered[:0]
	pendingShortcuts(nil)
}

func (r *resident) reload() {
	data, err := files.ReadOptional(r.path, files.MaxDocument)
	if err != nil {
		r.setError(err.Error())
		return
	}
	if r.data != nil && bytes.Equal(r.data, data) && r.status.Error == nil && !slices.ContainsFunc(r.status.Profiles, func(p ipc.Registration) bool { return p.Error != nil }) {
		return
	}
	document := launcher.DefaultDocument()
	if data != nil {
		document, err = launcher.DocumentFromBytes(data)
		if err != nil {
			r.setError(err.Error())
			return
		}
	}
	r.data = append([]byte{}, data...)
	r.document = document
	r.clearShortcuts()
	r.status.Error = nil
	r.status.Profiles = r.status.Profiles[:0]
	used := make(map[launcher.Hotkey]bool)
	var startupProfile *string
	var closeProfiles []string
	for i, profile := range document.Profiles {
		registration := ipc.Registration{Profile: profile.ID, Hotkey: profile.Hotkey}
		hotkey, err := launcher.ParseHotkey(profile.Hotkey)
		switch {
		case err != nil:
			message := err.Error()
			registration.Error = &message
		case hotkey == nil:
		case used[*hotkey]:
			message := "atajo asignado a otro perfil"
			registration.Error = &message
		default:
			if err := registerShortcut(i+1, *hotkey); err != nil {
				message := fmt.Sprintf("atajo %s en conflicto o no disponible: %v", profile.Hotkey, err)
				registration.Error = &message
			} else {
				registration.Registered = true
				used[*hotkey] = true
				r.registered = append(r.registered, i+1)
			}
		}
		r.status.Profiles = append(r.status.Profiles, registration)
		if profile.LaunchOnWindowsStartup && startupProfile == nil {
			startupProfile = &profile.ID
		}
		if profile.EffectivePolicy().Exit == launcher.CloseStarted {
			closeProfiles = append(closeProfiles, profile.ID)
		}
	}
	if r.startup {
		if err := registerStartup(r.path, startupProfile); err != nil {
			r.setError("inicio Windows: " + err.Error())
		} else {
			r.status.StartupProfile = startupProfile
		}
	}
	r.worker.policy.Lock()
	r.worker.closeProfiles = closeProfiles
	r.worker.policy.Unlock()
	r.publish()
}

func registerStartup(path string, profile *string) error {
	if profile == nil {
		return syncStartup(nil)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd, err := startupCommand(exe, path, *profile)
	if err != nil {
		return err
	}
	return syncStartup(&cmd)
}

func (r *resident) setError(message string) { r.status.Error = &message }

func (r *resident) launch(profile string) {
	switch {
	case r.chain != nil:
		r.setError("ya hay una cadena residente activa")
	default:
		index := slices.IndexFunc(r.document.Profiles, func(p launcher.Profile) bool { return p.ID == profile })
		if index < 0 {
			r.setError("perfil inexistente")
			break
		}
		chain, err := launcher.Start(r.document, r.document.Profiles[index], func(apps []launcher.App) launcher.Discovery { return launcher.Scan(apps, launcher.SystemSources()) }, &r.worker.processes, nil, r.path)
		if err != nil {
			r.setError(err.Error())
			break
		}
		r.status.Error = nil
		r.chain = chain
		r.active = r.appendEvent(ipc.EventKind{Kind: ipc.EventKindStarted})
	}
	r.publish()
}

func (r *resident) appendEvent(event ipc.EventKind) ipc.RunID {
	extension := r.status.Extension
	if extension == nil {
		return 0
	}
	seq := extension.FirstRetainedSeq + ipc.RunID(len(extension.Events))
	if seq == 0 || seq == math.MaxUint64 {
		r.status.Extension = nil
		return 0
	}
	if event.Kind == ipc.EventKindStarted {
		event.Run = seq
	}
	if len(extension.Events) == residentEvents {
		copy(extension.Events, extension.Events[1:])
		extension.Events = extension.Events[:residentEvents-1]
		extension.FirstRetainedSeq++
	}
	extension.Events = append(extension.Events, ipc.ExecutionEvent{Seq: seq, Kind: event})
	return seq
}

func (r *resident) request() {
	path := documentPath(r.path, "resident-request.json")
	raw, err := files.Read(path, requestLimit)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if _, err := removeOptional(path); err != nil {
		r.setError("consumir petición: " + err.Error())
		r.publish()
		return
	}
	var req ipc.LauncherRequest
	if err == nil {
		err = json.Unmarshal(raw, &req)
	}
	switch {
	case err != nil:
		r.setError("petición Launcher: " + err.Error())
	case req.Launch != nil:
		r.launch(req.Launch.Profile)
		return
	case req.Answer != nil:
		r.answer(*req.Answer)
	default:
		r.setError("petición Launcher no disponible")
	}
	r.publish()
}

func (r *resident) answer(answer ipc.LauncherRequestAnswer) {
	if answer.Action == ipc.LauncherActionTrust {
		r.setError("trust-requires-editor")
		return
	}
	current := r.status.Decision
	if r.chain == nil || current == nil || current.ID != answer.Decision {
		r.setError("decisión residente caducada o inválida")
		return
	}
	if slices.Contains(current.Actions, answer.Action) {
		r.chain.Answer(r.localDecision, answer.Action)
	} else if answer.Action == ipc.LauncherActionCancel && !slices.Contains(current.Actions, ipc.LauncherActionLeave) {
		r.chain.Cancel()
	} else {
		r.setError("decisión residente caducada o inválida")
		return
	}
	r.status.Decision = nil
	r.localDecision = 0
}

func (r *resident) progress() {
	if r.chain == nil {
		return
	}
	changed := false
	for draining := true; draining; {
		select {
		case p, ok := <-r.chain.Progress:
			if !ok {
				draining = false
				continue
			}
			changed = true
			r.status.Progress = p.Message
			if p.Decision != nil {
				if r.serial == math.MaxUint64 {
					r.status.Decision = nil
					r.status.Extension = nil
					continue
				}
				r.serial++
				r.localDecision = p.Decision.ID
				copy := *p.Decision
				copy.ID = r.serial
				r.status.Decision = &copy
			}
		default:
			draining = false
		}
	}
	if r.chain.Finished() {
		r.finish()
		changed = true
	}
	if changed {
		r.publish()
	}
}

func (r *resident) finish() {
	if err := r.chain.Shutdown(); err != nil {
		r.setError(err.Error())
	}
	if outcome, ok := r.chain.Outcome(); r.active != 0 && ok {
		r.appendEvent(ipc.EventKind{Kind: ipc.EventKindFinished, Run: r.active, FinishedOutcome: outcome})
	}
	r.chain = nil
	r.active = 0
	r.status.Decision = nil
	r.localDecision = 0
}

func (r *resident) publish() {
	r.status.UpdatedMs = uint64(time.Now().UnixMilli())
	r.status.Running = r.chain != nil
	r.writeStatus()
}

func (r *resident) writeStatus() {
	r.status.Version = residentVersion
	raw, err := jsonx.Marshal(r.status)
	if err == nil {
		path := documentPath(r.path, "resident-status.json")
		current, errRead := files.ReadOptional(path, files.MaxDocument)
		if errRead == nil {
			err = files.Save(path, raw, files.Observed(current), files.DefaultOptions())
		} else {
			err = errRead
		}
	}
	if err != nil {
		logf("estado Launcher residente: %v", err)
	}
}

func (r *resident) shutdown() {
	r.clearShortcuts()
	if r.chain != nil {
		r.finish()
	}
	for _, profile := range r.document.Profiles {
		if profile.EffectivePolicy().Exit == launcher.CloseStarted {
			if err := r.worker.processes.CloseProfile(profile.ID); err != nil {
				logf("cerrar aplicaciones de %s: %v", profile.ID, err)
			}
		}
	}
	r.status.Running = false
	r.status.UpdatedMs = 0
	r.writeStatus()
}
