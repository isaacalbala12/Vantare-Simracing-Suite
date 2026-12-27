package launcher

import (
	"encoding/json"
	"fmt"
	"slices"

	"vantare/core/internal/hubhost/strict"
)

type (
	Running string
	Failure string
	Close   string
	Retry   string
)

const (
	RunningAsk     Running = "ask"
	RunningReuse   Running = "reuse"
	RunningRestart Running = "restart"

	FailureAsk      Failure = "ask"
	FailureStop     Failure = "stop"
	FailureContinue Failure = "continue"

	CloseAsk     Close = "ask"
	CloseLeave   Close = "leave"
	CloseStarted Close = "close-started"

	RetryAsk    Retry = "ask"
	RetryFailed Retry = "failed"
	RetryAll    Retry = "all"
)

func variant[T ~string](data []byte, out *T, valid ...T) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	if !slices.Contains(valid, T(text)) {
		return fmt.Errorf("política desconocida %q", text)
	}
	*out = T(text)
	return nil
}

func (v *Running) UnmarshalJSON(d []byte) error {
	return variant(d, v, RunningAsk, RunningReuse, RunningRestart)
}
func (v *Failure) UnmarshalJSON(d []byte) error {
	return variant(d, v, FailureAsk, FailureStop, FailureContinue)
}
func (v *Close) UnmarshalJSON(d []byte) error {
	return variant(d, v, CloseAsk, CloseLeave, CloseStarted)
}
func (v *Retry) UnmarshalJSON(d []byte) error {
	return variant(d, v, RetryAsk, RetryFailed, RetryAll)
}

// Policy son las preferencias de ejecución de un perfil.
type Policy struct {
	AlreadyRunning Running `json:"alreadyRunning" strict:"default"`
	Failure        Failure `json:"failure" strict:"default"`
	Cancel         Close   `json:"cancel" strict:"default"`
	Exit           Close   `json:"exit" strict:"default"`
	Retry          Retry   `json:"retry" strict:"default"`
	MaxRetries     uint8   `json:"maxRetries" strict:"default"`
	FirstStepDelay uint32  `json:"firstStepDelay" strict:"default"`
}

// DefaultPolicy es la política de un perfil nuevo: preguntar.
func DefaultPolicy() Policy {
	return Policy{AlreadyRunning: RunningAsk, Failure: FailureAsk, Cancel: CloseAsk, Exit: CloseAsk, Retry: RetryAsk}
}

// UnmarshalJSON rellena los campos ausentes, como serde(default).
func (p *Policy) UnmarshalJSON(data []byte) error {
	type plain Policy
	value := plain(DefaultPolicy())
	if err := strict.Unmarshal(data, &value); err != nil {
		return err
	}
	*p = Policy(value)
	return nil
}

// SetPolicy guarda la política y mantiene al día los campos de la versión 1.
func (p *Profile) SetPolicy(policy Policy) {
	p.FirstStepDelay = policy.FirstStepDelay
	p.MaxRetries = policy.MaxRetries
	p.ReuseRunning = policy.AlreadyRunning == RunningReuse
	p.ContinueOnError = policy.Failure == FailureContinue
	p.Policy = &policy
}

// EffectivePolicy es la política guardada o la que implican los campos antiguos.
func (p *Profile) EffectivePolicy() Policy {
	if p.Policy != nil {
		return *p.Policy
	}
	policy := Policy{
		AlreadyRunning: RunningRestart, Failure: FailureStop, Cancel: CloseLeave, Exit: CloseLeave,
		Retry: RetryFailed, MaxRetries: p.MaxRetries, FirstStepDelay: p.FirstStepDelay,
	}
	if p.ReuseRunning {
		policy.AlreadyRunning = RunningReuse
	}
	if p.ContinueOnError {
		policy.Failure = FailureContinue
	}
	return policy
}
