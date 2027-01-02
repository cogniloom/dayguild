package codex

import "slices"

// Only a fresh, read-only review can request a structured verdict. An omitted
// target list preserves ordinary chat and the protocol with older gateways.
func (j Job) validReviewTargets() bool {
	if j.ReviewTargets == nil {
		return true
	}
	if len(j.ReviewTargets) == 0 || len(j.ReviewTargets) > 12 || j.Kind != "chat" || !j.ReviewOnly || j.Interactive ||
		j.ThreadID != "" || j.Operation != nil || j.HumanApproval || j.ExecutionAllowed || j.PublishResults ||
		j.CheckoutCorrection || j.CheckoutDigest != "" || j.WorkspaceSourceID != "" || j.Isolated || len(j.ReceiptChecks) != 0 {
		return false
	}
	seen := map[string]bool{}
	for _, t := range j.ReviewTargets {
		if !evidenceKey.MatchString(t.Key) || t.Version < 1 || seen[t.Key] {
			return false
		}
		seen[t.Key] = true
	}
	return true
}

// Only the gateway can bind each response to a current assignment. Restrict
// model output to the supplied identities without rewriting the reply.
func reviewSchema(targets []ReviewTarget) object {
	var keys []string
	var versions []int64
	for _, t := range targets {
		keys = append(keys, t.Key)
		if !slices.Contains(versions, t.Version) {
			versions = append(versions, t.Version)
		}
	}
	row := object{
		"type": "object", "additionalProperties": false,
		"required": []string{"key", "version", "state", "text", "action", "reference", "allCriteria"},
		"properties": object{
			"key":         object{"type": "string", "enum": keys},
			"version":     object{"type": "integer", "enum": versions},
			"state":       object{"type": "string", "enum": []string{"waiting", "verified"}},
			"text":        object{"type": "string"},
			"action":      object{"type": "string"},
			"reference":   object{"type": "string"},
			"allCriteria": object{"type": "boolean"},
		},
	}
	return object{
		"type": "object", "additionalProperties": false, "required": []string{"results"},
		"properties": object{"results": object{"type": "array", "minItems": len(targets), "maxItems": len(targets), "items": row}},
	}
}
