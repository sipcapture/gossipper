package media

import (
	"context"
	"net"
	"testing"
	"time"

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

// TestSendDTMFDuringStream: digits sent while a stream runs go out on the
// stream's socket and SSRC, with continuing sequence numbers, and the
// stream keeps going afterwards.
func TestSendDTMFDuringStream(t *testing.T) {
	peer, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	s := NewSession()
	cfg := DefaultConfig("")
	cfg.Synthetic = true
	ep := Endpoint{IP: "127.0.0.1", Port: peer.LocalAddr().(*net.UDPAddr).Port}
	if err := s.Start(ctx, ep, cfg, "127.0.0.1", 0); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()

	type got struct {
		pkt  rtp.Packet
		from string
	}
	pkts := make(chan got, 1000)
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := peer.ReadFromUDP(buf)
			if err != nil {
				close(pkts)
				return
			}
			var p rtp.Packet
			if p.Unmarshal(append([]byte(nil), buf[:n]...)) == nil {
				pkts <- got{p, from.String()}
			}
		}
	}()

	time.Sleep(200 * time.Millisecond)
	if err := s.SendDTMF(ctx, ep, "1#", "127.0.0.1", 0); err != nil {
		t.Fatalf("SendDTMF: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	if !running {
		t.Fatal("stream stopped by SendDTMF")
	}
	s.Stop()
	_ = peer.SetReadDeadline(time.Now().Add(100 * time.Millisecond))

	var (
		from        string
		lastSeq     uint16
		n           int
		ends        = map[uint8]bool{}
		audioBefore int
		audioAfter  int
	)
	for g := range pkts {
		if n == 0 {
			from = g.from
		} else {
			if g.from != from {
				t.Fatalf("packet from %s, stream from %s", g.from, from)
			}
			if g.pkt.SequenceNumber != lastSeq+1 {
				t.Fatalf("sequence %d after %d", g.pkt.SequenceNumber, lastSeq)
			}
		}
		if g.pkt.SSRC != cfg.SSRC {
			t.Fatalf("SSRC %x, stream %x", g.pkt.SSRC, cfg.SSRC)
		}
		lastSeq = g.pkt.SequenceNumber
		n++
		switch g.pkt.PayloadType {
		case defaultDTMFPayloadType:
			if g.pkt.Payload[1]&0x80 != 0 {
				ends[g.pkt.Payload[0]] = true
			}
		case cfg.PayloadType:
			if len(ends) == 0 {
				audioBefore++
			} else if len(ends) == 2 {
				audioAfter++
			}
		}
	}
	if !ends[1] || !ends[11] {
		t.Errorf("events ended: %v, want 1 and 11", ends)
	}
	if audioBefore < 5 || audioAfter < 5 {
		t.Errorf("audio before %d, after %d packets", audioBefore, audioAfter)
	}
}
