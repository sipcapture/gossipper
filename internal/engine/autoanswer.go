package engine

import (
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/sipcapture/gossipper/internal/eventlog"
	"github.com/sipcapture/gossipper/internal/sip"
)

// autoAnswerMethods are the out-of-dialog requests SIPp's -aa answers with 200 OK.
var autoAnswerMethods = map[string]struct{}{
	"OPTIONS": {}, "INFO": {}, "NOTIFY": {}, "UPDATE": {}, "PING": {},
}

// autoAnswerResponse returns the 200 OK for msg when -aa is on and msg is one of
// the auto-answered requests; nil otherwise. It is meant for requests that no
// call or scenario claims (unknown Call-ID); in-call requests stay with the
// scenario.
func (e *Engine) autoAnswerResponse(msg *sip.Message) []byte {
	if !e.cfg.AutoAnswer || msg == nil || msg.StatusCode != 0 {
		return nil
	}
	if _, ok := autoAnswerMethods[strings.ToUpper(msg.Method)]; !ok {
		return nil
	}
	e.logAutoAnswer(msg)
	return sip.BuildResponseTag(*msg, 200, "OK", fmt.Sprintf("gossip-aa-%x", callIDCounter.Add(1)))
}

func (e *Engine) logAutoAnswer(msg *sip.Message) {
	if e.log == nil {
		return
	}
	callID, _ := sip.Header(msg.Headers, "Call-ID")
	e.log.Emit(eventlog.Event{
		Time:  time.Now(),
		Level: eventlog.LevelInfo,
		Kind:  eventlog.KindSIPAutoAnswer,
		Msg:   "auto-answered " + msg.Method + " with 200 OK",
		Attrs: map[string]any{"call_id": callID, "method": msg.Method},
	})
}

// autoAnswerUDP answers msg on shared when applicable and reports whether it did.
// The response goes to the top Via (RFC 3261 §18.2.2), falling back to src.
func (e *Engine) autoAnswerUDP(shared interface {
	Send([]byte, *net.UDPAddr) error
}, msg *sip.Message, src *net.UDPAddr) bool {
	resp := e.autoAnswerResponse(msg)
	if resp == nil || src == nil {
		return false
	}
	dst := src
	if via := resolveResponseAddr(*msg, src); via != nil {
		dst = via
	}
	_ = shared.Send(resp, dst)
	return true
}

// autoAnswerStream answers msg through write (TCP) when applicable.
func (e *Engine) autoAnswerStream(write func([]byte) error, msg *sip.Message) bool {
	resp := e.autoAnswerResponse(msg)
	if resp == nil {
		return false
	}
	_ = write(resp)
	return true
}

// firstRecvMatches reports whether msg matches the scenario's first recv, so a
// scenario that itself expects (say) OPTIONS keeps priority over auto-answer.
func (e *Engine) firstRecvMatches(msg *sip.Message) bool {
	firstCmd, ok := e.snapshotLiveFirstRecvCommand()
	if !ok {
		return false
	}
	if firstCmd.RegexpMatch && firstCmd.RecvReqRegex != nil {
		return firstCmd.RecvReqRegex.MatchString(msg.StartLine)
	}
	return sip.Match(*msg, firstCmd.RecvReq, firstCmd.RecvResp)
}
