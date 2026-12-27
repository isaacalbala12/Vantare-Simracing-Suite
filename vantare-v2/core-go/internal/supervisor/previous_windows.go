package supervisor

import (
	"time"

	"golang.org/x/sys/windows"
)

// awaitPrevious decide qué hacer cuando ya hay otra instancia (#2873): si avisó
// de que se está cerrando se la espera sin ventana y con tope. Sin handle y sin
// tooSlow, la anterior sigue en marcha y se le pide abrir el Hub.
func awaitPrevious(closing bool, wait func(time.Duration) (windows.Handle, error)) (instance windows.Handle, tooSlow bool, err error) {
	if !closing {
		return 0, false, nil
	}
	instance, err = wait(PreviousWait)
	return instance, err == nil && instance == 0, err
}
