package strategy

import "vantare/core/internal/hubhost/module"

// Los rechazos de strategy.* (HostError de Rust).
var (
	errDirty           = &module.Error{Kind: "strategyDirty"}
	errEditPending     = &module.Error{Kind: "strategyEditPending"}
	errImportFailed    = &module.Error{Kind: "strategyImportFailed"}
	errInvalidText     = &module.Error{Kind: "strategyInvalidText"}
	errFileUnavailable = &module.Error{Kind: "strategyFileUnavailable"}
	errFileTooLarge    = &module.Error{Kind: "strategyFileTooLarge"}
	errTargetExists    = &module.Error{Kind: "strategyTargetExists"}
	errPickExpired     = &module.Error{Kind: "strategyPickExpired"}
	errNotAcceptable   = &module.Error{Kind: "strategyNotAcceptable"}
	errNoAcceptedPlan  = &module.Error{Kind: "strategyNoAcceptedPlan"}
	errNothingToExport = &module.Error{Kind: "strategyNothingToExport"}
	errExportNotCsv    = &module.Error{Kind: "strategyExportNotCsv"}
	errFileInUse       = &module.Error{Kind: "strategyFileInUse"}
)

type invalidInputData struct {
	Field *string `json:"field"`
}

func errInvalidInput(field *string) *module.Error {
	return &module.Error{Kind: "strategyInvalidInput", Data: invalidInputData{field}}
}

type invalidStopData struct {
	Amount string  `json:"amount"`
	Reason string  `json:"reason"`
	Below  *Number `json:"below"`
	Above  *Number `json:"above"`
}

type conflictData struct {
	Current view `json:"current"`
}
