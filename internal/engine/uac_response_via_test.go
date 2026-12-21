package engine

import (
	"context"
	"fmt"
	"net"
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

// TestEngineUACAnswersInDialogRequestByVia checks RFC 3261 §18.2.2 on the UAC
// side: a response to a request that came from a peer other than the remote
// address goes to the request's top Via sent-by, not to the remote address.
func TestEngineUACAnswersInDialogRequestByVia(t *testing.T) {
	t.Parallel()

	for _, tr := range []string{"u1", "un"} {
		t.Run(tr, func(t *testing.T) {
			t.Parallel()
			runUACNotifyByVia(t, tr)
		})
	}
}

func runUACNotifyByVia(t *testing.T, transportMode string) {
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
				notify := fmt.Sprintf("NOTIFY sip:test@%s SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:%d;branch=z9hG4bK-notify-1\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: 10 NOTIFY\r\nEvent: refer\r\nSubscription-State: terminated;reason=noresource\r\nContent-Length: 0\r\n\r\n",
					addr.String(), pbxPort, dialogTo, from, callID)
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
		t.Fatalf("response to NOTIFY went to the remote address (%q), want the Via sent-by", line)
	case <-ctx.Done():
		t.Fatal("PBX never got the response to its NOTIFY")
	}
}

func TestUACResponseAddr(t *testing.T) {
	t.Parallel()

	remote := &net.UDPAddr{IP: net.ParseIP("127.0.0.2"), Port: 5060}
	tests := []struct {
		name    string
		payload string
		want    string
	}{
		{"request goes to remote", "BYE sip:x SIP/2.0\r\nVia: SIP/2.0/UDP 10.0.0.1:5070;branch=a\r\n\r\n", "127.0.0.2:5060"},
		{"response via remote stays", "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP 127.0.0.2:5060;branch=a\r\n\r\n", "127.0.0.2:5060"},
		{"response to other peer", "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP 127.0.0.1:5060;branch=a\r\n\r\n", "127.0.0.1:5060"},
		{"same IP other port", "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP 127.0.0.2:5070;branch=a\r\n\r\n", "127.0.0.2:5070"},
		{"IPv6 sent-by", "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP [::1]:5070;branch=a\r\n\r\n", "[::1]:5070"},
		{"unresolvable host falls back", "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP no-such-host.invalid:5070;branch=a\r\n\r\n", "127.0.0.2:5060"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := uacResponseAddr([]byte(tt.payload), remote)
			if got.String() != tt.want {
				t.Fatalf("uacResponseAddr() = %s, want %s", got, tt.want)
			}
		})
	}
}
