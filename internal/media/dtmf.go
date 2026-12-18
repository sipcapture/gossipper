package media

import (
	"context"
	"fmt"
	"math/rand"
	"net"
	"strings"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/srtp/v3"
)

// digitToEvent maps DTMF character to RFC 2833 event code.
// 0-9 -> 0-9, * -> 10, # -> 11, A-D -> 12-15
var digitToEvent = map[rune]uint8{
	'0': 0, '1': 1, '2': 2, '3': 3, '4': 4,
	'5': 5, '6': 6, '7': 7, '8': 8, '9': 9,
	'*': 10, '#': 11,
	'a': 12, 'A': 12, 'b': 13, 'B': 13, 'c': 14, 'C': 14, 'd': 15, 'D': 15,
}

const (
	defaultDTMFPayloadType = 101
	defaultDTMFClockRate   = 8000
	defaultInterDigitPause = 100 * time.Millisecond
	// dtmfPacketInterval is the time between the packets of one event.
	dtmfPacketInterval = 50 * time.Millisecond
	// dtmfEventPackets is how many packets carry one event before its end.
	dtmfEventPackets = 3
	// dtmfEndRepeats is how often the end packet is sent (RFC 4733 2.5.1.4).
	dtmfEndRepeats = 3
)

// BuildDTMFPackets generates RFC 4733 (RFC 2833) telephone-event RTP packets
// for one digit: a start packet with the marker bit, continuation packets
// with a growing duration, and the end packet (E bit) sent three times. All
// packets of the event carry the event's start timestamp; afterwards
// *timestamp points past the event, so the next digit is a new event.
func BuildDTMFPackets(digit rune, payloadType uint8, ssrc uint32, sequence *uint16, timestamp *uint32, clockRate uint32) ([][]byte, error) {
	event, ok := digitToEvent[digit]
	if !ok {
		return nil, fmt.Errorf("unsupported DTMF digit %q", digit)
	}
	if payloadType == 0 {
		payloadType = defaultDTMFPayloadType
	}
	if clockRate == 0 {
		clockRate = defaultDTMFClockRate
	}

	// Payload: event, E bit | R bit | volume, duration (big-endian 16-bit,
	// in timestamp units since the event's start).
	step := clockRate * uint32(dtmfPacketInterval/time.Millisecond) / 1000
	const volume = 10 // -10 dBm0
	var packets [][]byte
	duration := uint32(0)
	for i := 0; i < dtmfEventPackets+dtmfEndRepeats-1; i++ {
		end := i >= dtmfEventPackets-1
		if i < dtmfEventPackets {
			duration += step
		}
		flags := byte(volume)
		if end {
			flags |= 0x80
		}
		pkt := &rtp.Packet{
			Header: rtp.Header{
				Version:        2,
				PayloadType:    payloadType,
				SequenceNumber: *sequence,
				Timestamp:      *timestamp,
				SSRC:           ssrc,
				Marker:         i == 0,
			},
			Payload: []byte{event, flags, byte(duration >> 8), byte(duration & 0xff)},
		}
		raw, err := pkt.Marshal()
		if err != nil {
			return nil, err
		}
		packets = append(packets, raw)
		*sequence++
	}
	*timestamp += duration
	return packets, nil
}

