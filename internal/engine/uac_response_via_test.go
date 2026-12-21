package engine

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/sipcapture/gossipper/internal/scenario"
	"github.com/sipcapture/gossipper/internal/sip"
)

// uacNotifyScenario answers an in-dialog NOTIFY that comes from a peer other
// than the remote address (e.g. a PBX behind a proxy that sends NOTIFY after
// REFER straight to the UAC's Contact).
const uacNotifyScenario = `<?xml version="1.0" encoding="UTF-8"?>
<scenario name="UAC answers NOTIFY by Via">
  <send retrans="200">
    <![CDATA[
INVITE sip:[service]@[remote_ip]:[remote_port] SIP/2.0
Via: SIP/2.0/[transport] [local_ip]:[local_port];branch=[branch]
From: test <sip:test@[local_ip]:[local_port]>;tag=[pid]Tag[call_number]
To: [service] <sip:[service]@[remote_ip]:[remote_port]>
Call-ID: [call_id]
CSeq: 1 INVITE
Contact: <sip:test@[local_ip]:[local_port]>
Content-Length: 0

]]>
  </send>
  <recv response="200"/>
  <send>
    <![CDATA[
ACK sip:[service]@[remote_ip]:[remote_port] SIP/2.0
Via: SIP/2.0/[transport] [local_ip]:[local_port];branch=[branch]
From: test <sip:test@[local_ip]:[local_port]>;tag=[pid]Tag[call_number]
To: [service] <sip:[service]@[remote_ip]:[remote_port]>[peer_tag_param]
Call-ID: [call_id]
CSeq: 1 ACK
Content-Length: 0

]]>
  </send>
  <recv request="NOTIFY"/>
  <send>
    <![CDATA[
SIP/2.0 200 OK
[last_Via:]
[last_From:]
[last_To:]
[last_Call-ID:]
[last_CSeq:]
Content-Length: 0

]]>
  </send>
  <send>
    <![CDATA[
BYE sip:[service]@[remote_ip]:[remote_port] SIP/2.0
Via: SIP/2.0/[transport] [local_ip]:[local_port];branch=[branch]
From: test <sip:test@[local_ip]:[local_port]>;tag=[pid]Tag[call_number]
To: [service] <sip:[service]@[remote_ip]:[remote_port]>[peer_tag_param]
Call-ID: [call_id]
CSeq: 2 BYE
Content-Length: 0

]]>
  </send>
  <recv response="200"/>
</scenario>
`

// TestEngineUACAnswersRequestAtItsSource checks RFC 3261 §18.2.2 with
// RFC 3581 on the UAC side: a response to a request that came from a peer
// other than the remote address goes back to where the request came from,
// not to the remote address. The Via sent-by is not trusted: behind NAT it
// names an address that cannot be reached.
func TestEngineUACAnswersRequestAtItsSource(t *testing.T) {
	t.Parallel()

	vias := map[string]func(pbxPort int) string{
		"via names the pbx":    func(p int) string { return fmt.Sprintf("127.0.0.1:%d", p) },
		"via behind nat":       func(int) string { return "192.0.2.99:5060;rport" },
		"via is a domain name": func(int) string { return "pbx.invalid" },
	}
	for _, tr := range []string{"u1", "un"} {
		for name, via := range vias {
			t.Run(tr+"/"+name, func(t *testing.T) {
				t.Parallel()
				runUACNotifyFromOtherPeer(t, tr, via)
			})
		}
	}
}

