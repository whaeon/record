package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

var (
	// ErrInvalidVersion covers invalid app/platform/version/filter values.
	ErrInvalidVersion = errors.New("invalid version parameters")
	// ErrVersionExists is returned when app/platform/version already exists.
	ErrVersionExists = errors.New("version already exists")
)

// VersionService manages platform-level Web/mini-program client releases and
// answers public update checks. It never touches strategy revisions or parser
// grammars.
type VersionService struct {
	repo *repository.AppVersionRepository
}

func NewVersionService(database *sql.DB) *VersionService {
	return &VersionService{repo: repository.NewAppVersionRepository(database)}
}

type CreateVersionInput struct {
	App                 string
	Platform            string
	Version             string
	Build               int
	MinSupportedVersion string
	APICompatVersion    int
	ForceUpdate         bool
	ReleaseNotes        string
}

type UpdateVersionInput struct {
	Build               *int
	MinSupportedVersion *string
	APICompatVersion    *int
	ForceUpdate         *bool
	ReleaseNotes        *string
}

type semver struct {
	major int
	minor int
	patch int
}

var semverPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func parseSemver(raw string) (semver, error) {
	raw = strings.TrimSpace(raw)
	m := semverPattern.FindStringSubmatch(raw)
	if m == nil {
		return semver{}, fmt.Errorf("%w: version must be semantic X.Y.Z", ErrInvalidVersion)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch, _ := strconv.Atoi(m[3])
	return semver{major: major, minor: minor, patch: patch}, nil
}

func compareSemver(a, b semver) int {
	if a.major != b.major {
		if a.major < b.major {
			return -1
		}
		return 1
	}
	if a.minor != b.minor {
		if a.minor < b.minor {
			return -1
		}
		return 1
	}
	if a.patch != b.patch {
		if a.patch < b.patch {
			return -1
		}
		return 1
	}
	return 0
}

func validVersionApp(app string) bool {
	return app == model.AppWeb || app == model.AppMiniprogram
}

func validVersionPlatform(platform string) bool {
	return platform == model.PlatformWeb || platform == model.PlatformWechat
}

func validateVersionPair(app, platform string) error {
	if !validVersionApp(app) {
		return fmt.Errorf("%w: app must be web or miniprogram", ErrInvalidVersion)
	}
	if !validVersionPlatform(platform) {
		return fmt.Errorf("%w: platform must be web or wechat", ErrInvalidVersion)
	}
	return nil
}

func normalizeVersionInput(app, platform, version string) (string, string, string, error) {
	app = strings.TrimSpace(app)
	platform = strings.TrimSpace(platform)
	version = strings.TrimSpace(version)
	if err := validateVersionPair(app, platform); err != nil {
		return "", "", "", err
	}
	if _, err := parseSemver(version); err != nil {
		return "", "", "", err
	}
	return app, platform, version, nil
}

func validateMinSupported(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", nil
	}
	if _, err := parseSemver(clean); err != nil {
		return "", fmt.Errorf("%w: min_supported_version must be semantic X.Y.Z", ErrInvalidVersion)
	}
	return clean, nil
}

func (s *VersionService) List(ctx context.Context, app, platform, status string) ([]model.AppVersion, error) {
	app = strings.TrimSpace(app)
	platform = strings.TrimSpace(platform)
	status = strings.TrimSpace(status)
	if app != "" && !validVersionApp(app) {
		return nil, fmt.Errorf("%w: app must be web or miniprogram", ErrInvalidVersion)
	}
	if platform != "" && !validVersionPlatform(platform) {
		return nil, fmt.Errorf("%w: platform must be web or wechat", ErrInvalidVersion)
	}
	if status != "" && status != model.VersionStatusDraft &&
		status != model.VersionStatusActive && status != model.VersionStatusArchived {
		return nil, fmt.Errorf("%w: status must be draft, active or archived", ErrInvalidVersion)
	}
	return s.repo.List(ctx, app, platform, status)
}

