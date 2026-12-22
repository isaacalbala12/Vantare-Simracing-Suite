//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/account"
	"vantare/core/internal/hubhost/analysis"
	"vantare/core/internal/hubhost/calendar"
	"vantare/core/internal/hubhost/corelink"
	"vantare/core/internal/hubhost/diagnostics"
	"vantare/core/internal/hubhost/diskfiles"
	"vantare/core/internal/hubhost/home"
	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/notifications"
	"vantare/core/internal/hubhost/onboarding"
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
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

func openBrowser(url string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

// assemble monta el enlace con el núcleo y los módulos, en orden alfabético.
// Para añadir un módulo: una línea en la lista.
func assemble(args hubhost.Args, directory, channel string, confirm hubhost.Confirmation) (hubhost.Assembly, error) {
	env := args.Env
	if err := os.MkdirAll(env.DataDir, 0o755); err != nil {
		return hubhost.Assembly{}, err
	}
	photos, source, homePhotos, rights := coreFeeds(args.Pipe, directory)
	link, err := corelink.Start(args.Pipe, directory, photos, source, rights)
	if err != nil {
		return hubhost.Assembly{}, err
	}
	files := diskfiles.Files{}
	config := settings.Load(files, env, services.Version, nil, func(kind string) (json.RawMessage, bool) {
		defaults, ok := studio.Defaults(studio.WidgetKind(kind))
		return defaults.Settings, ok
	})
	consents := privacy.Open(files, consentEngine{}, env.DataDir)
	apps := launcher.New(env.Launcher, files)
	first := &onboarding.Module{Settings: config, Privacy: consents, Launcher: apps, Detect: onboarding.Detect}
	profile := &pilot.Module{}
	layout := func(path string) (map[string]json.RawMessage, bool, error) {
		document, err := settings.OpenDocument(files, path)
		return document.Fields, document.Observed != nil, err
	}
	editor := studio.New(files, env.Layout)
	modules := []module.Module{
		account.New(account.Options{Browser: openBrowser, IdentityChanging: profile.Forget}),
		analysis.New(env.Recordings),
		// Sin lanzador residente comprobado no se pueden armar lanzamientos.
		calendar.New(calendar.Options{Base: env.DataDir, Layout: env.Layout, NotificationsEnabled: config.NotificationsEnabled}),
		&diagnostics.Module{Protected: func() bool { return config.View().Protected }},
		&home.Module{Reader: home.Reader{Launcher: env.Launcher, Layout: env.Layout, Version: services.Version, Document: layout}, Photos: homePhotos},
		apps,
		notifications.Module{},
		first,
		profile,
		&preview.Module{
			Studio: editor,
			Capturer: &preview.Process{Root: filepath.Join(env.DataDir, "preview"),
				Executable: filepath.Join(directory, "vantare-overlays-rune.exe"), Protect: license.PrivateACL},
		},
		privacy.Module{State: consents, Recorder: &first.Exit},
		&report_local.Module{Root: directory},
		&roadmap.Module{},
		settings.Module{Settings: config},
		shortcuts.Module{Files: files, Path: env.Launcher},
		strategy.New(files, env.DataDir),
		editor,
		testing.New(env.DataDir),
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
