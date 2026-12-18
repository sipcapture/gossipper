package media

import (
	"testing"

	"github.com/pion/rtp"
)

func TestBuildDTMFPacketsRFC4733(t *testing.T) {
	seq, ts := uint16(10), uint32(1000)
	raws, err := BuildDTMFPackets('5', 101, 42, &seq, &ts, 8000)
	if err != nil {
		t.Fatal(err)
	}
	if len(raws) != 5 {
		t.Fatalf("got %d packets, want 3 plus 2 end repeats", len(raws))
	}
	var last uint16
	for i, raw := range raws {
		var p rtp.Packet
		if err := p.Unmarshal(raw); err != nil {
			t.Fatal(err)
		}
		if p.PayloadType != 101 || p.SSRC != 42 || p.SequenceNumber != uint16(10+i) {
			t.Errorf("packet %d header %+v", i, p.Header)
		}
		// One event: every packet has the event's start timestamp.
		if p.Timestamp != 1000 {
			t.Errorf("packet %d timestamp %d, want 1000", i, p.Timestamp)
		}
		if p.Marker != (i == 0) {
			t.Errorf("packet %d marker %v", i, p.Marker)
		}
		if p.Payload[0] != 5 {
			t.Errorf("packet %d event %d, want 5 (E bit belongs in byte 1)", i, p.Payload[0])
		}
		end := p.Payload[1]&0x80 != 0
		if end != (i >= 2) {
			t.Errorf("packet %d end bit %v", i, end)
		}
		d := uint16(p.Payload[2])<<8 | uint16(p.Payload[3])
		if d < last {
			t.Errorf("packet %d duration %d after %d", i, d, last)
		}
		last = d
	}
	if last != 1200 {
		t.Errorf("event lasts %d timestamp units, want 1200 (150 ms at 8 kHz)", last)
	}
	if ts != 2200 || seq != 15 {
		t.Errorf("after the event: timestamp %d, sequence %d", ts, seq)
	}
	// The next digit is a new event.
	raws, _ = BuildDTMFPackets('#', 0, 42, &seq, &ts, 0)
	var p rtp.Packet
	_ = p.Unmarshal(raws[0])
	if p.Timestamp != 2200 || p.Payload[0] != 11 || p.PayloadType != 101 {
		t.Errorf("second event %+v %v", p.Header, p.Payload)
	}
}
