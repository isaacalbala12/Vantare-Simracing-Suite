package strategy

import (
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
)

func TestCorpus(t *testing.T) {
	seen := 0
	for _, m := range corpustest.Messages(t, "strategy") {
		label := m.Where + " " + m.Name
		var target any
		switch m.Where {
		case "request":
			switch m.Name {
			case "strategy.open", "strategy.view":
				target = &struct{}{}
			case "strategy.select":
				target = &selectParams{}
			case "strategy.create":
				target = &createParams{}
			case "strategy.confirm":
				target = &confirmParams{}
			case "strategy.save", "strategy.discard", "strategy.unaccept", "strategy.showAccepted":
				target = &revisionParams{}
			case "strategy.compute":
				target = &computeParams{}
			case "strategy.cancel":
				target = &cancelParams{}
			case "strategy.moveBoundary":
				target = &boundaryParams{}
			case "strategy.moveStop":
				target = &moveParams{}
			case "strategy.setStopService":
				target = &stopParams{}
			case "strategy.clearStopServices", "strategy.recalculate", "strategy.resetEdit", "strategy.accept", "strategy.compare":
				target = &planParams{}
			case "strategy.useComparison":
				target = &useParams{}
			case "strategy.pickFile":
				target = &pickParams{}
			case "strategy.export", "strategy.exportFile":
				target = &exportParams{}
			}
		case "response":
			switch m.Name {
			case "strategy.export":
				target = &module.Value[exportText]{}
			case "strategy.exportFile":
				target = &module.Value[exportFile]{}
			default:
				target = &module.Value[view]{}
			}
		case "failure":
			switch m.Name {
			case "strategyConflict":
				target = &conflictData{}
			case "strategyInvalidInput":
				target = &invalidInputData{}
			case "strategyInvalidStopService":
				target = &invalidStopData{}
			default:
				target = &struct{}{}
			}
		}
		if target == nil {
			t.Errorf("%s: sin tipo", label)
			continue
		}
		seen++
		corpustest.Roundtrip(t, label, m.Body, target)
	}
	if seen == 0 {
		t.Fatal("corpus vacío")
	}
}
