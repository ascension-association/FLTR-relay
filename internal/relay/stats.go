package relay

import (
	"fmt"
	"sync/atomic"
	"time"

	pbv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/pb"
)

// Stats counts what the relay does, in memory only. It implements relayv2's
// MetricsTracer.
type Stats struct {
	started time.Time

	reservations       atomic.Int64 // active
	reservationsMade   atomic.Int64 // new, not renewals
	reservationsDenied atomic.Int64
	circuits           atomic.Int64 // open
	circuitsMade       atomic.Int64
	circuitsDenied     atomic.Int64
	bytes              atomic.Int64
}

// Snapshot is a copy of the counters at one moment.
type Snapshot struct {
	Uptime             time.Duration
	Reservations       int64
	ReservationsMade   int64
	ReservationsDenied int64
	Circuits           int64
	CircuitsMade       int64
	CircuitsDenied     int64
	Bytes              int64
}

// Snapshot returns the counters now.
func (s *Stats) Snapshot() Snapshot {
	return Snapshot{
		Uptime:             time.Since(s.started).Round(time.Second),
		Reservations:       s.reservations.Load(),
		ReservationsMade:   s.reservationsMade.Load(),
		ReservationsDenied: s.reservationsDenied.Load(),
		Circuits:           s.circuits.Load(),
		CircuitsMade:       s.circuitsMade.Load(),
		CircuitsDenied:     s.circuitsDenied.Load(),
		Bytes:              s.bytes.Load(),
	}
}

func (s Snapshot) String() string {
	return fmt.Sprintf("up %s, reservations %d active (%d made, %d denied), circuits %d open (%d made, %d denied), %s relayed",
		s.Uptime, s.Reservations, s.ReservationsMade, s.ReservationsDenied,
		s.Circuits, s.CircuitsMade, s.CircuitsDenied, byteSize(s.Bytes))
}

func byteSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func (s *Stats) RelayStatus(bool) {}

func (s *Stats) ConnectionOpened() {
	s.circuits.Add(1)
	s.circuitsMade.Add(1)
}

func (s *Stats) ConnectionClosed(time.Duration) { s.circuits.Add(-1) }

func (s *Stats) ConnectionRequestHandled(status pbv2.Status) {
	if status != pbv2.Status_OK {
		s.circuitsDenied.Add(1)
	}
}

func (s *Stats) ReservationAllowed(isRenewal bool) {
	if !isRenewal {
		s.reservations.Add(1)
		s.reservationsMade.Add(1)
	}
}

func (s *Stats) ReservationClosed(n int) { s.reservations.Add(-int64(n)) }

func (s *Stats) ReservationRequestHandled(status pbv2.Status) {
	if status != pbv2.Status_OK {
		s.reservationsDenied.Add(1)
	}
}

func (s *Stats) BytesTransferred(n int) { s.bytes.Add(int64(n)) }
