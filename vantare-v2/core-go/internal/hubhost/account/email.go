package account

import (
	"strings"
	"time"
	"unicode"

	"vantare/core/internal/ipc"
)

type form struct {
	mode, stage string
	restarted   bool
	retryAt     time.Time
	message     string
}

func (f *form) view(now time.Time) *EmailView {
	left := max(f.retryAt.Sub(now), 0)
	seconds := int64(left / time.Second)
	if left%time.Second > 0 {
		seconds++
	}
	return &EmailView{f.mode, f.stage, f.restarted, uint16(min(seconds, RetryAfterMaxSeconds)), f.message}
}

func (f *form) accept(stage string, seconds uint64, message string, failed bool, now time.Time) {
	f.restarted = failed && stage == "form" && f.stage != "form"
	f.stage = stage
	f.retryAt = now.Add(time.Duration(min(seconds, RetryAfterMaxSeconds)) * time.Second)
	if f.restarted && (f.mode == "signInPassword" || f.mode == "signUpPassword") {
		f.message = "El acceso se reinició. Vuelve a introducir tu contraseña para continuar."
		return
	}
	f.message = Clean(message)
}

func validPassword(p string) bool {
	return len(p) <= PasswordMax && !strings.ContainsRune(p, 0)
}

// command traduce la orden si cabe en la fase actual.
func (f *form) command(i EmailIntent, now time.Time) (ipc.EmailAction, error) {
	ready := !now.Before(f.retryAt)
	switch {
	case i.Action == "begin" && f.stage == "form" && f.mode == i.Mode && ready:
		email := strings.TrimSpace(i.Email)
		if email == "" || len(email) > EmailMax || !strings.Contains(email, "@") ||
			strings.ContainsFunc(email, func(r rune) bool {
				return unicode.IsControl(r) || strings.ContainsRune(" \t\n\f\r", r)
			}) {
			break
		}
		withPassword := i.Mode == "signInPassword" || i.Mode == "signUpPassword"
		if !validPassword(i.Password) || withPassword != (i.Password != "") {
			break
		}
		return ipc.EmailAction{Action: ipc.EmailActionBegin, Mode: emailModes[i.Mode], Email: email, Password: i.Password}, nil
	case i.Action == "verify" && f.stage == "code" && len(i.Code) == CodeLength && strings.Trim(i.Code, "0123456789") == "":
		return ipc.EmailAction{Action: ipc.EmailActionVerify, Code: i.Code}, nil
	case i.Action == "reset" && f.stage == "newPassword" && i.Password != "" && validPassword(i.Password):
		return ipc.EmailAction{Action: ipc.EmailActionReset, Password: i.Password, SignOutOfOtherSessions: i.SignOutOthers}, nil
	case i.Action == "resend" && f.stage == "code" && ready:
		return ipc.EmailAction{Action: ipc.EmailActionResend}, nil
	case i.Action == "finish" && f.stage == "consent":
		return ipc.EmailAction{Action: ipc.EmailActionFinish}, nil
	case i.Action == "cancel":
		return ipc.EmailAction{Action: ipc.EmailActionCancel}, nil
	}
	return ipc.EmailAction{}, errInvalid
}
