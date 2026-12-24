package launcher

import (
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
)

// ReadChecked lee una sola instantánea y la verifica; un perfil sin pasos no se
// lanza. El rechazo vacío es éxito.
func ReadChecked(path, profile, revision string) (Document, Profile, ipc.LaunchRejection) {
	document, found, rejection := ReadProfileChecked(path, profile, revision)
	if rejection == "" && len(found.Steps) == 0 {
		rejection = ipc.LaunchRejectionDocumentUnavailable
	}
	return document, found, rejection
}

// ReadProfileChecked admite un perfil vacío: en el ensayo significa sin pasos.
// No recarga, repara ni recurre a un documento en caché.
func ReadProfileChecked(path, profile, revision string) (Document, Profile, ipc.LaunchRejection) {
	data, err := files.Read(path, maxDocument)
	if err != nil {
		return Document{}, Profile{}, ipc.LaunchRejectionDocumentUnavailable
	}
	if contentHash(data) != revision {
		return Document{}, Profile{}, ipc.LaunchRejectionRevisionMismatch
	}
	document, err := DocumentFromBytes(data)
	if err == nil {
		for _, candidate := range document.Profiles {
			if candidate.ID == profile {
				return document, candidate, ""
			}
		}
	}
	return Document{}, Profile{}, ipc.LaunchRejectionDocumentUnavailable
}
