package corelink

import (
	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

// Local es un efecto del Hub que el puente ejecuta él mismo. Va por la misma cola
// que las órdenes del servicio: nunca corre a la vez que un cierre de sesión. Un
// valor nil es «no se pudo» y cada módulo lo responde como tal.
type Local func(Ask) (any, error)

// Ask consulta al servicio por la misma conexión, dentro del mismo efecto: es el
// permiso que un efecto local pide al dueño de la cuenta.
type Ask func(ipc.ServicesCommand) (ipc.ServicesReply, error)

// open es el filtro que vantare.exe aplica a las órdenes que no son de acceso:
// política vigente y nada en carrera con derechos.
func open(p ipc.Policy) bool { return p.Current() && !(p.Live && p.State.PermitsAccess()) }

// OpenStore abre un almacén protegido donde lo abre el servicio: misma carpeta,
// mismo contexto y mismo cerrojo de escritor.
func OpenStore(context string) (services.Store, error) {
	root, err := ipc.RootFromEnv()
	if err != nil {
		return nil, services.ErrStorage
	}
	store, err := license.OpenStore(root.Services(), context)
	if err != nil {
		return nil, err
	}
	return store, nil
}
