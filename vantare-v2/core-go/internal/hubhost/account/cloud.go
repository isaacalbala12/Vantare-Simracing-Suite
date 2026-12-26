package account

import (
	"strings"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

// La cuenta del servidor: se pide cuando la pantalla la quiere y no pasa por la
// máquina de estados del acceso.

func noCloud() CloudView { return CloudView{Status: cloudUnknown, Deletion: deletionIdle} }

// forgetCloud suelta los datos de la sesión anterior. El aviso de «eliminada»
// aguanta hasta la siguiente entrada.
func (s *state) forgetCloud() {
	deletion := s.cloud.Deletion
	s.cloud, s.cloudWanted, s.deviceResetAt = noCloud(), false, nil
	if deletion == ipc.CloudDeleted {
		s.cloud.Deletion = deletion
	}
}

func (s *state) wantCloud() {
	if !s.signedIn() || s.pending[opDelete] {
		return
	}
	s.cloudWanted = true
	s.cloud.Deletion = deletionIdle
	if s.cloud.Status != ipc.CloudReady {
		s.cloud.Status = cloudLoading
	}
}

// canDelete: solo si el servidor lo ofrece y, sabiendo el correo, si coincide.
func (s *state) canDelete(confirm string) error {
	if err := s.canStart(opDelete); err != nil {
		return err
	}
	switch s.cloud.Status {
	case ipc.CloudReady:
		if s.cloud.Account == nil || !strings.EqualFold(strings.TrimSpace(confirm), s.cloud.Account.Email) {
			return errInvalid
		}
	case ipc.CloudIncomplete:
		if confirm == "" || len(confirm) > EmailMax {
			return errInvalid
		}
	default:
		return module.ErrDenied
	}
	return nil
}

func cloudAccount(data *ipc.CloudData) *CloudAccount {
	if data == nil {
		return nil
	}
	account := &CloudAccount{
		Email: data.Email, Google: data.Google, Discord: data.Discord, Password: data.Password, Plan: data.Plan,
	}
	if data.Name != nil {
		name := SafeName(*data.Name)
		account.Name = &name
	}
	return account
}

// cloudFailed atiende el fallo de transporte de las órdenes de la cuenta.
func (s *state) cloudFailed(op operation) bool {
	switch op {
	case opCloud:
		if s.cloud.Status == cloudLoading {
			s.cloud.Status = ipc.CloudFailed
		}
	case opDelete:
		// Pudo llegar al servidor: no se afirma nada.
		s.cloud.Deletion = ipc.CloudUnconfirmed
	case opBilling:
		message := billingFailed
		s.notice = &message
	default:
		return false
	}
	return true
}

const billingFailed = "No se ha podido abrir la página de pagos. Inténtalo de nuevo."

func (s *state) completeCloud(op operation, reply ipc.ServicesReply) {
	switch {
	case reply.Result == ipc.ServicesReplyError:
		s.cloudFailed(op)
		return
	case op == opBilling:
		return
	}
	result := reply.Cloud
	switch result.State {
	case ipc.CloudDeleted:
		if result.SignedOut {
			s.reducer.transition = idle
			s.reducer.reduce(&ipc.ServicesReply{
				Result: ipc.ServicesReplyAccount, AccountSession: ipc.AccountSessionSignedOut,
			}, true, false)
			s.name, s.photo, s.form, s.profileRequested = "", nil, nil, false
			s.purchaseMessage, s.deviceLimit = nil, false
		}
		s.cloud.Deletion = ipc.CloudDeleted
		s.forgetCloud()
	case ipc.CloudReady:
		s.cloud.Status, s.cloud.Account = ipc.CloudReady, cloudAccount(result.Data)
	case ipc.CloudNotOffered:
		s.cloud = noCloud()
		s.cloud.Status = ipc.CloudNotOffered
	case ipc.CloudIncomplete:
		s.cloud.Status = ipc.CloudIncomplete
		if op == opDelete {
			s.cloud.Deletion = ipc.CloudIncomplete
		}
	default:
		if op == opDelete {
			s.cloud.Deletion = result.State
		} else if s.cloud.Status != ipc.CloudReady && s.cloud.Status != ipc.CloudIncomplete {
			// Un fallo al releer no borra lo que ya se sabía.
			s.cloud.Status = ipc.CloudFailed
		}
	}
}
