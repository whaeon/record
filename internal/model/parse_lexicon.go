package model

// ParseUnknown is one strategy-text fragment the deterministic parser could not
// understand. It is recorded (not blocking) so the lexicon can grow.
type ParseUnknown struct {
	Normalized    string `json:"normalized"`
	Fragment      string `json:"fragment"`
	Count         int    `json:"count"`
	FirstSeen     string `json:"first_seen"`
	LastSeen      string `json:"last_seen"`
	SampleDetail  string `json:"sample_detail"`
	ParserVersion int    `json:"parser_version"`
	Status        string `json:"status"` // new / mapped / ignored
}

// ParseLexiconEntry is one user-maintained synonym or whole-clause mapping.
type ParseLexiconEntry struct {
	ID         int64  `json:"id"`
	Phrase     string `json:"phrase"`
	Normalized string `json:"normalized"`
	Kind       string `json:"kind"` // synonym / clause
	Mapping    string `json:"mapping"`
	Enabled    bool   `json:"enabled"`
	Source     string `json:"source"`
	CreatedAt  string `json:"created_at"`
}
