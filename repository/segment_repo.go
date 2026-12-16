package repository

import (
	"context"
	"fmt"

	"github.com/harness/ff-proxy/v2/cache"

	"github.com/harness/ff-proxy/v2/domain"
)

// SegmentRepo is a repository that stores Segments
type SegmentRepo struct {
	cache cache.Cache
}

// NewSegmentRepo creates a SegmentRepo. It can optionally preload the repo with data
// from the passed config
func NewSegmentRepo(c cache.Cache) SegmentRepo {
	return SegmentRepo{cache: c}
}

// Get gets all of the Segments for a given key
func (s SegmentRepo) Get(ctx context.Context, envID string) ([]domain.Segment, error) {
	var segments []domain.Segment
	key := domain.NewSegmentsKey(envID)

	err := s.cache.Get(ctx, string(key), &segments)
	if err != nil {
		return []domain.Segment{}, err
	}

	return segments, nil
}

// GetByIdentifier gets a Segment for a given key and identifer
func (s SegmentRepo) GetByIdentifier(ctx context.Context, envID string, identifier string) (domain.Segment, error) {
	segment := domain.Segment{}
	key := domain.NewSegmentKey(envID, identifier)

	if err := s.cache.Get(ctx, string(key), &segment); err != nil {
		return domain.Segment{}, err
	}
	return segment, nil
}

// Add stores SegmentConfig in the cache
func (s SegmentRepo) Add(ctx context.Context, config ...domain.SegmentConfig) error {
	errs := []error{}
	for _, cfg := range config {
		normalizeSegmentRules(cfg.Segments)
		errs = append(errs, s.writeSegmentPatch(ctx, cfg, cfg.Segments)...)
	}
	if len(errs) > 0 {
		return fmt.Errorf("failed to add segmentConfig(s) to cache: %v", errs)
	}
	return nil
}

// ApplySegmentPatch writes a collection and only the supplied changed segments.
func (s SegmentRepo) ApplySegmentPatch(ctx context.Context, config domain.SegmentConfig, changed ...domain.Segment) error {
	normalizeSegmentRules(config.Segments)
	normalizeSegmentRules(changed)
	if errs := s.writeSegmentPatch(ctx, config, changed); len(errs) > 0 {
		return fmt.Errorf("failed to add segmentConfig(s) to cache: %v", errs)
	}
	return nil
}

func normalizeSegmentRules(segments []domain.Segment) {
	for i, seg := range segments {
		if (seg.ServingRules != nil && len(*seg.ServingRules) > 0) && (seg.Rules == nil || len(*seg.Rules) == 0) {
			rules := domain.ConvertServingRulesToRules(*seg.ServingRules)
			segments[i].Rules = &rules
		}
	}
}

func (s SegmentRepo) writeSegmentPatch(ctx context.Context, config domain.SegmentConfig, changed []domain.Segment) []error {
	errs := []error{}
	k := domain.NewSegmentsKey(config.EnvironmentID)
	if err := s.cache.Set(ctx, string(k), config.Segments); err != nil {
		errs = append(errs, addError{key: string(k), identifier: "segments", err: err})
	}
	for _, seg := range changed {
		key := domain.NewSegmentKey(config.EnvironmentID, seg.Identifier)
		if err := s.cache.Set(ctx, string(key), seg); err != nil {
			errs = append(errs, addError{key: string(key), identifier: seg.Identifier, err: err})
		}
	}
	return errs
}

// ApplySegmentDelete writes a collection and deletes only the removed segment.
func (s SegmentRepo) ApplySegmentDelete(ctx context.Context, config domain.SegmentConfig, identifier string) error {
	errs := []error{}
	normalizeSegmentRules(config.Segments)
	k := domain.NewSegmentsKey(config.EnvironmentID)
	if err := s.cache.Set(ctx, string(k), config.Segments); err != nil {
		errs = append(errs, addError{key: string(k), identifier: "segments", err: err})
	}
	key := domain.NewSegmentKey(config.EnvironmentID, identifier)
	if err := s.cache.Delete(ctx, string(key)); err != nil {
		errs = append(errs, addError{key: string(key), identifier: identifier, err: err})
	}
	if len(errs) > 0 {
		return fmt.Errorf("failed to delete segmentConfig from cache: %v", errs)
	}
	return nil
}

// GetSegmentsForEnvironment gets all the segments associated with environment id
func (s SegmentRepo) GetSegmentsForEnvironment(ctx context.Context, envID string) ([]domain.Segment, bool) {
	var segments []domain.Segment
	key := domain.NewSegmentsKey(envID)
	if err := s.cache.Get(ctx, string(key), &segments); err != nil {
		return segments, false
	}
	return segments, true
}

// RemoveAllSegmentsForEnvironment removes all segments entries for given environment id
func (s SegmentRepo) RemoveAllSegmentsForEnvironment(ctx context.Context, id string) error {
	//get all the segments for given key
	segments, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	// remove segmentConfig entry
	sKey := domain.NewSegmentsKey(id)
	if err := s.cache.Delete(ctx, string(sKey)); err != nil {
		return err
	}
	// remove all individual segment entries for environment
	for _, segment := range segments {

		key := domain.NewSegmentKey(id, segment.Identifier)
		if err := s.cache.Delete(ctx, string(key)); err != nil {
			return err
		}
	}
	return nil
}

// Remove removes the Segment entry from the cache
func (s SegmentRepo) Remove(ctx context.Context, identifier string) error {
	return s.cache.Delete(ctx, identifier)
}
