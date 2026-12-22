package rights

import (
	"slices"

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
