package relay

import "testing"

func TestByteSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 1536: "1.5 KiB", 5 << 20: "5.0 MiB", 3 << 30: "3.0 GiB"} {
		if got := byteSize(n); got != want {
			t.Errorf("byteSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestStatsCount(t *testing.T) {
	s := &Stats{}
	s.ReservationAllowed(false)
	s.ReservationAllowed(true) // a renewal is not a new reservation
	s.ConnectionOpened()
	s.ConnectionOpened()
	s.ConnectionClosed(0)
	s.BytesTransferred(100)
	s.ReservationClosed(1)
	got := s.Snapshot()
	if got.Reservations != 0 || got.ReservationsMade != 1 || got.Circuits != 1 || got.CircuitsMade != 2 || got.Bytes != 100 {
		t.Errorf("got %+v", got)
	}
}