func (s *VersionService) CreateDraft(ctx context.Context, actorID int64, in CreateVersionInput) (*model.AppVersion, error) {
	app, platform, version, err := normalizeVersionInput(in.App, in.Platform, in.Version)
	if err != nil {
		return nil, err
	}
	minSupported, err := validateMinSupported(in.MinSupportedVersion)
	if err != nil {
		return nil, err
	}
	if in.Build < 0 {
		return nil, fmt.Errorf("%w: build must be >= 0", ErrInvalidVersion)
	}
	if in.APICompatVersion < 0 {
		return nil, fmt.Errorf("%w: api_compat_version must be >= 0", ErrInvalidVersion)
	}
	if actorID < 0 {
		actorID = 0
	}
	v := &model.AppVersion{
		App:                 app,
		Platform:            platform,
		Version:             version,
		Build:               in.Build,
		MinSupportedVersion: minSupported,
		APICompatVersion:    in.APICompatVersion,
		Status:              model.VersionStatusDraft,
		ForceUpdate:         in.ForceUpdate,
		ReleaseNotes:        strings.TrimSpace(in.ReleaseNotes),
		PublishedAt:         "",
		CreatedAt:           nowISO(),
		CreatedBy:           actorID,
	}
	if err := s.repo.Create(ctx, v); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrVersionExists
		}
		return nil, err
	}
	return v, nil
}

func (s *VersionService) Update(ctx context.Context, id int64, in UpdateVersionInput) (*model.AppVersion, error) {
	if id <= 0 {
		return nil, ErrInvalidVersion
	}
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, ErrNotFound
	}
	if in.Build != nil {
		if *in.Build < 0 {
			return nil, fmt.Errorf("%w: build must be >= 0", ErrInvalidVersion)
		}
		current.Build = *in.Build
	}
	if in.MinSupportedVersion != nil {
		clean, verr := validateMinSupported(*in.MinSupportedVersion)
		if verr != nil {
			return nil, verr
		}
		current.MinSupportedVersion = clean
	}
	if in.APICompatVersion != nil {
		if *in.APICompatVersion < 0 {
			return nil, fmt.Errorf("%w: api_compat_version must be >= 0", ErrInvalidVersion)
		}
		current.APICompatVersion = *in.APICompatVersion
	}
	if in.ForceUpdate != nil {
		current.ForceUpdate = *in.ForceUpdate
	}
	if in.ReleaseNotes != nil {
		current.ReleaseNotes = strings.TrimSpace(*in.ReleaseNotes)
	}
	updated, err := s.repo.Update(ctx, current)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, ErrNotFound
	}
	return updated, nil
}

func (s *VersionService) Publish(ctx context.Context, id int64) (*model.AppVersion, error) {
	if id <= 0 {
		return nil, ErrInvalidVersion
	}
	v, err := s.repo.Publish(ctx, id, nowISO())
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, ErrNotFound
	}
	return v, nil
}

func (s *VersionService) Archive(ctx context.Context, id int64) (*model.AppVersion, error) {
	if id <= 0 {
		return nil, ErrInvalidVersion
	}
	v, err := s.repo.Archive(ctx, id)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, ErrNotFound
	}
	return v, nil
}

// Check resolves the single active release for app/platform and compares it
// with the client's reported current_version. Drafts are never considered.
func (s *VersionService) Check(ctx context.Context, app, platform, currentRaw string) (model.VersionCheckResult, error) {
	app, platform, currentRaw, err := normalizeVersionInput(app, platform, currentRaw)
	if err != nil {
		return model.VersionCheckResult{}, err
	}
	current, err := parseSemver(currentRaw)
	if err != nil {
		return model.VersionCheckResult{}, err
	}
	active, err := s.repo.Active(ctx, app, platform)
	if err != nil {
		return model.VersionCheckResult{}, err
	}
	out := model.VersionCheckResult{
		App:            app,
		Platform:       platform,
		CurrentVersion: currentRaw,
		Compatible:     true,
	}
	if active == nil {
		return out, nil
	}
	latest, err := parseSemver(active.Version)
	if err != nil {
		return model.VersionCheckResult{}, err
	}
	minSupported := semver{}
	hasMin := strings.TrimSpace(active.MinSupportedVersion) != ""
	if hasMin {
		minSupported, err = parseSemver(active.MinSupportedVersion)
		if err != nil {
			return model.VersionCheckResult{}, err
		}
	}
	out.HasActive = true
	out.LatestVersion = active.Version
	out.Build = active.Build
	out.MinSupportedVersion = active.MinSupportedVersion
	out.APICompatVersion = active.APICompatVersion
	out.ForceUpdate = active.ForceUpdate
	out.ReleaseNotes = active.ReleaseNotes
	out.PublishedAt = active.PublishedAt
	out.UpdateAvailable = compareSemver(current, latest) < 0
	out.Compatible = !hasMin || compareSemver(current, minSupported) >= 0
	out.UpdateRequired = !out.Compatible || (out.ForceUpdate && out.UpdateAvailable)
	return out, nil
}
