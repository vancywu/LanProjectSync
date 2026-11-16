package engine

// ACLProject identifies one configured project for the one-time permission
// repair tool.
type ACLProject struct {
	ID       string
	Name     string
	Root     string
	Excludes []string
}

// ACLCandidate is one file or directory whose owner or access rules were left
// behind by an older build that ran the whole app elevated.
type ACLCandidate struct {
	Project        string `json:"project"`
	Name           string `json:"name"`
	Path           string `json:"path"`
	Kind           string `json:"kind"`
	Owner          string `json:"owner"`
	OwnerUnhealthy bool   `json:"owner_unhealthy"`
	AccessDenied   bool   `json:"access_denied"`
	Reason         string `json:"reason"`
}

type ACLScanResult struct {
	Projects   int            `json:"projects"`
	Scanned    int            `json:"scanned"`
	Candidates []ACLCandidate `json:"candidates"`
	Errors     []string       `json:"errors,omitempty"`
}

type ACLRepairResult struct {
	Repaired  int      `json:"repaired"`
	Failed    int      `json:"failed"`
	Cancelled int      `json:"cancelled,omitempty"`
	Errors    []string `json:"errors,omitempty"`
}
