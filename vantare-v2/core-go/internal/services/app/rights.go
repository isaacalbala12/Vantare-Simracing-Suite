package app

import (
	"errors"

	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/diagnostics"
	"vantare/core/internal/services/outcome"
)

func (a *App) policyReply() (ipc.ServicesReply, error) {
	policy, err := a.coreCommand(ipc.ControlCommandRead, "")
	if err != nil {
		return ipc.ServicesReply{}, err
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: policy, Message: policyMessage(policy)}, nil
}

func (a *App) licenseReply(command string) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	switch command {
	case ipc.ServicesCommandLicenseStatus:
		return a.policyReply()
	case ipc.ServicesCommandLicenseRenew, ipc.ServicesCommandLicenseRenewAutomatic:
		return a.renew(command == ipc.ServicesCommandLicenseRenewAutomatic)
	}
	device, err := license.LegacyFingerprint()
	if err != nil {
		return none, err
	}
	now, err := a.clock()
	if err != nil {
		return none, err
	}
	if err := a.ensureOAuth(now, false); err != nil {
		return none, err
	}
	if err := a.ensureData(now); err != nil {
		return none, err
	}
	// No se retiran derechos si la sesión no permite liberar el dispositivo.
	if err := a.revoke(outcome.DeviceReset); err != nil {
		return none, err
	}
	if err := license.ResetDevice(a.dataSession.Request(a.http, a.bridge, a.account, now), device); err != nil {
		var cooldown license.CooldownError
		if errors.As(err, &cooldown) {
			return ipc.ServicesReply{Result: ipc.ServicesReplyDeviceCooldown, ExpiresAt: &cooldown.UntilMs}, nil
		}
		return none, err
	}
	policy, err := a.coreCommand(ipc.ControlCommandRead, "")
	if err != nil {
		return none, err
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: policy, Message: "Dispositivo liberado; solicite una credencial nueva"}, nil
}

func (a *App) renew(automatic bool) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	// Sin configuración compilada no hay red, huella ni fallback de datos.
	if a.config.Supabase == nil || a.config.AnonKey == "" || a.config.LicenseKeys == "" {
		return none, services.ErrUnconfigured
	}
	device, err := license.LegacyFingerprint()
	if err != nil {
		return none, err
	}
	// Sin propietario no se inicia red: solo su ACK instala una licencia.
	if a.core == nil {
		return none, services.ErrUnconfigured
	}
	now, err := a.clock()
	if err != nil {
		return none, err
	}
	if err := a.ensureOAuth(now, automatic); err != nil {
		return none, err
	}
	// La marca se toma antes de pedir: el núcleo sabrá si la renovación empezó
	// después de la última revocación.
	before, err := a.coreCommand(ipc.ControlCommandRead, "")
	if err != nil {
		return none, err
	}
	credential, err := license.Renew(a.http, license.RemoteConfig{
		Supabase: a.config.Supabase, AnonKey: a.config.AnonKey, LicenseKeys: a.config.LicenseKeys,
	}, a.account, now, device)
	if err != nil {
		if observed := a.observeSessionError(err, outcome.Renewal(automatic)); observed != nil {
			return none, observed
		}
		if errors.Is(err, services.ErrInvalidCredential) {
			return none, services.ErrVersion
		}
		return none, err
	}
	// La respuesta no se guarda en services.
	text, err := jsonx.Marshal(credential)
	if err != nil {
		return none, services.ErrInvalidCredential
	}
	policy, err := a.coreSend(ipc.ControlCommand{Command: ipc.ControlCommandInstallOnline,
		Credential: string(text), Epoch: before.Epoch, Since: before.Revision})
	if err != nil {
		var core services.CoreError
		if errors.As(err, &core) && core.Failure == services.CoreRejected {
			current, readErr := a.coreCommand(ipc.ControlCommandRead, "")
			if readErr != nil {
				return none, readErr
			}
			if current.State.Kind == ipc.AccessStateClockBehind {
				return ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: current, Message: policyMessage(current)}, nil
			}
		}
		return none, err
	}
	if commercial(credential.Claims.Capabilities, now) {
		diagnostics.RecordOnce(diagnostics.Usage{Event: diagnostics.AccountSignedIn})
		diagnostics.RecordOnce(diagnostics.Usage{Event: diagnostics.CommercialLicenseObserved})
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: policy, Message: "Derechos verificados y guardados por el núcleo"}, nil
}

// commercial: hay una edición comprada vigente.
func commercial(capabilities []license.Capability, now uint64) bool {
	for _, c := range capabilities {
		switch c.Key {
		case "vantare.edition.launch_v1", "vantare.plan.founders":
			if c.Perpetual {
				return true
			}
		case "vantare.plan.pro":
			end, err := jsonx.ParseRFC3339(c.PaidThrough)
			if err == nil && end.Unix() >= 0 && uint64(end.Unix()) > now {
				return true
			}
		}
	}
	return false
}
