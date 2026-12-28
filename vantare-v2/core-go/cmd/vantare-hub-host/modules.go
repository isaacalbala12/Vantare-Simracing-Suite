//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"vantare/core/internal/hubhost"
	acchub "vantare/core/internal/hubhost/acc"
	"vantare/core/internal/hubhost/account"
	"vantare/core/internal/hubhost/analysis"
	"vantare/core/internal/hubhost/calendar"
	"vantare/core/internal/hubhost/diagnostics"
	"vantare/core/internal/hubhost/diskfiles"
	"vantare/core/internal/hubhost/engineer"
	"vantare/core/internal/hubhost/home"
	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/hubhost/launcherresident"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/notifications"
	"vantare/core/internal/hubhost/onboarding"
	"vantare/core/internal/hubhost/photos"
	"vantare/core/internal/hubhost/pilot"
	"vantare/core/internal/hubhost/preview"
	"vantare/core/internal/hubhost/privacy"
	"vantare/core/internal/hubhost/report_local"
	"vantare/core/internal/hubhost/roadmap"
	"vantare/core/internal/hubhost/settings"
	"vantare/core/internal/hubhost/shortcuts"
	"vantare/core/internal/hubhost/strategy"
	"vantare/core/internal/hubhost/studio"
	"vantare/core/internal/hubhost/testing"
	"vantare/core/internal/hubhost/transport"
	"vantare/core/internal/hubhost/triage"
	"vantare/core/internal/hubhost/updates"
	"vantare/core/internal/hubhost/window"
	"vantare/core/internal/hubhost/workshop"
	"vantare/core/internal/ipc"
	enginelauncher "vantare/core/internal/launcher"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/browser"
	motor "vantare/core/internal/updates"
)

// assemble monta el enlace con el núcleo y los módulos, en orden alfabético.
// Para añadir un módulo: una línea en la lista.
func assemble(args hubhost.Args, directory, channel string, confirm hubhost.Confirmation) (hubhost.Assembly, error) {
	env := args.Env
	if err := os.MkdirAll(env.DataDir, 0o755); err != nil {
		return hubhost.Assembly{}, err
	}
	link, feed, err := openLink(args.Pipe, directory)
	if err != nil {
		return hubhost.Assembly{}, err
	}
	files := diskfiles.Files{}
	startup := settings.InstalledStartup(os.Getenv("VANTARE_BETA_ROOT"), motor.Motor{})
	config := settings.Load(files, env, services.Version, startup, func(kind string) (json.RawMessage, bool) {
		defaults, ok := studio.Defaults(studio.WidgetKind(kind))
		return defaults.Settings, ok
	})
	consents := privacy.Open(files, consentEngine{}, env.DataDir)
	apps := launcher.New(env.Launcher, files)
	resident := launcherresident.New(env.Launcher)
	first := &onboarding.Module{Settings: config, Privacy: consents, Launcher: apps, Detect: onboarding.Detect}
	profile := &pilot.Module{}
	layout := func(path string) (map[string]json.RawMessage, bool, error) {
		document, err := settings.OpenDocument(files, path)
		return document.Fields, document.Observed != nil, err
	}
	editor := studio.New(files, env.Layout)
	recordings := analysis.New(env.Recordings)
	modules := []module.Module{
		acchub.New(func() enginelauncher.Document {
			if _, document, err := launcher.Open(env.Launcher); err == nil {
				return document
			}
			return enginelauncher.DefaultDocument()
		}),
		account.New(account.Options{Browser: browser.Open, IdentityChanging: profile.Forget}),
		recordings,
		analysis.NewMarks(recordings, env.DataDir),
		calendar.New(calendar.Options{Base: env.DataDir, Layout: env.Layout, NotificationsEnabled: config.NotificationsEnabled,
			Launcher: resident.ForCalendar(apps, link.AccountObservation)}),
		&diagnostics.Module{Protected: func() bool { return config.View().Protected }},
		engineer.New(files, env.Engineer, env.Launcher),
		&home.Module{Reader: home.Reader{Launcher: env.Launcher, Layout: env.Layout, Version: services.Version, Document: layout}, Photos: feed},
		apps,
		resident,
		notifications.Module{},
		first,
		photos.New(env.Launcher),
		profile,
		&preview.Module{
			Studio:   editor,
			Fixtures: filepath.Join(directory, "fixtures"),
			Capturer: &preview.Process{Root: filepath.Join(env.DataDir, "preview"),
				Motor: filepath.Join(directory, preview.Motor), Rune: filepath.Join(directory, preview.Rune),
				Protect: license.PrivateACL},
		},
		privacy.Module{State: consents, Recorder: &first.Exit},
		&report_local.Module{Root: directory},
		&roadmap.Module{},
		settings.Module{Settings: config},
		shortcuts.Module{Files: files, Path: env.Launcher},
		strategy.New(files, env.DataDir),
		editor,
		testing.New(env.DataDir, triage.View),
		transport.Module{},
		triage.Module{},
		updates.New(services.Version, channel),
		window.Module{},
	}
	scenes := &workshop.Module{Root: filepath.Join(directory, "fixtures"), Valid: func(data []byte) bool {
		_, err := ipc.SnapshotFromSavedJSON(data)
		return err == nil
	}}
	for _, m := range modules {
		if p, ok := m.(*preview.Module); ok {
			p.Workshop = scenes.Scenes
		}
	}
	modules = append(modules, scenes)
	return hubhost.Assembly{
		Core: link, Modules: modules, Confirm: confirm,
		Boot: func() hubhost.Boot {
			view := config.View()
			return hubhost.Boot{Palette: view.Appearance.Palette, Scheme: view.Appearance.Scheme,
				Zoom: view.Zoom, Minimized: view.General.Minimized}
		},
	}, nil
}
