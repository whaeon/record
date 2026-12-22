package model

const (
	AppWeb         = "web"
	AppMiniprogram = "miniprogram"

	PlatformWeb    = "web"
	PlatformWechat = "wechat"

	VersionStatusDraft    = "draft"
	VersionStatusActive   = "active"
	VersionStatusArchived = "archived"
)

// AppVersion is one platform-level client release row. It is independent from
// strategy revisions and parser grammar versions.
type AppVersion struct {
	ID                  int64  `json:"id"`
	App                 string `json:"app"`
	Platform            string `json:"platform"`
	Version             string `json:"version"`
	Build               int    `json:"build"`
	MinSupportedVersion string `json:"min_supported_version"`
	APICompatVersion    int    `json:"api_compat_version"`
	Status              string `json:"status"`
	ForceUpdate         bool   `json:"force_update"`
	ReleaseNotes        string `json:"release_notes"`
	PublishedAt         string `json:"published_at"`
	CreatedAt           string `json:"created_at"`
	CreatedBy           int64  `json:"created_by"`
}

// VersionCheckResult is returned to a client at startup. It is computed from
// the single active release for the app/platform pair, never from drafts.
type VersionCheckResult struct {
	App                 string `json:"app"`
	Platform            string `json:"platform"`
	CurrentVersion      string `json:"current_version"`
	HasActive           bool   `json:"has_active"`
	LatestVersion       string `json:"latest_version"`
	Build               int    `json:"build"`
	MinSupportedVersion string `json:"min_supported_version"`
	APICompatVersion    int    `json:"api_compat_version"`
	ForceUpdate         bool   `json:"force_update"`
	ReleaseNotes        string `json:"release_notes"`
	PublishedAt         string `json:"published_at"`
	Compatible          bool   `json:"compatible"`
	UpdateAvailable     bool   `json:"update_available"`
	UpdateRequired      bool   `json:"update_required"`
}
