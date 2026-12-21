package sip

import "testing"

func TestResponseViaBranch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		raw    string
		want   string
		wantOK bool
	}{
		{"top via", "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP 10.0.0.1:5070;rport;branch=z9hG4bK1\r\nVia: SIP/2.0/UDP 10.0.0.9;branch=z9hG4bK9\r\n\r\n", "z9hG4bK1", true},
		{"compact form, first of a list", "SIP/2.0 180 Ringing\r\nv: SIP/2.0/UDP a;branch=b1, SIP/2.0/UDP b;branch=b2\r\n\r\n", "b1", true},
		{"LF line endings", "SIP/2.0 200 OK\nCSeq: 1 BYE\nVia: SIP/2.0/UDP a;branch=lf\n\n", "lf", true},
		{"request", "NOTIFY sip:a SIP/2.0\r\nVia: SIP/2.0/UDP a;branch=b1\r\n\r\n", "", false},
		{"no via", "SIP/2.0 200 OK\r\nCSeq: 1 BYE\r\n\r\n", "", false},
		{"via without branch", "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP a\r\n\r\n", "", false},
		{"via only in body", "SIP/2.0 200 OK\r\nContent-Length: 30\r\n\r\nVia: SIP/2.0/UDP a;branch=x\r\n", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ResponseViaBranch([]byte(tt.raw))
			if ok != tt.wantOK || got != tt.want {
				t.Fatalf("ResponseViaBranch() = %q, %v; want %q, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func BenchmarkResponseViaBranch(b *testing.B) {
	raw := []byte("SIP/2.0 200 OK\r\nFrom: <sip:a@b>;tag=1\r\nTo: <sip:c@d>;tag=2\r\nCall-ID: abc\r\nCSeq: 10 NOTIFY\r\nVia: SIP/2.0/UDP 10.0.0.1:5070;branch=z9hG4bK-1\r\nContent-Length: 0\r\n\r\n")
	b.ReportAllocs()
	for b.Loop() {
		_, _ = ResponseViaBranch(raw)
	}
}
