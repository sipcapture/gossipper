package transport

import (
	"net"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestSharedUDPOpenClose(t *testing.T) {
	s, err := NewSharedUDP("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSharedUDPParallelReceivers(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("SO_REUSEPORT parallel listeners not used on this platform")
	}
	s, err := NewSharedUDPWithReceivers("127.0.0.1:0", 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if n := s.ReceiverCount(); n < 2 {
		t.Fatalf("expected at least 2 parallel receivers on unix, got %d", n)
	}
	la := net.JoinHostPort("127.0.0.1", strconv.Itoa(s.LocalPort()))
	remote, err := net.ResolveUDPAddr("udp", la)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("ping")
	if err := s.Send(payload, remote); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-s.Receive():
		if string(p.Data) != "ping" {
			t.Fatalf("payload = %q", p.Data)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for self-sent UDP packet")
	}
}

// Closing while packets arrive on several receivers must not panic: one
// readLoop used to close the merged channel while another still sent on it.
func TestSharedUDPCloseUnderLoad(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("SO_REUSEPORT parallel listeners not used on this platform")
	}
	for i := 0; i < 30; i++ {
		s, err := NewSharedUDPWithReceivers("127.0.0.1:0", 4)
		if err != nil {
			t.Fatal(err)
		}
		remote := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: s.LocalPort()}
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			c, err := net.DialUDP("udp", nil, remote)
			if err != nil {
				return
			}
			defer func() { _ = c.Close() }()
			for {
				select {
				case <-stop:
					return
				default:
					_, _ = c.Write([]byte("x"))
				}
			}
		}()
		time.Sleep(5 * time.Millisecond)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		// The channel closes once every receiver has stopped.
		timeout := time.After(2 * time.Second)
	drain:
		for {
			select {
			case _, ok := <-s.Receive():
				if !ok {
					break drain
				}
			case <-timeout:
				t.Fatal("incoming not closed after Close")
			}
		}
		close(stop)
		<-done
	}
}
