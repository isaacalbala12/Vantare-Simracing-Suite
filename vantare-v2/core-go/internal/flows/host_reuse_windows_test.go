// El núcleo reutiliza la memoria de sus fotos en cada publicación: el canal de
// eventos no puede quedarse con nada de la que recibe.

package flows

import (
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// stamp escribe sobre la misma foto, como hace el núcleo: todos los coches
// llevan la secuencia en su contador de vueltas.
func stamp(photo *domain.Snapshot, sequence uint64) {
	photo.Sequence = sequence
	photo.State.SourceState = domain.SourceStateLive
	for i := range photo.State.Cars {
		photo.State.Cars[i].Laps = domain.Reliable(uint32(sequence))
	}
}

func reusedPhoto(epoch uint64) *domain.Snapshot {
	photo := domain.DefaultSnapshot()
	photo.Epoch = epoch
	for i := range 64 {
		photo.State.Cars = append(photo.State.Cars, domain.Car{ID: domain.CarID(i + 1)})
	}
	return &photo
}

func reuseRig(t *testing.T) (*EventHost, *EventClient) {
	t.Helper()
	name := pipeName("reuse")
	host, err := StartEventHost(name, 1, "", anyPeer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Close)
	client, err := ConnectEvents(name, nil, anyPeer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return host, client
}

func coherent(t *testing.T, frame Frame) uint64 {
	t.Helper()
	s := frame.Snapshot
	for _, car := range s.State.Cars {
		if uint64(car.Laps.Value) != s.Sequence {
			t.Fatalf("foto a medias: secuencia %d, coche %d en la vuelta %d", s.Sequence, car.ID, car.Laps.Value)
		}
	}
	return s.Sequence
}

func TestPublishingAnEventWithAFullJournalReusesTheCut(t *testing.T) {
	host := &EventHost{wake: make(chan struct{}, 1)}
	journal := NewJournal(Cursor{Epoch: 1})
	photo := reusedPhoto(1)
	publish := func() {
		stamp(photo, photo.Sequence+1)
		journal.push(PitOf(PitEvent{Sequence: photo.Sequence, Car: 1, InPits: true}))
		host.Publish(photo, journal)
	}
	for range journalRetention {
		publish()
	}
	if n := testing.AllocsPerRun(100, publish); n != 0 {
		t.Fatalf("reservas por publicación: %v", n)
	}
}

func TestAPhotoReusedAfterPublishingDoesNotChangeWhatIsServed(t *testing.T) {
	host, client := reuseRig(t)
	journal := NewJournal(host.Base())
	photo := reusedPhoto(1)
	stamp(photo, 1)
	host.Publish(photo, journal)
	// El núcleo ya está escribiendo la siguiente en la misma memoria.
	stamp(photo, 99)
	photo.State.Cars = photo.State.Cars[:1]
	for deadline := time.Now().Add(10 * time.Second); ; {
		frame := next(t, client)
		client.Ack(frame.Cursor())
		if frame.Snapshot.Sequence == 0 && time.Now().Before(deadline) {
			continue // aún no había llegado la publicación
		}
		if coherent(t, frame) != 1 || len(frame.Snapshot.State.Cars) != 64 {
			t.Fatalf("secuencia %d con %d coches", frame.Snapshot.Sequence, len(frame.Snapshot.State.Cars))
		}
		return
	}
}

func TestPublishingWhileTheConsumerReadsNeverTearsThePhoto(t *testing.T) {
	host, client := reuseRig(t)
	journal := NewJournal(host.Base())
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		photo := reusedPhoto(1)
		for sequence := uint64(1); ; sequence++ {
			select {
			case <-stop:
				return
			default:
			}
			stamp(photo, sequence)
			host.Publish(photo, journal)
			time.Sleep(10 * time.Microsecond)
		}
	}()
	defer func() { close(stop); <-stopped }()
	var last uint64
	for range 60 {
		frame := next(t, client)
		last = coherent(t, frame)
		client.Ack(frame.Cursor())
	}
	if last == 0 {
		t.Fatal("no se leyó ninguna publicación")
	}
}
