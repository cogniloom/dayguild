package integrations

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const MaxIntakeBytes = 5 << 20

type IntakeAttachment struct {
	Name     string `json:"name"`
	MIMEType string `json:"mime_type"`
	Data     []byte `json:"data"`
}
type IntakeEnvelope struct {
	Kind        string             `json:"kind"`
	ExternalID  string             `json:"external_id"`
	Recipient   string             `json:"recipient"`
	Sender      string             `json:"sender"`
	Title       string             `json:"title"`
	Body        string             `json:"body"`
	Attachments []IntakeAttachment `json:"attachments,omitempty"`
}

func IntakeSignature(body []byte, timestamp, nonce string, key []byte) string {
	m := hmac.New(sha256.New, key)
	fmt.Fprintf(m, "%s.%s.", timestamp, nonce)
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

// VerifyIntake authenticates before parsing. The caller must atomically record the
// connection/nonce replay key and connection/external_id deduplication key.
func VerifyIntake(body []byte, timestamp, nonce, signature string, keys [][]byte, now time.Time) (IntakeEnvelope, error) {
	var out IntakeEnvelope
	if len(body) > MaxIntakeBytes || len(nonce) == 0 || len(nonce) > 256 {
		return out, errors.New("invalid intake size or nonce")
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || now.Sub(time.Unix(seconds, 0)) > 5*time.Minute || time.Unix(seconds, 0).Sub(now) > 5*time.Minute {
		return out, errors.New("stale intake timestamp")
	}
	sig, err := hex.DecodeString(signature)
	if err != nil {
		return out, errors.New("invalid intake signature")
	}
	valid := false
	for _, key := range keys {
		if len(key) < 32 {
			continue
		}
		expected, _ := hex.DecodeString(IntakeSignature(body, timestamp, nonce, key))
		valid = hmac.Equal(sig, expected) || valid
	}
	if !valid {
		return out, errors.New("invalid intake signature")
	}
	if err = json.Unmarshal(body, &out); err != nil {
		return out, errors.New("invalid intake JSON")
	}
	if (out.Kind != "email" && out.Kind != "webhook") || strings.TrimSpace(out.ExternalID) == "" || len(out.ExternalID) > 512 || len(out.Title) > 4096 || (out.Kind == "email" && (out.Recipient == "" || out.Sender == "")) {
		return IntakeEnvelope{}, errors.New("invalid intake envelope")
	}
	return out, nil
}
