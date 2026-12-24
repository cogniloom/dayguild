package githubapp

import (
	"context"
	"fmt"
	"github.com/cogniloom/dayguild/internal/core"
)

// ArtifactURL exchanges a locally authorized request for GitHub's short-lived,
// signed ZIP URL. Installation tokens are never returned or sent to a blob host.
// The archive is downloaded by the browser, never extracted/executed by Strata.
func (s *Service) ArtifactURL(ctx context.Context, p core.Principal, repo int64, id string) (string, error) {
	if !positiveID(id) {
		return "", core.Bad("Invalid artifact ID.")
	}
	r, e := s.authorizeRead(p, repo, "runs")
	if e != nil {
		return "", e
	}
	token, e := s.client.token(ctx, r, map[string]string{"metadata": "read", "actions": "read"})
	if e != nil {
		return "", upstreamProblem(e)
	}
	_, h, e := s.client.do(ctx, "GET", "https://api.github.com", fmt.Sprintf("%s/actions/artifacts/%s/zip", repoPath(r), id), token, nil, nil)
	api, ok := e.(*APIError)
	if !ok || api.Status != 302 {
		return "", upstreamProblem(e)
	}
	target := h.Get("Location")
	if !safeLogURL(target) {
		return "", core.Bad("Artifact destination is not an approved GitHub storage host.")
	}
	if _, e = s.authorizeRead(p, r.ID, "runs"); e != nil {
		return "", e
	}
	return target, nil
}
