package media

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

// busyUDPPort holds a UDP port on 127.0.0.1 for the duration of the test, like the
// SIP socket of another gossipper instance that the computed media port runs into.
func busyUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c.LocalAddr().(*net.UDPAddr).Port
}

func wantMediaPortUnavailable(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s on a busy media port: got nil error, want ErrMediaPortUnavailable (no silent fallback to a random port)", what)
	}
	if !errors.Is(err, ErrMediaPortUnavailable) {
		t.Fatalf("%s on a busy media port: error %v does not wrap ErrMediaPortUnavailable", what, err)
	}
}

func TestStartEchoBusyMediaPortFails(t *testing.T) {
	port := busyUDPPort(t)
	s := NewSession()
	defer s.Stop()
	err := s.StartEcho(context.Background(), "127.0.0.1", port)
	if err == nil {
		rtp, _ := s.Ports()
		t.Fatalf("StartEcho on busy port %d succeeded on port %d; SDP advertised %d", port, rtp, port)
	}
	wantMediaPortUnavailable(t, "StartEcho", err)
}

func TestStartStreamBusyMediaPortFails(t *testing.T) {
	port := busyUDPPort(t)
	remote := busyUDPPort(t)
	s := NewSession()
	defer s.Stop()
	cfg := DefaultConfig("")
	cfg.Synthetic = true
	cfg.PacketDuration = 20 * time.Millisecond
	err := s.Start(context.Background(), Endpoint{IP: "127.0.0.1", Port: remote}, cfg, "127.0.0.1", port)
	wantMediaPortUnavailable(t, "Start", err)
}

func TestScaleRegisterStreamBusyMediaPortFails(t *testing.T) {
	port := busyUDPPort(t)
	remote := busyUDPPort(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng := NewScaleEngine()
	eng.Run(ctx)
	defer eng.Stop()
	cfg := DefaultConfig("")
	cfg.Synthetic = true
	err := eng.RegisterStream(ctx, "call-1", Endpoint{IP: "127.0.0.1", Port: remote}, cfg, "127.0.0.1", port)
	wantMediaPortUnavailable(t, "RegisterStream", err)
}

func TestStartEchoBindsAdvertisedPort(t *testing.T) {
	// Find a free port, release it, then ask StartEcho for exactly that port.
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	port := c.LocalAddr().(*net.UDPAddr).Port
	_ = c.Close()

	s := NewSession()
	defer s.Stop()
	if err := s.StartEcho(context.Background(), "127.0.0.1", port); err != nil {
		t.Fatalf("StartEcho(%d): %v", port, err)
	}
	if rtp, _ := s.Ports(); rtp != port {
		t.Fatalf("bound RTP port %d, want advertised %d", rtp, port)
	}
}
