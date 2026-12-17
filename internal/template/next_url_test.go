package template

import "testing"

func TestNextURLSurvivesResponseWithoutContact(t *testing.T) {
	t.Parallel()

	ctx := Context{}
	ok200 := map[string][]string{"Contact": {"Contact: <sip:bob@10.0.0.2:5060>"}}
	glare491 := map[string][]string{"CSeq": {"CSeq: 2 INVITE"}}

	ctx.LastHeaders = ok200
	ctx.UpdateNextURL(ok200, false)
	ctx.LastHeaders = glare491
	ctx.UpdateNextURL(glare491, false)

	if got := ctx.Render("BYE [next_url] SIP/2.0"); got != "BYE sip:bob@10.0.0.2:5060 SIP/2.0" {
		t.Fatalf("after 491 got %q", got)
	}
}

func TestNextURLPinnedByRRS(t *testing.T) {
	t.Parallel()

	ctx := Context{}
	ctx.UpdateNextURL(map[string][]string{"Contact": {"Contact: <sip:first@10.0.0.2>"}}, true)
	ctx.UpdateNextURL(map[string][]string{"Contact": {"Contact: <sip:later@10.0.0.3>"}}, false)
	if ctx.NextURL != "sip:first@10.0.0.2" {
		t.Fatalf("rrs target overwritten: %q", ctx.NextURL)
	}
	ctx.UpdateNextURL(map[string][]string{"Contact": {"Contact: <sip:refresh@10.0.0.4>"}}, true)
	if ctx.NextURL != "sip:refresh@10.0.0.4" {
		t.Fatalf("rrs target not refreshed: %q", ctx.NextURL)
	}
}

func TestNextURLFallsBackToLastHeaders(t *testing.T) {
	t.Parallel()

	ctx := Context{LastHeaders: map[string][]string{"Contact": {"Contact: <sip:x@h>"}}}
	if got := ctx.Render("[next_url]"); got != "sip:x@h" {
		t.Fatalf("got %q", got)
	}
}
