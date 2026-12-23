package engine

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sipcapture/gossipper/internal/scenario"
	"github.com/sipcapture/gossipper/internal/sip"
)

const aaServerScenario = `<?xml version="1.0" encoding="UTF-8"?>
<scenario name="aa-uas">
  <recv request="INVITE"/>
  <send>
    <![CDATA[
SIP/2.0 200 OK
[last_Via:]
[last_From:]
[last_To:];tag=aa[call_number]
[last_Call-ID:]
[last_CSeq:]
Content-Length: 0

]]>
  </send>
  <recv request="ACK"/>
</scenario>`

func aaRequest(method, callID string) string {
	return fmt.Sprintf("%s sip:probe@127.0.0.1 SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:9;branch=z9hG4bK-aa-%s\r\nFrom: <sip:a@127.0.0.1>;tag=f1\r\nTo: <sip:probe@127.0.0.1>\r\nCall-ID: %s\r\nCSeq: 1 %s\r\nContent-Length: 0\r\n\r\n", method, callID, callID, method)
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func startAAServer(t *testing.T, transport string, aa bool, port int, tlsFiles ...string) {
	t.Helper()
	sc, err := scenario.ParseString(aaServerScenario)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Scenario: sc, Transport: transport, LocalIP: "127.0.0.1", LocalPort: port,
		RemoteHost: "127.0.0.1", RemotePort: 5060, Service: "echo", Rate: 100,
		TotalCalls: 1, MaxConcurrent: 1, DefaultPause: 10 * time.Millisecond,
		DefaultRecvTO: defaultEngineTestRecvTO, AutoAnswer: aa,
	}
	if len(tlsFiles) == 2 {
		cfg.TLSCertFile, cfg.TLSKeyFile = tlsFiles[0], tlsFiles[1]
	}
	app := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = app.Run(ctx) }()
	time.Sleep(150 * time.Millisecond)
}

func udpExchange(t *testing.T, port int, req string, wait time.Duration) string {
	t.Helper()
	c, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// The response goes to the top Via (127.0.0.1:9 here), so use a Via that
	// points back at this socket.
	local := c.LocalAddr().(*net.UDPAddr)
	req = strings.Replace(req, "127.0.0.1:9;", fmt.Sprintf("127.0.0.1:%d;", local.Port), 1)
	_, _ = c.Write([]byte(req))
	_ = c.SetReadDeadline(time.Now().Add(wait))
	buf := make([]byte, 4096)
	n, err := c.Read(buf)
	if err != nil {
		return ""
	}
	return string(buf[:n])
}

func TestAutoAnswerUDPServer(t *testing.T) {
	for _, method := range []string{"OPTIONS", "INFO", "NOTIFY", "UPDATE", "PING"} {
		t.Run(method, func(t *testing.T) {
			port := freeUDPPort(t)
			startAAServer(t, "u1", true, port)
			resp := udpExchange(t, port, aaRequest(method, "aa-"+method), 2*time.Second)
			if !strings.HasPrefix(resp, "SIP/2.0 200 OK") {
				t.Fatalf("response = %q, want 200 OK", resp)
			}
			if !strings.Contains(resp, "Call-ID: aa-"+method) || !strings.Contains(resp, "CSeq: 1 "+method) {
				t.Fatalf("response lacks Call-ID/CSeq: %q", resp)
			}
			if !strings.Contains(resp, ";tag=") || !strings.Contains(resp, "To: <sip:probe@127.0.0.1>;tag=") {
				t.Fatalf("response lacks To tag: %q", resp)
			}
		})
	}
}

func TestAutoAnswerUDPServerOffByDefault(t *testing.T) {
	port := freeUDPPort(t)
	startAAServer(t, "u1", false, port)
	if resp := udpExchange(t, port, aaRequest("OPTIONS", "aa-off"), 500*time.Millisecond); resp != "" {
		t.Fatalf("got %q without -aa, want no answer", resp)
	}
}

func TestAutoAnswerUDPServerIgnoresOtherMethods(t *testing.T) {
	port := freeUDPPort(t)
	startAAServer(t, "u1", true, port)
	if resp := udpExchange(t, port, aaRequest("REGISTER", "aa-reg"), 500*time.Millisecond); resp != "" {
		t.Fatalf("got %q for REGISTER, want no answer", resp)
	}
}

