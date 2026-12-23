package service

import (
	"context"
	"errors"
	"strings"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

var ErrIndexNotFound = errors.New("index symbol not found")

// ListIndices returns the public core-index overview from the datasource
// schema (direct read path; no upstream call).
func (s *DatasourceService) ListIndices(ctx context.Context) (model.IndexList, error) {
	if s == nil || s.runs == nil {
		return model.IndexList{}, ErrDatasourceUnavailable
	}
	return s.runs.ListIndices(ctx)
}

// IndexBars validates the symbol/period and returns daily or minute bars.
func (s *DatasourceService) IndexBars(ctx context.Context, symbol, period, from, to string, limit int) ([]model.IndexBar, error) {
	if s == nil || s.runs == nil {
		return nil, ErrDatasourceUnavailable
	}
	symbol = strings.TrimSpace(symbol)
	if symbol == "" {
		return nil, ErrInvalidDate
	}
	if period != "daily" && period != "minute" {
		return nil, ErrInvalidDate
	}
	if limit <= 0 {
		limit = 500
	}
	if limit > 2000 {
		limit = 2000
	}
	exists, err := s.runs.IndexSymbolExists(ctx, symbol)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrIndexNotFound
	}
	if period == "minute" {
		return s.runs.IndexMinuteBars(ctx, symbol, from, to, limit)
	}
	return s.runs.IndexDailyBars(ctx, symbol, from, to, limit)
}

var _ = repository.ErrIndexNotFound
