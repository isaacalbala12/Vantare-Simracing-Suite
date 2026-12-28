package launcher

import (
	"fmt"
	"math"
	"slices"
	"testing"

	engine "vantare/core/internal/launcher"
)

// La vista lleva la espera de cada programa, en su orden: el resumen del Hub no
// tiene que abrir ningún perfil en el editor para saberlas.
func TestViewCarriesEachDelay(t *testing.T) {
	profile := engine.NewProfile("p", "Perfil")
	profile.FirstStepDelay = 10
	profile.Steps = []engine.Step{{AppID: "lmu", DelaySeconds: 3}, {AppID: "obs", DelaySeconds: 5}, {AppID: "lmu", DelaySeconds: 7}}
	document := engine.Document{Profiles: []engine.Profile{profile}}
	view := full(nil, &document, &engine.Discovery{}, nil, false)
	if got := view.Profiles[0].Delays; !slices.Equal(got, []uint32{10, 5, 7}) {
		t.Fatal(got)
	}
}

// Con todos los perfiles y programas que se admiten, y las esperas más largas,
// la vista sigue cabiendo en un mensaje.
func TestViewWithEveryDelayStillFits(t *testing.T) {
	var document engine.Document
	for n := range profileLimit {
		profile := engine.NewProfile(fmt.Sprintf("p%d", n), fmt.Sprintf("Perfil %d", n))
		profile.FirstStepDelay = math.MaxUint32
		for range stepsMax {
			profile.Steps = append(profile.Steps, engine.Step{AppID: "crewchief", DelaySeconds: math.MaxUint32})
		}
		document.Profiles = append(document.Profiles, profile)
	}
	view := project(nil, &document, &engine.Discovery{}, nil, false)
	if view.Protected || len(view.Profiles) != profileLimit || len(view.Profiles[profileLimit-1].Delays) != stepsMax {
		t.Fatal(view.Protected, len(view.Profiles))
	}
}