func runUACNotifyFromOtherPeer(t *testing.T, transportMode string, notifyVia func(pbxPort int) string) {
	t.Helper()
	loopback := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0}
	proxy, err := net.ListenUDP("udp", loopback)
	if err != nil {
		t.Fatalf("ListenUDP(proxy) error = %v", err)
	}
	defer proxy.Close()
	pbx, err := net.ListenUDP("udp", loopback)
	if err != nil {
		t.Fatalf("ListenUDP(pbx) error = %v", err)
	}
	defer pbx.Close()
	pbxPort := pbx.LocalAddr().(*net.UDPAddr).Port

	// pbxGot receives the status line of what the PBX socket gets back.
	pbxGot := make(chan string, 4)
	// proxyGotResponse receives responses that wrongly land on the proxy.
	proxyGotResponse := make(chan string, 4)

	go func() {
		buf := make([]byte, 65535)
		_ = pbx.SetReadDeadline(time.Now().Add(udpMockServerIdleTimeout))
		n, _, err := pbx.ReadFromUDP(buf)
		if err != nil {
			return
		}
		line, _, _ := strings.Cut(string(buf[:n]), "\r\n")
		pbxGot <- line
	}()

	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 65535)
		var dialogTo, from, callID string
		for {
			_ = proxy.SetReadDeadline(time.Now().Add(udpMockServerIdleTimeout))
			n, addr, err := proxy.ReadFromUDP(buf)
			if err != nil {
				return
			}
			msg := sip.GetMessage()
			if err := sip.ParseInto(msg, buf[:n]); err != nil {
				sip.PutMessage(msg)
				return
			}
			if msg.StatusCode != 0 {
				proxyGotResponse <- msg.StartLine
				sip.PutMessage(msg)
				continue
			}
			via, _ := sip.Header(msg.Headers, "Via")
			cseq, _ := sip.Header(msg.Headers, "CSeq")
			callID, _ = sip.Header(msg.Headers, "Call-ID")
			from, _ = sip.Header(msg.Headers, "From")
			to, _ := sip.Header(msg.Headers, "To")
			method := strings.ToUpper(msg.Method)
			sip.PutMessage(msg)
			switch method {
			case "INVITE":
				dialogTo = to + ";tag=pbx"
				ok := fmt.Sprintf("SIP/2.0 200 OK\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\nContact: <sip:127.0.0.1:%d>\r\nContent-Length: 0\r\n\r\n",
					via, from, dialogTo, callID, cseq, pbxPort)
				_, _ = proxy.WriteToUDP([]byte(ok), addr)
			case "ACK":
				// The PBX sends NOTIFY straight to the UAC; its Via names the PBX.
				notify := fmt.Sprintf("NOTIFY sip:test@%s SIP/2.0\r\nVia: SIP/2.0/UDP %s;branch=z9hG4bK-notify-1\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: 10 NOTIFY\r\nEvent: refer\r\nSubscription-State: terminated;reason=noresource\r\nContent-Length: 0\r\n\r\n",
					addr.String(), notifyVia(pbxPort), dialogTo, from, callID)
				_, _ = pbx.WriteToUDP([]byte(notify), addr)
			case "BYE":
				ok := fmt.Sprintf("SIP/2.0 200 OK\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\nContent-Length: 0\r\n\r\n",
					via, from, to, callID, cseq)
				_, _ = proxy.WriteToUDP([]byte(ok), addr)
				return
			}
		}
	}()

	sc, err := scenario.ParseString(uacNotifyScenario)
	if err != nil {
		t.Fatalf("ParseString() error = %v", err)
	}
	app := New(Config{
		Scenario:      sc,
		Transport:     transportMode,
		LocalIP:       "127.0.0.1",
		RemoteHost:    "127.0.0.1",
		RemotePort:    proxy.LocalAddr().(*net.UDPAddr).Port,
		Service:       "echo",
		Rate:          100,
		TotalCalls:    1,
		MaxConcurrent: 1,
		DefaultRecvTO: defaultEngineTestRecvTO,
	})
	ctx, cancel := context.WithTimeout(context.Background(), defaultEngineTestRunTimeout)
	defer cancel()
	if err := app.Run(ctx); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	<-done

	select {
	case line := <-pbxGot:
		if line != "SIP/2.0 200 OK" {
			t.Fatalf("PBX got %q, want SIP/2.0 200 OK", line)
		}
	case line := <-proxyGotResponse:
		t.Fatalf("response to NOTIFY went to the remote address (%q), want the NOTIFY's source", line)
	case <-ctx.Done():
		t.Fatal("PBX never got the response to its NOTIFY")
	}
}

