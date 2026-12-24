package supervisor

// Inicio con LMU: el perfil elegido arranca cuando el juego pasa de cerrado a
// abierto, también con la ventana del Hub cerrada.

import (
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/launcher"
	"vantare/core/internal/services"
)

// lmuEvery es el sondeo, que solo existe con un perfil elegido. lmuRetryFor es
// cuánto se insiste si la cuenta no contesta al abrir el juego.
const (
	lmuEvery    = 2 * time.Second
	lmuRetryFor = time.Minute
)

func (r *resident) watchLMU() {
	chosen := r.document.LmuTriggerProfile
	if chosen == nil {
		// Elegir perfil con LMU ya abierto no es una apertura.
		r.lmu, r.lmuPending = launcher.LmuTrigger{}, ""
		return
	}
	open, err := r.lmuOpen(r.document)
	if err != nil {
		r.setError("inicio con LMU: " + err.Error())
		r.publish()
		return
	}
	// El LMU que abre el propio perfil no lo vuelve a disparar.
	own := r.chain != nil && r.chainProfile == *chosen
	if r.lmu.Observe(true, open) && !own {
		r.lmuPending, r.lmuUntil = *chosen, time.Now().Add(lmuRetryFor)
	}
	// La apertura se olvida al cerrar el juego, cambiar de perfil, lanzarlo a
	// mano o pasar el plazo.
	if !open || own || r.lmuPending != *chosen || !time.Now().Before(r.lmuUntil) {
		r.lmuPending = ""
	}
	if r.lmuPending != "" && !r.launchOnLMU(*chosen) {
		r.lmuPending = ""
	}
}

// launchOnLMU pasa por las mismas defensas que un lanzamiento programado:
// documento en su revisión, derecho vigente fuera de pista y misma cuenta.
// retry dice que la cuenta no contestó y la apertura sigue pendiente; en pista
// o sin derecho no se insiste.
func (r *resident) launchOnLMU(profile string) (retry bool) {
	r.reload()
	if chosen := r.document.LmuTriggerProfile; chosen == nil || *chosen != profile {
		return false
	}
	defer r.publish()
	extension := r.status.Extension
	observation, err := r.observe()
	if extension == nil || err != nil || observation == nil {
		r.fail("inicio con LMU: cuenta o ejecución no disponibles")
		return extension != nil
	}
	request := ipc.LaunchChecked{Profile: profile, Revision: services.ContentHash(r.data), Account: observation.Generation}
	chain, rejection := r.prepareLaunch(request)
	switch rejection {
	case "":
		r.adopt(chain, beginRun(extension), &activeScope{request.Revision, request.Account}, profile, ipc.RunModeProfile, nil)
	case ipc.LaunchRejectionBusy:
		r.fail("ya hay una cadena residente activa")
	default:
		r.fail("inicio con LMU: " + string(rejection))
	}
	return rejection == ipc.LaunchRejectionAuthorityUnavailable
}
