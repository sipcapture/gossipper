package media

import (
	"errors"
	"fmt"
	"net"
)

// ErrMediaPortUnavailable is returned when the RTP port that the call advertised in SDP
// cannot be bound. Media used to fall back to a random port here, which left the call
// without inbound RTP and no hint why: the peer keeps sending to the advertised port.
var ErrMediaPortUnavailable = errors.New("media port unavailable")

// listenMediaUDP binds the local RTP socket on exactly localIP:localPort.
// localPort 0 asks the kernel for any free port (nothing was advertised for it).
func listenMediaUDP(localIP string, localPort int) (*net.UDPConn, error) {
	localAddr := &net.UDPAddr{Port: localPort}
	if localIP != "" && localIP != "0.0.0.0" && localIP != "::" {
		localAddr.IP = net.ParseIP(localIP)
	}
	conn, err := net.ListenUDP("udp", localAddr)
	if err != nil {
		if localPort == 0 {
			return nil, err
		}
		return nil, fmt.Errorf("%w: cannot bind RTP port %s (advertised in SDP; another socket holds it, set -media_port to a free range): %v",
			ErrMediaPortUnavailable, localAddr.String(), err)
	}
	return conn, nil
}