func TestResponseRoutes(t *testing.T) {
	t.Parallel()

	remote := &net.UDPAddr{IP: net.ParseIP("127.0.0.2"), Port: 5060}
	pbx := netip.MustParseAddrPort("127.0.0.1:5070")
	req := func(branch string, src netip.AddrPort) *sip.Message {
		return &sip.Message{
			Method:  "NOTIFY",
			Headers: map[string][]string{"Via": {"SIP/2.0/UDP 192.0.2.99:5060;branch=" + branch}},
			Source:  src,
		}
	}
	resp := func(branch string) []byte {
		return []byte("SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP 192.0.2.99:5060;branch=" + branch + "\r\nContent-Length: 0\r\n\r\n")
	}

	var r responseRoutes
	if got := r.dest(resp("b1"), remote); got != remote {
		t.Fatalf("empty table: dest = %v, want remote", got)
	}
	r.noteRequest(req("b1", pbx), remote)
	r.noteRequest(req("b2", remote.AddrPort()), remote)
	r.noteRequest(req("b3", netip.AddrPortFrom(netip.MustParseAddr("::ffff:127.0.0.3"), 5080)), remote)

	tests := []struct {
		name    string
		payload []byte
		want    string
	}{
		{"response to other peer's request", resp("b1"), "127.0.0.1:5070"},
		{"response to remote's request", resp("b2"), "127.0.0.2:5060"},
		{"IPv4-mapped source unmapped", resp("b3"), "127.0.0.3:5080"},
		{"unknown branch", resp("zz"), "127.0.0.2:5060"},
		{"request goes to remote", []byte("BYE sip:x SIP/2.0\r\nVia: SIP/2.0/UDP 1.2.3.4;branch=b1\r\n\r\n"), "127.0.0.2:5060"},
	}
	for _, tt := range tests {
		if got := r.dest(tt.payload, remote); got.String() != tt.want {
			t.Errorf("%s: dest = %v, want %s", tt.name, got, tt.want)
		}
	}

	// A request without a source (TCP, or built locally) is not noted.
	r.noteRequest(&sip.Message{Method: "BYE", Headers: map[string][]string{"Via": {"SIP/2.0/UDP h;branch=b4"}}}, remote)
	if got := r.dest(resp("b4"), remote); got != remote {
		t.Errorf("no source: dest = %v, want remote", got)
	}
	// Several Via values on one line: the top one's branch is the key.
	r.noteRequest(&sip.Message{Method: "NOTIFY", Source: pbx, Headers: map[string][]string{
		"Via": {"SIP/2.0/UDP 192.0.2.99;rport;branch=c1, SIP/2.0/UDP 192.0.2.98;branch=c2"},
	}}, remote)
	if got := r.dest(resp("c1"), remote); got.String() != "127.0.0.1:5070" {
		t.Errorf("comma list: dest = %v, want 127.0.0.1:5070", got)
	}
	// The table stays bounded and evicts the oldest routes first.
	for i := 0; i < 3*maxResponseRoutes; i++ {
		r.noteRequest(req(fmt.Sprintf("x%d", i), pbx), remote)
	}
	if n := len(r.byBranch); n > maxResponseRoutes || len(r.order) != n {
		t.Errorf("table size = %d (order %d), want <= %d", n, len(r.order), maxResponseRoutes)
	}
	last := fmt.Sprintf("x%d", 3*maxResponseRoutes-1)
	if got := r.dest(resp(last), remote); got.String() != "127.0.0.1:5070" {
		t.Errorf("newest route evicted: dest = %v", got)
	}
}

// TestResponseRoutesPort checks the port rule of RFC 3261 §18.2.2: the
// source port with rport or when sent-by is not the source address, the
// sent-by port otherwise.
func TestResponseRoutesPort(t *testing.T) {
	t.Parallel()

	remote := &net.UDPAddr{IP: net.ParseIP("127.0.0.2"), Port: 5060}
	src := netip.MustParseAddrPort("127.0.0.1:40000") // e.g. a send-only socket
	tests := []struct {
		name string
		via  string
		want string
	}{
		{"same host, no rport: sent-by port", "SIP/2.0/UDP 127.0.0.1:5070;branch=b", "127.0.0.1:5070"},
		{"same host, default port", "SIP/2.0/UDP 127.0.0.1;branch=b", "127.0.0.1:5060"},
		{"rport: source port", "SIP/2.0/UDP 127.0.0.1:5070;rport;branch=b", "127.0.0.1:40000"},
		{"NAT: source address", "SIP/2.0/UDP 10.1.2.3:5070;branch=b", "127.0.0.1:40000"},
		{"host name: source address", "SIP/2.0/UDP pbx.invalid:5070;branch=b", "127.0.0.1:40000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var r responseRoutes
			r.noteRequest(&sip.Message{Method: "NOTIFY", Source: src, Headers: map[string][]string{"Via": {tt.via}}}, remote)
			got := r.dest([]byte("SIP/2.0 200 OK\r\nVia: "+tt.via+"\r\n\r\n"), remote)
			if got.String() != tt.want {
				t.Fatalf("dest = %v, want %s", got, tt.want)
			}
		})
	}
}