func TestAutoAnswerScenarioWinsWhenItExpectsTheRequest(t *testing.T) {
	sc, err := scenario.ParseString(`<?xml version="1.0"?>
<scenario name="aa-expects-options">
  <recv request="OPTIONS"/>
  <send>
    <![CDATA[
SIP/2.0 204 No Content
[last_Via:]
[last_From:]
[last_To:];tag=scn[call_number]
[last_Call-ID:]
[last_CSeq:]
Content-Length: 0

]]>
  </send>
</scenario>`)
	if err != nil {
		t.Fatal(err)
	}
	port := freeUDPPort(t)
	app := New(Config{
		Scenario: sc, Transport: "u1", LocalIP: "127.0.0.1", LocalPort: port,
		RemoteHost: "127.0.0.1", RemotePort: 5060, Service: "echo", Rate: 100,
		TotalCalls: 1, MaxConcurrent: 1, DefaultPause: 10 * time.Millisecond,
		DefaultRecvTO: defaultEngineTestRecvTO, AutoAnswer: true,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = app.Run(ctx) }()
	time.Sleep(150 * time.Millisecond)
	resp := udpExchange(t, port, aaRequest("OPTIONS", "aa-scn"), 2*time.Second)
	if !strings.HasPrefix(resp, "SIP/2.0 204") {
		t.Fatalf("response = %q, want the scenario's 204", resp)
	}
}

func TestAutoAnswerTCPServer(t *testing.T) {
	port := freeUDPPort(t) // a free port number works for TCP too
	startAAServer(t, "t1", true, port)
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	req := strings.Replace(aaRequest("OPTIONS", "aa-tcp"), "SIP/2.0/UDP", "SIP/2.0/TCP", 1)
	_, _ = conn.Write([]byte(req))
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "SIP/2.0 200 OK") {
		t.Fatalf("first line = %q, err = %v, want 200 OK", line, err)
	}
}

func TestAutoAnswerUDPClientOutOfDialog(t *testing.T) {
	peer, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	sc, err := scenario.ParseString(`<?xml version="1.0"?>
<scenario name="aa-uac">
  <send retrans="500">
    <![CDATA[
OPTIONS sip:[service]@[remote_ip]:[remote_port] SIP/2.0
Via: SIP/2.0/[transport] [local_ip]:[local_port];branch=[branch]
From: <sip:a@[local_ip]>;tag=[pid]SIPpTag00[call_number]
To: <sip:[service]@[remote_ip]>
Call-ID: [call_id]
CSeq: 1 OPTIONS
Content-Length: 0

]]>
  </send>
  <pause milliseconds="1500"/>
</scenario>`)
	if err != nil {
		t.Fatal(err)
	}
	port := freeUDPPort(t)
	app := New(Config{
		Scenario: sc, Transport: "u1", LocalIP: "127.0.0.1", LocalPort: port,
		RemoteHost: "127.0.0.1", RemotePort: peer.LocalAddr().(*net.UDPAddr).Port,
		Service: "echo", Rate: 100, TotalCalls: 1, MaxConcurrent: 1,
		DefaultPause: 10 * time.Millisecond, DefaultRecvTO: defaultEngineTestRecvTO, AutoAnswer: true,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() { _ = app.Run(ctx) }()

	// Wait for the call's own OPTIONS to prove the client socket is up.
	buf := make([]byte, 4096)
	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := peer.ReadFromUDP(buf); err != nil {
		t.Fatalf("scenario OPTIONS not seen: %v", err)
	}
	// An unrelated OPTIONS (new Call-ID) sent to the client's socket.
	probe := strings.Replace(aaRequest("OPTIONS", "aa-uac-probe"), "127.0.0.1:9;", fmt.Sprintf("127.0.0.1:%d;", peer.LocalAddr().(*net.UDPAddr).Port), 1)
	if _, err := peer.WriteToUDP([]byte(probe), &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: port}); err != nil {
		t.Fatal(err)
	}
	for {
		_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, _, err := peer.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("no auto-answer received: %v", err)
		}
		if strings.HasPrefix(string(buf[:n]), "SIP/2.0 200 OK") && strings.Contains(string(buf[:n]), "aa-uac-probe") {
			return
		}
	}
}

func TestBuildResponseTagKeepsExistingTag(t *testing.T) {
	var m sip.Message
	if err := sip.ParseInto(&m, []byte(aaRequest("OPTIONS", "x"))); err != nil {
		t.Fatal(err)
	}
	if got := string(sip.BuildResponseTag(m, 200, "OK", "T1")); !strings.Contains(got, "To: <sip:probe@127.0.0.1>;tag=T1\r\n") {
		t.Fatalf("missing tag: %q", got)
	}
	m.Headers["To"] = []string{"<sip:probe@127.0.0.1>;tag=orig"}
	if got := string(sip.BuildResponseTag(m, 200, "OK", "T1")); !strings.Contains(got, ";tag=orig\r\n") || strings.Contains(got, "T1") {
		t.Fatalf("existing tag changed: %q", got)
	}
}

func writeSelfSignedCert(t *testing.T) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile
}

func TestAutoAnswerTLSServer(t *testing.T) {
	certFile, keyFile := writeSelfSignedCert(t)
	port := freeUDPPort(t)
	startAAServer(t, "l1", true, port, certFile, keyFile)
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp", fmt.Sprintf("127.0.0.1:%d", port), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	req := strings.Replace(aaRequest("OPTIONS", "aa-tls"), "SIP/2.0/UDP", "SIP/2.0/TLS", 1)
	_, _ = conn.Write([]byte(req))
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "SIP/2.0 200 OK") {
		t.Fatalf("first line = %q, err = %v, want 200 OK", line, err)
	}
}
