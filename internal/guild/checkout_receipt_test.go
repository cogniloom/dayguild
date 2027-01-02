package guild

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckoutReceiptClaimHeaders(t *testing.T) {
	var proofs []string
	for i := range 32 {
		proofs = append(proofs, fmt.Sprintf("%064x%064x%064x", i+1, i+101, i+201))
	}
	header := strings.Join(proofs, ",")
	const key = "X-Dayguild-Checkout-Proofs"
	for _, mode := range []string{"full", "duplicate", "oversized", "missing", "no isolation", "legacy worker"} {
		t.Run(mode, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/guild/worker/claim", nil)
			r.Header.Set("X-Dayguild-Installation", "a0ee98046cf042e6bdf6c855bbcaa1bc")
			r.Header.Set("X-Dayguild-Recovery", "ready")
			for _, name := range []string{"Parallelism", "Autonomy", "Workspaces", "Isolation", "Checkout-Correction"} {
				r.Header.Set("X-Dayguild-"+name, "1")
			}
			r.Header.Set(key, header)
			switch mode {
			case "duplicate":
				r.Header.Add(key, header)
			case "oversized":
				r.Header.Set(key, header+"a")
			case "missing":
				r.Header.Del(key)
			case "no isolation":
				r.Header.Del("X-Dayguild-Isolation")
			case "legacy worker":
				r.Header.Del("X-Dayguild-Checkout-Correction")
			}
			got := claimOptions(r, "byos")
			if (got.CheckoutProofs == header && got.CheckoutCorrection) != (mode == "full") {
				t.Fatal("wrong capability or header scope")
			}
			if mode != "full" && mode != "legacy worker" && got.CheckoutProofs != "" {
				t.Fatal("ambiguous or oversized proof was passed to the gateway")
			}
		})
	}
}
