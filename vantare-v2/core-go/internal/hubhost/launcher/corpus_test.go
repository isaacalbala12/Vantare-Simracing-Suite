package launcher

import (
	"os"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
)

func TestCorpus(t *testing.T) {
	type baseRevision struct {
		BaseRevision string `json:"baseRevision"`
	}
	empty := func() any { return &struct{}{} }
	view := func() any { return &module.Value[View]{} }
	requests := map[string]func() any{
		"launcher.get": empty, "launcher.scan": empty, "launcher.catalog": empty, "launcher.favorite": empty,
		"launcher.app.get": func() any { return &target{} }, "launcher.app.pick": func() any { return &target{} },
		"launcher.profile.get": func() any { return &target{} },
		"launcher.app.save": func() any {
			return &struct {
				Draft     AppDraft `json:"draft"`
				PickToken *string  `json:"pickToken"`
				baseRevision
			}{}
		},
		"launcher.app.remove": func() any { return &revised{} }, "launcher.profile.delete": func() any { return &revised{} },
		"launcher.profile.duplicate": func() any { return &revised{} }, "launcher.profile.prepareDuplicate": func() any { return &revised{} },
		"launcher.app.favorite": func() any {
			return &struct {
				ID       string `json:"id"`
				Favorite bool   `json:"favorite"`
				baseRevision
			}{}
		},
		"launcher.profile.option": func() any {
			return &struct {
				ID    string `json:"id"`
				Patch Option `json:"patch"`
				baseRevision
			}{}
		},
		"launcher.trigger": func() any {
			return &struct {
				ID *string `json:"id"`
				baseRevision
			}{}
		},
		"launcher.profile.save": func() any {
			return &struct {
				Draft Draft `json:"draft"`
				baseRevision
			}{}
		},
		"launcher.launch": func() any {
			return &struct {
				Profile string `json:"profile"`
				baseRevision
			}{}
		},
		"launcher.launchChecked": func() any {
			return &struct {
				Profile         string `json:"profile"`
				ArmedGeneration string `json:"armedGeneration"`
				baseRevision
			}{}
		},
	}
	requests["launcher.profile.favorite"] = requests["launcher.app.favorite"]
	responses := map[string]func() any{
		"launcher.get": view, "launcher.scan": view, "launcher.app.save": view, "launcher.app.remove": view,
		"launcher.app.favorite": view, "launcher.profile.delete": view, "launcher.profile.duplicate": view,
		"launcher.profile.favorite": view, "launcher.profile.option": view, "launcher.trigger": view,
		"launcher.profile.save":             view,
		"launcher.catalog":                  func() any { return &module.Value[catalogView]{} },
		"launcher.app.get":                  func() any { return &module.Value[appEditor]{} },
		"launcher.app.pick":                 func() any { return &module.Value[*PickedApp]{} },
		"launcher.profile.get":              func() any { return &module.Value[editorView]{} },
		"launcher.profile.prepareDuplicate": func() any { return &module.Value[prepared]{} },
		"launcher.launch":                   func() any { return &accepted{} }, "launcher.favorite": func() any { return &accepted{} },
		"launcher.launchChecked": func() any { return &module.Value[Queued]{} },
	}
	for _, m := range corpustest.Messages(t, "launcher") {
		var kind func() any
		switch m.Where {
		case "request":
			kind = requests[m.Name]
		case "response":
			kind = responses[m.Name]
		case "event":
			kind = view
		case "failure":
			kind = func() any {
				return &struct {
					Current View `json:"current"`
				}{}
			}
		}
		if kind == nil {
			t.Errorf("sin tipo: %s %s", m.Where, m.Name)
			continue
		}
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, kind())
	}
}

// Los mocks del Hub parten de los mismos valores que produce el anfitrión.
func TestHubFixtures(t *testing.T) {
	var editor editorView
	data, err := os.ReadFile("../../../../hub-web/fixtures/launcher-editor.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := strict.Unmarshal(data, &editor); err != nil {
		t.Fatal(err)
	}
	if got, want := marshal(t, newDraft()), marshal(t, editor.Draft); got != want {
		t.Errorf("borrador nuevo\n%s\n%s", got, want)
	}
}
