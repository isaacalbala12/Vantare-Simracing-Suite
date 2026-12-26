package account

import (
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "account") {
		var target any
		switch {
		case m.Where == "failure":
			continue
		case m.Where != "request":
			target = &module.Value[View]{}
		case m.Name == "account.email":
			target = &struct {
				Action EmailIntent `json:"action"`
			}{}
		case m.Name == "account.portal":
			target = &struct {
				Page string `json:"page"`
			}{}
		case m.Name == "account.delete":
			target = &struct {
				ConfirmEmail ConfirmEmail `json:"confirmEmail"`
			}{}
		case m.Name == "account.purchase":
			target = &struct {
				Product string `json:"product"`
			}{}
		default:
			target = &struct{}{}
		}
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, target)
	}
}

func TestIntentsAreClosedAndRedacted(t *testing.T) {
	for _, raw := range []string{
		`{"action":"verify","code":"123456","extra":true}`, `{"action":"unknown"}`, `{"action":"resend","code":"1"}`,
		`{"action":"begin","mode":"signInCode","email":"a@b"}`, `{"action":"open","mode":"other"}`,
		`{"action":"reset","password":"x","sign_out_others":true}`, `{}`, `null`,
	} {
		var i EmailIntent
		if strict.Unmarshal([]byte(raw), &i) == nil {
			t.Error(raw, "se aceptó")
		}
	}
	var i EmailIntent
	if err := strict.Unmarshal([]byte(`{"action":"begin","mode":"signInPassword","email":"qa@example.invalid","password":"private"}`), &i); err != nil {
		t.Fatal(err)
	}
	if s := i.String() + i.GoString(); s != "EmailIntent([redacted])EmailIntent([redacted])" {
		t.Error(s)
	}
}

func TestViewRejectsOpenShapes(t *testing.T) {
	for _, raw := range []string{
		`{"tester":true,"status":"active","untilMs":1,"role":"owner"}`, `{"tester":true,"status":"active","until_ms":1}`,
		`{"tester":true,"status":"active","untilMs":-1}`, `{"tester":true,"status":"active"}`,
	} {
		if strict.Unmarshal([]byte(raw), &LicenseView{}) == nil {
			t.Error(raw)
		}
	}
}
