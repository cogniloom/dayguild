package codex

// ResultManifest is the shared metadata contract. File contents, local paths,
// upload URLs and storage credentials never travel in a worker event.
type ResultManifest struct {
	Title    string         `json:"title"`
	Summary  string         `json:"summary,omitempty"`
	Snapshot string         `json:"snapshot,omitempty"`
	Engine   string         `json:"engine,omitempty"`
	Platform string         `json:"platform,omitempty"`
	Tests    string         `json:"tests,omitempty"`
	Files    []ResultFile   `json:"files"`
	Changes  []ResultChange `json:"changes,omitempty"`
}

type ResultFile struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	Label    string `json:"label,omitempty"`
	Verified bool   `json:"verified,omitempty"`
}

type ResultChange struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Summary string `json:"summary,omitempty"`
}
