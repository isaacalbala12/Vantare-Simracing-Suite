package rights

import (
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	"vantare/core/internal/services/outcome"
)

// Revisión 6 (#3049): cada prueba describe lo que se exige; la que falla
// demuestra el fallo. No se ha arreglado nada.

// Iniciar sesión revoca primero (services/app.adopt, cambio de identidad) y
// renueva un instante después. Con el PC adelantado menos de los 300 s que se
// toleran, la frontera queda por delante de la credencial recién firmada.
func TestRevision6SigningInWorksWithAPCSlightlyAhead(t *testing.T) {
	const server = int64(1_800_000_000)
	for _, ahead := range []int64{0, 5, 30, 120} {
		s := newSigner(t, "test")
		o := open(t, t.TempDir(), s.public, wall(server+ahead)) // instalación nueva
		advance(t, o, photo(false), server+ahead, 0)
		must(t, o.Invalidate(wall(server+ahead+10), ticks(10))) // adopt()
		err := o.InstallOnline(s.credential(t, server+12, ownerGrant(server+month)), wall(server+ahead+12), ticks(12))
		if err == nil {
			continue
		}
		result := outcome.Failure(services.CoreError{Failure: services.CoreRejected}, outcome.Renewal(true)).Renewal
		_, _ = o.AdvanceObservedSession(photo(false), "", wall(server+ahead+12), wall(server+ahead+12), ticks(12))
		t.Errorf("PC %d s adelantado: %v, estado %s, respuesta %q, resultado %s", ahead, err, o.Policy().State.Kind, responseError(err, false), result)
		if err := o.InstallOnline(s.credential(t, server+12+ahead, ownerGrant(server+month)), wall(server+2*ahead+12), ticks(12+ahead)); err != nil {
			t.Errorf("y %d s después: %v", ahead, err)
		}
		if responseError(err, false) != ipc.Rejected {
			t.Error("la respuesta no es un rechazo")
		}
	}
}

// Límite conocido: Windows arranca adelantado, Vantare se abre y la hora se
// corrige sola. Hasta 5 minutos no se nota; con más, un núcleo relanzado pide
// recuperación en línea, que la devuelve. Distinguir la corrección de un reloj
// atrasado a propósito pide otra señal en disco.
func TestRevision6ACoreRestartAfterAClockCorrectionNeedsTheServerBeyondTheSkew(t *testing.T) {
	const start = int64(1_800_000_000)
	for _, ahead := range []int64{0, 200, 600, 5 * 3600} {
		s := newSigner(t, "test")
		keys := s.public
		credential := s.credential(t, start-day, ownerGrant(start+month))
		root := t.TempDir()
		o := open(t, root, keys, wall(start-3600))
		must(t, o.Install(credential, wall(start-3600), 0))
		must(t, o.Close())
		o = open(t, root, keys, wall(start+ahead))
		advance(t, o, photo(false), start+ahead, 1)
		if !advance(t, o, photo(true), start+60, 61).Engineer {
			t.Fatal("sin acceso de partida")
		}
		must(t, o.Close())
		o = open(t, root, keys, wall(start+62))
		known := ahead > 300
		if p := advance(t, o, photo(true), start+62, 1); p.Engineer == known || p.State.NeedsRecovery() != known {
			t.Errorf("arrancó %d s adelantado; relanzado en carrera: %s", ahead, p.State.Kind)
		}
		if known {
			must(t, o.InstallOnline(s.credential(t, start+63, ownerGrant(start+month)), wall(start+63), ticks(2)))
			if !advance(t, o, photo(true), start+64, 3).Engineer {
				t.Errorf("arrancó %d s adelantado: ni con internet vuelve", ahead)
			}
		}
		must(t, o.Close())
		o = open(t, root, keys, wall(start+2*day))
		if p := advance(t, o, photo(false), start+2*day, 1); !p.Engineer {
			t.Errorf("arrancó %d s adelantado; dos días después, sin internet: %s", ahead, p.State.Kind)
		}
	}
}
