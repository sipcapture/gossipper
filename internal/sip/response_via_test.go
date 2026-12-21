package sip

import "testing"

func TestResponseViaTarget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		raw      string
		wantHost string
		wantPort int
		wantOK   bool
	}{
		{
			name:     "sent-by with port",
			raw:      "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP 10.0.0.1:5070;branch=z9hG4bK1\r\nCSeq: 1 NOTIFY\r\n\r\n",
			wantHost: "10.0.0.1", wantPort: 5070, wantOK: true,
		},
		{
			name:     "default port",
			raw:      "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP pbx.example.com;branch=z9hG4bK1\r\n\r\n",
			wantHost: "pbx.example.com", wantPort: 5060, wantOK: true,
		},
		{
			name:     "received and rport win",
			raw:      "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP 192.168.1.5:5060;rport=40123;received=203.0.113.7;branch=z9hG4bK1\r\n\r\n",
			wantHost: "203.0.113.7", wantPort: 40123, wantOK: true,
		},
		{
			name:     "rport without value keeps sent-by port",
			raw:      "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP 10.0.0.1:5080;rport;branch=z9hG4bK1\r\n\r\n",
			wantHost: "10.0.0.1", wantPort: 5080, wantOK: true,
		},
		{
			name:     "compact form and first of several",
			raw:      "SIP/2.0 180 Ringing\r\nv: SIP/2.0/UDP 10.0.0.2:5062;branch=a, SIP/2.0/UDP 10.0.0.3:5063;branch=b\r\nVia: SIP/2.0/UDP 10.0.0.4;branch=c\r\n\r\n",
			wantHost: "10.0.0.2", wantPort: 5062, wantOK: true,
		},
		{
			name:     "LF only line endings",
			raw:      "SIP/2.0 200 OK\nVia: SIP/2.0/UDP 10.0.0.1:5070;branch=z9hG4bK1\n\n",
			wantHost: "10.0.0.1", wantPort: 5070, wantOK: true,
		},
		{
			name:   "request is not a response",
			raw:    "BYE sip:a@b SIP/2.0\r\nVia: SIP/2.0/UDP 10.0.0.1:5070;branch=z9hG4bK1\r\n\r\n",
			wantOK: false,
		},
		{
			name:   "no Via",
			raw:    "SIP/2.0 200 OK\r\nCSeq: 1 NOTIFY\r\n\r\n",
			wantOK: false,
		},
		{
			name:   "Via only in body is ignored",
			raw:    "SIP/2.0 200 OK\r\nContent-Length: 40\r\n\r\nVia: SIP/2.0/UDP 10.0.0.1:5070;branch=x\r\n",
			wantOK: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			host, port, ok := ResponseViaTarget([]byte(tt.raw))
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if host != tt.wantHost || port != tt.wantPort {
				t.Fatalf("got %s:%d, want %s:%d", host, port, tt.wantHost, tt.wantPort)
			}
		})
	}
}
