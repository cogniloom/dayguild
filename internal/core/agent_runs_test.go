package core

import "testing"

func TestRunDigestBindsInput(t *testing.T) {
	if runDigest("a") == runDigest("b") {
		t.Fatal("distinct input must have distinct digests")
	}
}
func TestRunPayloadRoundTrip(t *testing.T) {
	d := runData{State: "cancelled", Generation: 3, CostMicros: -1}
	i := &SharedItem{Payload: mustRunJSON(d)}
	got := runPayload(i)
	if got.State != d.State || got.Generation != 3 || got.CostMicros != -1 {
		t.Fatal(got)
	}
}
