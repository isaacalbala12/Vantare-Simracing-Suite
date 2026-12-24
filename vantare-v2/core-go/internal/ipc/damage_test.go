package ipc

import (
	"bytes"
	"testing"

	"vantare/core/internal/domain"
)

// Sin pedir daños la foto no crece ni un byte; pidiéndolos, los campos nuevos
// ocupan poco y vuelven iguales al leerla.
func TestDamagePhotoSizeAndRoundTrip(t *testing.T) {
	photo := goldenPhotos(t, "lmu47", 5000)[0]
	damage := &photo.State.Player.Damage
	*damage = domain.Damage{}
	others := DemandFromMask(allSignals &^ (1 << Damage))
	plain := AppendSnapshot(nil, &photo, others)
	empty := AppendSnapshot(nil, &photo, All())

	want := domain.Damage{
		SuspensionWheels: domain.Reliable([4]float64{0.123456789, 0.5, 0.875, 1}),
		Zones:            domain.Reliable([8]uint8{0, 1, 2, 0, 2, 0, 1, 2}),
		PartDetached:     domain.Reliable(true),
		WheelsDetached:   domain.Stale([4]bool{true, false, false, true}),
		RepairS:          domain.Reliable(123.456),
		VehicleFile:      domain.Reliable("51_26_FERR16908376"),
	}
	*damage = want
	if got := AppendSnapshot(nil, &photo, others); !bytes.Equal(got, plain) {
		t.Errorf("sin pedir daños crece %d bytes", len(got)-len(plain))
	}
	full := AppendSnapshot(nil, &photo, All())
	if grown := len(full) - len(empty); grown <= 0 || grown > 512 {
		t.Errorf("los daños nuevos ocupan %d bytes", grown)
	}
	var message bytes.Buffer
	var scratch []byte
	if err := WriteSnapshot(&message, &photo, &scratch); err != nil {
		t.Fatal(err)
	}
	m, err := ReadMessage(&message)
	if err != nil {
		t.Fatal(err)
	}
	if err := restore(&m.Snapshot.Snapshot, nil, All(), All()); err != nil {
		t.Fatal(err)
	}
	got := m.Snapshot.Snapshot.State.Player.Damage
	if got.SuspensionWheels != want.SuspensionWheels || got.Zones != want.Zones || got.PartDetached != want.PartDetached ||
		got.WheelsDetached != want.WheelsDetached || got.RepairS != want.RepairS || got.VehicleFile != want.VehicleFile {
		t.Errorf("leído %+v", got)
	}
}
