//go:build windows

package main

import (
	"errors"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/privacy"
	"vantare/core/internal/services"
	"vantare/core/internal/services/diagnostics"
)

// consentEngine es el motor de consentimientos de los servicios.
type consentEngine struct{}

func fileBusy(err error) error {
	if errors.Is(err, services.ErrBusy) {
		return module.ErrFileBusy
	}
	return err
}

func (consentEngine) Root() (string, error) { return diagnostics.DataRoot() }
func (consentEngine) Configured() bool      { return diagnostics.Configured() }

func (consentEngine) Load(root string) (privacy.Choice, error) {
	p, err := diagnostics.Load(root)
	return privacy.Choice(p), err
}

func (consentEngine) DiscardDisabled(root string, value privacy.Choice) error {
	return fileBusy(diagnostics.Privacy(value).DiscardDisabled(root))
}

func (consentEngine) Save(root string, next privacy.Choice, persist func(privacy.Choice) error) (privacy.Choice, error) {
	saved, err := diagnostics.Save(root, diagnostics.Privacy(next), func(p diagnostics.Privacy) error {
		return persist(privacy.Choice(p))
	})
	return privacy.Choice(saved), fileBusy(err)
}
