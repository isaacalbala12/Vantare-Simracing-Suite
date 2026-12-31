package rights

import (
	"slices"
	"strings"

	"vantare/core/internal/ipc"
)

func Access(rights []string) ipc.CatalogAccess {
	has := func(key string) bool { return slices.Contains(rights, key) }
	switch {
	case has("vantare.plan.founders"):
		return ipc.CatalogAccessFounders
	case has("vantare.plan.pro"), has("vantare.operational.owner"):
		return ipc.CatalogAccessPro
	case has("vantare.edition.launch_v1"):
		return ipc.CatalogAccessLaunchV1
	case has("vantare.operational.tester"), has("vantare.operational.nightly_tester"):
		return ipc.CatalogAccessPro
	default:
		return ipc.CatalogAccessFree
	}
}

const (
	moduleAnalysis = "vantare.module.analysis"
	moduleCalendar = "vantare.module.calendar"
	moduleEngineer = "vantare.module.engineer"
	moduleStrategy = "vantare.module.strategy"
)

// inTesting son los módulos en pruebas: Pro no los abre. Cuando uno salga, se
// quita de aquí; Análisis y Estrategia, también de `inTesting` en
// hub-web/src/renderer/app/navigation.ts.
var inTesting = []string{moduleAnalysis, moduleEngineer, moduleStrategy}

// opensModule es la tabla de planes para una cuenta con el acceso comprobado:
// Calendario es de todos; tester y Founders entran en lo que está en pruebas;
// Pro, cuando sale. Un permiso firmado de un módulo suelto también lo abre.
func opensModule(key string, catalog ipc.CatalogAccess, rights []string) bool {
	switch {
	case !catalog.AllowsModule(key):
		return false
	case key == moduleCalendar, catalog == ipc.CatalogAccessFounders, operational(rights), slices.Contains(rights, key):
		return true
	}
	return catalog == ipc.CatalogAccessPro && !slices.Contains(inTesting, key)
}

func operational(rights []string) bool {
	return slices.ContainsFunc(rights, func(key string) bool { return strings.HasPrefix(key, "vantare.operational.") })
}
