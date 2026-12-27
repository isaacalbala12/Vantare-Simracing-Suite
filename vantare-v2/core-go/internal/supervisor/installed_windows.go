package supervisor

import (
	"vantare/core/internal/launcher"
	"vantare/core/internal/updates"
)

// UseInstaller conecta el producto instalado con la supervisión; el motor de
// instalación es el vantare-motor.exe de cada raíz.
func (w *Wiring) UseInstaller() {
	engine := updates.Motor{}
	installer := &updates.Installer{
		Engine: engine, Feed: updates.NewFeed(), Channel: w.Channel, Version: w.Version,
		Signal: Signal, OfferRepair: offerRepair, NotifyBusy: notifyBusy,
		AskPrevious: askPrevious, NotifyBack: notifyBack,
		GameOpen: func() bool {
			open, err := launcher.LMUOpen(launcher.DefaultDocument())
			return err == nil && open
		},
		Session: func(root string, args []string, binDir string) (int, error) {
			config, err := Parse(args, binDir)
			if err != nil {
				return 1, err
			}
			config.Installation = root
			return w.Run(config)
		},
	}
	w.InstalledMode = installer.Run
	w.Apply = installer.Apply
	w.StartFeed = func(root string) (Worker, error) { return installer.StartFeed(root), nil }
	w.AdoptRecordings = installer.AdoptRecordings
	w.RecordNote = engine.LogOnce
}