// SendDTMF sends RFC 2833 DTMF packets to the remote endpoint.
// Digits: 0-9, *, #, A-D. Blocks until all digits are sent.
func (s *Session) SendDTMF(ctx context.Context, endpoint Endpoint, digits string, localIP string, localPort int) error {
	if endpoint.IP == "" || endpoint.Port <= 0 {
		return fmt.Errorf("invalid RTP endpoint %s:%d", endpoint.IP, endpoint.Port)
	}
	digits = strings.TrimSpace(digits)
	if digits == "" {
		return nil
	}
	for _, r := range digits {
		if _, ok := digitToEvent[r]; !ok {
			return fmt.Errorf("unsupported DTMF digit %q", r)
		}
	}

	// A running stream sends the events itself and keeps going.
	s.mu.Lock()
	reqCh, streamDone := s.dtmfReq, s.streamDone
	s.mu.Unlock()
	if reqCh != nil {
		req := dtmfRequest{digits: digits, done: make(chan error, 1)}
		select {
		case reqCh <- req:
			select {
			case err := <-req.done:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		case <-streamDone:
			// The stream ended meanwhile: send on a datapath of our own.
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	s.mu.Lock()
	mat := s.snapshotSRTPMaterial()
	obs := s.hepObserver
	callID := s.callID
	s.mu.Unlock()

	s.Stop()

	conn, dataPC, remoteAddr, err := s.openRTPDatapath(endpoint, localIP, localPort)
	if err != nil {
		return err
	}
	defer func() {
		s.closeTurnResources()
		_ = conn.Close()
	}()

	connLocalAddr := conn.LocalAddr().(*net.UDPAddr)
	connLocalIP := connLocalAddr.IP.String()
	connLocalPort := connLocalAddr.Port

	var enc *srtp.Context
	if mat != nil {
		var cerr error
		key, salt := mat.masterKey, mat.masterSalt
		if len(mat.localKey) > 0 {
			key, salt = mat.localKey, mat.localSalt
		}
		enc, cerr = srtp.CreateContext(key, salt, mat.profile)
		if cerr != nil {
			return fmt.Errorf("send_dtmf: SRTP: %w", cerr)
		}
	}

	ssrc := rand.Uint32()
	sequence := uint16(rand.Intn(65535))
	timestamp := rand.Uint32()
	clockRate := uint32(defaultDTMFClockRate)
	payloadType := uint8(defaultDTMFPayloadType)

	runes := []rune(digits)
	for idx, digit := range runes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		packets, err := BuildDTMFPackets(digit, uint8(payloadType), ssrc, &sequence, &timestamp, uint32(clockRate))
		if err != nil {
			return err
		}
		for i, raw := range packets {
			if i > 0 && i < dtmfEventPackets {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(dtmfPacketInterval):
				}
			}
			wire := raw
			if enc != nil {
				var encErr error
				wire, encErr = enc.EncryptRTP(nil, raw, nil)
				if encErr != nil {
					return encErr
				}
			}
			if _, err := dataPC.WriteTo(wire, remoteAddr); err != nil {
				return err
			}
			if obs != nil {
				_ = obs.SendRTP(time.Now(), connLocalIP, connLocalPort, remoteAddr.IP.String(), remoteAddr.Port, callID, raw)
			}
			s.mu.Lock()
			s.stats.RTPPacketsSent++
			s.stats.RTPOctetsSent += uint32(len(raw))
			s.mu.Unlock()
		}
		// Pause between digits (except after last)
		if idx < len(runes)-1 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(defaultInterDigitPause):
			}
			timestamp += clockRate * uint32(defaultInterDigitPause/time.Millisecond) / 1000
		}
	}
	return nil
}

// dtmfRequest asks a running stream loop to send digits.
type dtmfRequest struct {
	digits string
	done   chan error
}

// sendDTMFInStream sends digits as RFC 4733 events on a running stream's
// socket, with its SSRC and sequence numbers, starting at timestamp.
func (s *Session) sendDTMFInStream(ctx context.Context, w net.PacketConn, remote net.Addr, ssrc uint32, sequence *uint16, timestamp uint32, digits string, obs HEPObserver, callID string) error {
	var localIP, remoteIP string
	var localPort, remotePort int
	if la, ok := w.LocalAddr().(*net.UDPAddr); ok {
		localIP, localPort = la.IP.String(), la.Port
	}
	if ra, ok := remote.(*net.UDPAddr); ok {
		remoteIP, remotePort = ra.IP.String(), ra.Port
	}
	runes := []rune(digits)
	for idx, digit := range runes {
		packets, err := BuildDTMFPackets(digit, defaultDTMFPayloadType, ssrc, sequence, &timestamp, defaultDTMFClockRate)
		if err != nil {
			return err
		}
		for i, raw := range packets {
			if i > 0 && i < dtmfEventPackets {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(dtmfPacketInterval):
				}
			}
			wire := raw
			s.mu.Lock()
			enc := s.srtpSend
			s.mu.Unlock()
			if enc != nil {
				if wire, err = enc.EncryptRTP(nil, raw, nil); err != nil {
					return err
				}
			}
			if _, err := w.WriteTo(wire, remote); err != nil {
				return err
			}
			if obs != nil {
				_ = obs.SendRTP(time.Now(), localIP, localPort, remoteIP, remotePort, callID, raw)
			}
			s.mu.Lock()
			s.stats.RTPPacketsSent++
			s.stats.RTPOctetsSent += uint32(len(raw))
			s.mu.Unlock()
		}
		if idx < len(runes)-1 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(defaultInterDigitPause):
			}
			timestamp += defaultDTMFClockRate * uint32(defaultInterDigitPause/time.Millisecond) / 1000
		}
	}
	return nil
}
