package cache

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/harness/ff-proxy/v2/domain"
	"github.com/harness/ff-proxy/v2/log"
)

var (
	// ErrUnexpectedMessageDomain is the error returned when an SSE message has a message domain we aren't expecting
	ErrUnexpectedMessageDomain = errors.New("unexpected message domain")

	// ErrUnexpectedEventType is the error returned when an SSE message has an event type we aren't expecting
	ErrUnexpectedEventType = errors.New("unexpected event type")
)

// defaultFetchTimeout is the maximum time we wait for Harness SaaS to respond when fetching a single
// feature or segment in response to an SSE event
const defaultFetchTimeout = 30 * time.Second

type config interface {
	// FetchAndPopulate authenticates, fetches and populates the config.
	FetchAndPopulate(ctx context.Context, inventoryRepo domain.InventoryRepo, authRepo domain.AuthRepo, flagRepo domain.FlagRepo, segmentRepo domain.SegmentRepo) error

	// Populate populates the repos with the config
	Populate(ctx context.Context, authRepo domain.AuthRepo, flagRepo domain.FlagRepo, segmentRepo domain.SegmentRepo) error

	// Key returns proxyKey
	Key() string

	// Token returns the authToken that the Config uses to communicate with Harness SaaS
	Token() string

	// RefreshToken refreshes the auth token that the Config uses for fetching env config
	RefreshToken() (string, error)

	// ClusterIdentifier returns the identifier of the cluster that the Config authenticated against
	ClusterIdentifier() string

	// SetProxyConfig sets the proxyConfig member
	SetProxyConfig(proxyConfig []domain.ProxyConfig)
}

// Refresher is a type for handling SSE events from Harness Saas and making sure that data in the underlying
// repositories is updated when change events are received.
type Refresher struct {
	proxyKey          string
	authToken         string
	clusterIdentifier string
	log               log.Logger
	clientService     domain.ClientService
	config            config
	proxyConfig       []domain.ProxyConfig
	inventory         domain.InventoryRepo
	authRepo          domain.AuthRepo
	flagRepo          domain.FlagRepo
	segmentRepo       domain.SegmentRepo
	retryQueue        *RetryQueue
	onRetrySuccess    domain.MessageHandler
	fetchTimeout      time.Duration
	sseMetrics        *SSEPayloadMetrics
}

// WithRetrySuccessHandler sets the handler that a message is passed to once a queued retry for it has updated the cache.
// The message is forwarded as soon as it's enqueued, while the cache still holds the old data, so without this SDKs that
// re-fetch on that first event keep the stale value.
func WithRetrySuccessHandler(h domain.MessageHandler) func(*Refresher) {
	return func(r *Refresher) {
		r.onRetrySuccess = h
	}
}

// WithSSEPayloadMetrics enables Prometheus metrics for SSE arrival vs collection JSON size.
func WithSSEPayloadMetrics(m *SSEPayloadMetrics) func(*Refresher) {
	return func(r *Refresher) {
		r.sseMetrics = m
	}
}

// NewRefresher creates a Refresher
func NewRefresher(l log.Logger, config config, client domain.ClientService, inventory domain.InventoryRepo, authRepo domain.AuthRepo, flagRepo domain.FlagRepo, segmentRepo domain.SegmentRepo, retryQueue *RetryQueue, options ...func(*Refresher)) Refresher {
	l = l.With("component", "Refresher")
	r := Refresher{log: l, config: config, clientService: client, inventory: inventory, authRepo: authRepo, flagRepo: flagRepo, segmentRepo: segmentRepo, retryQueue: retryQueue, fetchTimeout: defaultFetchTimeout}
	for _, opt := range options {
		opt(&r)
	}
	return r
}

// HandleMessage makes Refresher implement the MessageHandler interface
func (s Refresher) HandleMessage(ctx context.Context, msg domain.SSEMessage) error {
	s.sseMetrics.observeArrival(msg.Domain, msg.Event, msg.RawSize)

	switch msg.Domain {
	case domain.MsgDomainFeature:
		return s.handleFeatureMessage(ctx, msg)
	case domain.MsgDomainSegment:
		return s.handleSegmentMessage(ctx, msg)
	case domain.MsgDomainProxy:
		return s.handleProxyMessage(ctx, msg)
	default:
		return fmt.Errorf("%w: %s", ErrUnexpectedMessageDomain, msg.Domain)
	}

}

func (s Refresher) handleFeatureMessage(ctx context.Context, msg domain.SSEMessage) error {
	switch msg.Event {
	case domain.EventDelete:
		if err := s.handleDeleteFeatureEvent(ctx, msg.Environment, msg.Identifier); err != nil {
			s.log.Error("failed to handle feature delete event", "err", err)
			return err
		}
	case domain.EventPatch, domain.EventCreate:
		if err := s.handleFetchFeatureEvent(ctx, msg); err != nil {
			return s.handleFeatureRefreshFailure(msg, err)
		}
	default:
		return fmt.Errorf("%w %q for FeatureMessage", ErrUnexpectedEventType, msg.Event)
	}
	return nil
}

// handleFeatureRefreshFailure decides what to do with a PATCH/CREATE feature event whose cache refresh failed. Retryable
// failures are put on the retry queue and treated as handled, anything else is returned to the caller.
func (s Refresher) handleFeatureRefreshFailure(msg domain.SSEMessage, err error) error {
	if s.retryQueue != nil && isRetryableError(err) {
		s.log.Warn("feature fetch failed with retryable error, enqueuing for retry", "environment", msg.Environment, "identifier", msg.Identifier, "err", err)
		s.retryQueue.Enqueue(domain.MsgDomainFeature, msg.Environment, msg.Identifier, func(ctx context.Context) error {
			if err := s.handleFetchFeatureEvent(ctx, msg); err != nil {
				return err
			}
			return s.retrySucceeded(ctx, msg)
		})
		return nil
	}
	s.log.Error("failed to handle feature update event", "err", err)
	return err
}

func (s Refresher) handleSegmentMessage(ctx context.Context, msg domain.SSEMessage) error {
	switch msg.Event {
	case domain.EventDelete:
		if err := s.handleDeleteSegmentEvent(ctx, msg.Environment, msg.Identifier); err != nil {
			s.log.Error("failed to handle segment delete event", "err", err)
			return err
		}
	case domain.EventPatch, domain.EventCreate:
		if err := s.handleFetchSegmentEvent(ctx, msg); err != nil {
			return s.handleSegmentRefreshFailure(msg, err)
		}
	default:
		return fmt.Errorf("%w %q for SegmentMessage", ErrUnexpectedEventType, msg.Event)
	}
	return nil
}

// handleSegmentRefreshFailure is the segment equivalent of handleFeatureRefreshFailure.
func (s Refresher) handleSegmentRefreshFailure(msg domain.SSEMessage, err error) error {
	if s.retryQueue != nil && isRetryableError(err) {
		s.log.Warn("segment fetch failed with retryable error, enqueuing for retry", "environment", msg.Environment, "identifier", msg.Identifier, "err", err)
		s.retryQueue.Enqueue(domain.MsgDomainSegment, msg.Environment, msg.Identifier, func(ctx context.Context) error {
			if err := s.handleFetchSegmentEvent(ctx, msg); err != nil {
				return err
			}
			return s.retrySucceeded(ctx, msg)
		})
		return nil
	}
	s.log.Error("failed to handle segment update event", "err", err)
	return err
}

func (s Refresher) retrySucceeded(ctx context.Context, msg domain.SSEMessage) error {
	if s.onRetrySuccess == nil {
		return nil
	}
	return s.onRetrySuccess.HandleMessage(ctx, msg)
}

// isRetryableError checks if an error is a transient failure worth retrying.
// It matches against clientservice.ErrBadRequest ("bad request"),
// clientservice.ErrNotFound ("ErrNotFound") and clientservice.ErrInternal
// ("ErrInternal"), which covers 5xx responses and transport errors.
// We check error messages instead of using errors.Is to avoid an import cycle
// (token_test -> cache -> client_service -> token).
func isRetryableError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "bad request") || strings.Contains(msg, "ErrNotFound") || strings.Contains(msg, "ErrInternal")
}

//nolint:cyclop
func (s Refresher) handleProxyMessage(ctx context.Context, msg domain.SSEMessage) error {
	switch msg.Event {
	case domain.EventProxyKeyDeleted:
		if err := s.handleDeleteProxyKeyEvent(ctx); err != nil {
			s.log.Error("failed to handle deleteKeyEvent", "err", err)
			return err
		}
	case domain.EventEnvironmentAdded:
		if err := s.handleAddEnvironmentEvent(ctx, msg.Environments); err != nil {
			s.log.Error("failed to handle addEnvironmentEvent", "err", err)
			return err
		}
	case domain.EventEnvironmentRemoved:
		if err := s.handleRemoveEnvironmentEvent(ctx, msg.Environments); err != nil {
			s.log.Error("failed to handle removeEnvironmentEvent", "err", err)
			return err
		}
	case domain.EventAPIKeyAdded:
		if err := s.handleAddAPIKeyEvent(ctx, msg.Environments[0], msg.APIKey); err != nil {
			s.log.Error("failed to handle addApiKeyEvent", "err", err)
			return err
		}
	case domain.EventAPIKeyRemoved:
		if err := s.handleRemoveAPIKeyEvent(ctx, msg.Environments[0], msg.APIKey); err != nil {
			s.log.Error("failed to handle removeApiKeyEvent", "err", err)
			return err
		}
	default:
		return fmt.Errorf("%w %q for Proxymessage", ErrUnexpectedEventType, msg.Event)
	}
	return nil
}

// handleAddEnvironmentEvent fetches proxyConfig for all added environments and sets them on.
func (s Refresher) handleAddEnvironmentEvent(ctx context.Context, environments []string) error {
	// clean the proxyConfig after we are done setting it.
	defer func() {
		s.config.SetProxyConfig([]domain.ProxyConfig{})
	}()

	clusterIdentifier := s.config.ClusterIdentifier()
	if clusterIdentifier == "" {
		clusterIdentifier = "1"
	}

	// First refresh the auth token, the auth token contains a list of environments
	// in the claims that the ProxyKey has access to, if we don't refresh this when
	// a new env is added then our current token won't be authorised to fetch config
	// for the new env
	authToken, err := s.config.RefreshToken()
	if err != nil {
		return fmt.Errorf("failed to refresh auth token to fetch new environment config: %s", err)
	}

	for _, env := range environments {
		input := domain.GetProxyConfigInput{
			Key:               s.config.Key(),
			EnvID:             env,
			AuthToken:         authToken,
			ClusterIdentifier: clusterIdentifier,
			PageNumber:        0,
			PageSize:          10,
		}

		proxyConfig, err := s.clientService.PageProxyConfig(ctx, input)
		if err != nil {
			s.log.Error("unable to fetch config for the environment", "environment", env)
			return err
		}

		s.config.SetProxyConfig(proxyConfig)
		if err := s.config.Populate(ctx, s.authRepo, s.flagRepo, s.segmentRepo); err != nil {
			return err
		}
		// update key inventory for environment.
		if err := s.inventory.Patch(ctx, s.config.Key(), func(assets map[string]int64) (map[string]int64, error) {
			newAssets, err := s.inventory.BuildAssetListFromConfig(proxyConfig)
			if err != nil {
				return newAssets, err
			}
			for k, version := range newAssets {
				if _, ok := assets[k]; !ok {
					assets[k] = version
				}
			}
			return assets, nil
		}); err != nil {
			return err
		}

	}
	return nil
}

// handleRemoveEnvironmentEvent removes proxyConfig for all removed environments from cache.
func (s Refresher) handleRemoveEnvironmentEvent(ctx context.Context, environments []string) error {
	for _, env := range environments {
		s.log.Debug("removing entries for env", "environment", env)

		if err := s.authRepo.RemoveAllKeysForEnvironment(ctx, env); err != nil {
			if !errors.Is(err, domain.ErrCacheNotFound) {
				return fmt.Errorf("failed to remove apikey configs from cache for environment %s with error %s", env, err)
			}
		}

		if err := s.flagRepo.RemoveAllFeaturesForEnvironment(ctx, env); err != nil {
			if !errors.Is(err, domain.ErrCacheNotFound) {
				return fmt.Errorf("failed to remove flag config from cache for environment %s with error %s", env, err)
			}
		}

		if err := s.segmentRepo.RemoveAllSegmentsForEnvironment(ctx, env); err != nil {
			if !errors.Is(err, domain.ErrCacheNotFound) {
				return fmt.Errorf("failed to remove segment config from cache for environment %s with error %s", env, err)
			}
		}

		if err := s.removeAssets(ctx, env); err != nil {
			return err
		}
	}
	return nil
}

func (s Refresher) removeAssets(ctx context.Context, env string) error {
	// lest grab the keys we are about to delete from cache.
	assetsToDelete, err := s.getAssetsToBeDeletedForEnvironment(ctx, env)
	if err != nil && !errors.Is(err, domain.ErrCacheNotFound) {
		return err
	}

	if err := s.inventory.Patch(ctx, s.config.Key(), func(assets map[string]int64) (map[string]int64, error) {
		// remove deleted keys from the assets
		for k := range assetsToDelete {
			delete(assets, k)

		}
		return assets, nil
	}); err != nil {
		return err
	}

	return nil
}

func (s Refresher) getAssetsToBeDeletedForEnvironment(ctx context.Context, env string) (map[string]string, error) {
	apiKeys, err := s.authRepo.GetKeysForEnvironment(ctx, env)
	if err != nil {
		if !errors.Is(err, domain.ErrCacheNotFound) {
			return map[string]string{}, err
		}
	}

	assetsToDelete, err := s.inventory.GetKeysForEnvironment(ctx, env)
	if err != nil {
		if !errors.Is(err, domain.ErrCacheNotFound) {
			return map[string]string{}, err
		}
	}
	// insert all APIKeys to the map.
	for _, key := range apiKeys {
		assetsToDelete[key] = ""

	}
	return assetsToDelete, nil
}

// handleAddApiKeyEvent adds apiKeys to the cache as well as update apikey list for environment.
func (s Refresher) handleAddAPIKeyEvent(ctx context.Context, env, apiKey string) error {
	s.log.Debug("adding apikey entry for env", "environment", env)

	authConfig := []domain.AuthConfig{{
		APIKey:        domain.NewAuthAPIKey(apiKey),
		EnvironmentID: domain.EnvironmentID(env),
	},
	}
	// set the key first
	if err := s.authRepo.Add(ctx, authConfig...); err != nil {
		return err
	}

	if err := s.authRepo.PatchAPIConfigForEnvironment(ctx, env, apiKey, domain.EventAPIKeyAdded); err != nil {
		return err
	}

	// add key to the invetnory if does not exits
	return s.inventory.Patch(ctx, s.config.Key(), func(assets map[string]int64) (map[string]int64, error) {
		apiKeyEntry := string(domain.NewAuthAPIKey(apiKey))
		apiConfigsEntry := string(domain.NewAPIConfigsKey(env))
		return s.addItems(assets, apiKeyEntry, apiConfigsEntry)
	})

}

// handleRemoveApiKeyEvent removes apiKeys from cache as well as removes the key from the list of keys for given environment.
func (s Refresher) handleRemoveAPIKeyEvent(ctx context.Context, env, apiKey string) error {
	s.log.Debug("removing apikey entry for env", "environment", env)
	apiKeyEntry := string(domain.NewAuthAPIKey(apiKey))
	apiConfigsEntry := string(domain.NewAPIConfigsKey(env))
	k := fmt.Sprintf("auth-key-%s", apiKey)

	if err := s.authRepo.Remove(ctx, []string{k}); err != nil {
		return err
	}
	if err := s.authRepo.PatchAPIConfigForEnvironment(ctx, env, apiKey, domain.EventAPIKeyRemoved); err != nil {
		return err
	}

	return s.inventory.Patch(ctx, s.config.Key(), func(assets map[string]int64) (map[string]int64, error) {
		_, ok := assets[apiKeyEntry]
		if ok {
			delete(assets, apiKeyEntry)
		}
		if !s.inventory.KeyExists(ctx, apiConfigsEntry) {
			delete(assets, apiConfigsEntry)
		}
		return assets, nil
	})
}

// handleFetchFeatureEvent handles any PATCH/CREATE Feature Config events that we receive from Harness Saas.
//
// When we get a PATCH/CREATE feature event there are three keys in the cache that we need to update.
// 1. env-<id>-feature-config-<identifier> entry which is the individual feature config record for that environment
// 2. env-<id>-feature-configs entry which is the collection of featureConfigs for that environment. Since a change has been made to a flag in this environment, we need to update that specific flag in this collection.
// 3. inventory entry for the featureConfig. This Inventory entry tracks all the resources in the cache associated with the Proxy key. It's used for cache cleanup and diffing assets during stream disconnects.
//
// In order to ensure we update these records correctly, when we get a PATCH/CREATE feature event we need to do the following:
// 1. Fetch the featureConfig from HarnessSaas.
// 2. Update the individual featureConfig record in the cache.
// 3. Update the featureConfigs record in the cache.
// 4. Update the inventory record for the featureConfig.
func (s Refresher) handleFetchFeatureEvent(ctx context.Context, msg domain.SSEMessage) error {
	updated, err := s.fetchFeature(ctx, msg.Environment, msg.Identifier)
	if err != nil {
		return err
	}
	return s.applyFeatures(ctx, msg, []domain.FeatureFlag{updated})
}

// fetchFeature fetches the latest version of a single feature config from Harness Saas. If the first attempt fails it
// refreshes the auth token and tries once more.
func (s Refresher) fetchFeature(ctx context.Context, env, identifier string) (domain.FeatureFlag, error) {
	s.log.Debug("updating featureConfig entry", "environment", env, "identifier", identifier)

	// Make a request to Harness Saas to fetch the updated featureConfig
	fetchCtx, cancel := context.WithTimeout(ctx, s.fetchTimeout)
	fc, err := s.clientService.GetFeatureConfigByIdentifier(fetchCtx, domain.GetFeatureConfigsByIdentifierInput{
		AuthToken:  s.config.Token(),
		Cluster:    s.config.ClusterIdentifier(),
		EnvID:      env,
		Identifier: identifier,
	})
	cancel()
	if err != nil {
		s.log.Warn("failed to fetch feature config, refreshing auth token and retrying", "environment", env, "identifier", identifier, "err", err)
		authToken, refreshErr := s.config.RefreshToken()
		if refreshErr != nil {
			return domain.FeatureFlag{}, fmt.Errorf("failed to refresh auth token: %s", refreshErr)
		}

		fetchCtx, cancel := context.WithTimeout(ctx, s.fetchTimeout)
		fc, err = s.clientService.GetFeatureConfigByIdentifier(fetchCtx, domain.GetFeatureConfigsByIdentifierInput{
			AuthToken:  authToken,
			Cluster:    s.config.ClusterIdentifier(),
			EnvID:      env,
			Identifier: identifier,
		})
		cancel()
		if err != nil {
			return domain.FeatureFlag{}, err
		}
	}
	return domain.FeatureFlag(fc), nil
}

// applyFeatures writes one or more updated feature configs, all belonging to msg.Environment, to the cache. The
// environment's feature config collection is read once, every updated flag is swapped in and the collection is
// written back once, no matter how many flags changed. msg is only used for metrics.
func (s Refresher) applyFeatures(ctx context.Context, msg domain.SSEMessage, updated []domain.FeatureFlag) error {
	env := msg.Environment

	// Retrieve the currently cached flag config values.
	featureConfigs, ok := s.flagRepo.GetFeatureConfigForEnvironment(ctx, env)
	if !ok {
		return fmt.Errorf("failed to get featureConfig for environment %s", env)
	}

	// Iterate over the cached flag config values and update the records that have changed
	for _, f := range updated {
		replaceFeatureConfig(f, &featureConfigs)
	}

	// HashCache.Set reuses its existing marshal for collection/growth metrics via context.
	ctx = ContextWithSSERefresh(ctx, msg, "feature-configs")

	// Update the cached flagConfig. This will take care of updating the individual cached record stored at env-<id>-feature-config-<identifier> and the collection of featureConfigs stored at env-<id>-feature-configs.
	if err := s.flagRepo.Add(ctx, domain.FlagConfig{EnvironmentID: env, FeatureConfigs: featureConfigs}); err != nil {
		return err
	}

	// Update the inventory entry for the featureConfig.
	return s.inventory.Patch(ctx, s.config.Key(), func(assets map[string]int64) (map[string]int64, error) {
		return addFeatureItems(assets, env, featureConfigs)
	})
}

// replaceFeatureConfig replaces the featureConfig in the featureConfigs array with the updated featureConfig. If the
// featureConfig does not exist in the featureConfigs slice it is added to it.
func replaceFeatureConfig(newConfig domain.FeatureFlag, featureConfigs *[]domain.FeatureFlag) {
	if featureConfigs == nil {
		return
	}

	flagUpdated := false
	for i := range *featureConfigs {
		if (*featureConfigs)[i].Feature == newConfig.Feature {
			(*featureConfigs)[i] = newConfig
			flagUpdated = true
			break
		}
	}

	// If we didn't update any featureConfigs then this must be a new one so we
	// need to add it to the featureConfigs slice
	if !flagUpdated {
		*featureConfigs = append(*featureConfigs, newConfig)
	}
}

func (s Refresher) handleDeleteFeatureEvent(ctx context.Context, env, identifier string) error {
	s.log.Debug("removing featureConfig entry", "environment", env, "identifier", identifier)
	featureConfigEntry := string(domain.NewFeatureConfigKey(env, identifier))
	featureConfigsEntry := string(domain.NewFeatureConfigsKey(env))
	// fetch and reset config map and delete the entry.
	features, _ := s.flagRepo.GetFeatureConfigForEnvironment(ctx, env)

	if len(features) > 1 {
		//delete the identifier
		err := s.updateFeatureConfigsEntry(ctx, env, identifier, features)
		if err != nil {
			return err
		}
	}
	// remove deleted flag entry.
	if err := s.flagRepo.
		Remove(ctx, featureConfigEntry); err != nil {
		return err
	}
	// remove configs entry if last flag was deleted
	if len(features) == 1 && features[0].Feature == identifier {
		err := s.flagRepo.Remove(ctx, featureConfigsEntry)
		if err != nil {
			return err
		}
	}

	return s.inventory.Patch(ctx, s.config.Key(), func(assets map[string]int64) (map[string]int64, error) {
		_, ok := assets[featureConfigEntry]
		if ok {
			delete(assets, featureConfigEntry)
		}
		// if we only had one element in featureConfigs and it's the one deleted we remove config from inventory
		if len(features) == 1 && features[0].Feature == identifier {
			delete(assets, featureConfigsEntry)
		}
		return assets, nil

	})
}

func (s Refresher) updateFeatureConfigsEntry(ctx context.Context, env string, identifier string, features []domain.FeatureFlag) error {
	updatedFeatures := make([]domain.FeatureFlag, 0, len(features))
	for _, f := range features {
		if f.Feature != identifier {
			updatedFeatures = append(updatedFeatures, f)
		}
	}
	return s.flagRepo.Add(ctx, domain.FlagConfig{
		EnvironmentID:  env,
		FeatureConfigs: updatedFeatures,
	})
}

// handleFetchSegmentEvent handles any PATCH/CREATE Segment events that we receive from Harness Saas.
//
// When we get a PATCH/CREATE segment event there are three keys in the cache that we need to update.
// 1. env-<id>-segment-<identifier> entry which is the individual segment record for that environment
// 2. env-<id>-segments entry which is the collection of segments for that environment. Since a change has been made to a flag in this environment, we need to update that specific segment in this collection.
// 3. inventory entry for the segments. This Inventory entry tracks all the resources in the cache associated with the Proxy key. It's used for cache cleanup and diffing assets during stream disconnects.
//
// In order to ensure we update these records correctly, when we get a PATCH/CREATE feature event we need to do the following:
// 1. Fetch the segment from HarnessSaas.
// 2. Update the individual segment record in the cache.
// 3. Update the segments record in the cache.
// 4. Update the inventory record for the segment.
func (s Refresher) handleFetchSegmentEvent(ctx context.Context, msg domain.SSEMessage) error {
	updated, err := s.fetchSegment(ctx, msg.Environment, msg.Identifier)
	if err != nil {
		return err
	}
	return s.applySegments(ctx, msg, []domain.Segment{updated})
}

// fetchSegment fetches the latest version of a single segment from Harness Saas. If the first attempt fails it
// refreshes the auth token and tries once more.
func (s Refresher) fetchSegment(ctx context.Context, env, identifier string) (domain.Segment, error) {
	s.log.Debug("updating segment entry", "environment", env, "identifier", identifier)

	fetchCtx, cancel := context.WithTimeout(ctx, s.fetchTimeout)
	sc, err := s.clientService.GetSegmentByIdentifier(fetchCtx, domain.GetSegmentByIdentifierInput{
		AuthToken:  s.config.Token(),
		Cluster:    s.config.ClusterIdentifier(),
		EnvID:      env,
		Identifier: identifier,
	})
	cancel()
	if err != nil {
		s.log.Warn("failed to fetch segment config, refreshing auth token and retrying", "environment", env, "identifier", identifier, "err", err)
		authToken, refreshErr := s.config.RefreshToken()
		if refreshErr != nil {
			return domain.Segment{}, fmt.Errorf("failed to refresh auth token: %s", refreshErr)
		}

		fetchCtx, cancel := context.WithTimeout(ctx, s.fetchTimeout)
		sc, err = s.clientService.GetSegmentByIdentifier(fetchCtx, domain.GetSegmentByIdentifierInput{
			AuthToken:  authToken,
			Cluster:    s.config.ClusterIdentifier(),
			EnvID:      env,
			Identifier: identifier,
		})
		cancel()
		if err != nil {
			return domain.Segment{}, fmt.Errorf("failed to get segment by identifier: %w", err)
		}
	}
	return domain.Segment(sc), nil
}

// applySegments is the segment equivalent of applyFeatures. The environment's segment collection is read and written
// once no matter how many segments changed.
func (s Refresher) applySegments(ctx context.Context, msg domain.SSEMessage, updated []domain.Segment) error {
	env := msg.Environment

	segments, ok := s.segmentRepo.GetSegmentsForEnvironment(ctx, env)
	if !ok {
		return fmt.Errorf("failed to get segment for environment %s", env)
	}
	for _, seg := range updated {
		replaceSegmentConfig(seg, &segments)
	}

	ctx = ContextWithSSERefresh(ctx, msg, "segments")

	if err := s.segmentRepo.Add(ctx, domain.SegmentConfig{
		EnvironmentID: env,
		Segments:      segments,
	}); err != nil {
		return err
	}
	// patch the inventory
	return s.inventory.Patch(ctx, s.config.Key(), func(assets map[string]int64) (map[string]int64, error) {
		return addSegmentItems(assets, env, segments)
	})
}

func (s Refresher) handleDeleteSegmentEvent(ctx context.Context, env, identifier string) error {
	s.log.Debug("removing featureConfig entry", "environment", env, "identifier", identifier)
	segmentConfig := string(domain.NewSegmentKey(env, identifier))
	segmentConfigs := string(domain.NewSegmentsKey(env))
	// get the segment entry for the environment and update it.
	segments, _ := s.segmentRepo.GetSegmentsForEnvironment(ctx, env)
	if len(segments) > 1 {
		//delete the identifier
		err := s.updateSegmentConfigsEntry(ctx, env, identifier, segments)
		if err != nil {
			return err
		}
	}

	// remove deleted segment entry.
	if err := s.segmentRepo.Remove(ctx, identifier); err != nil {
		return err
	}
	if len(segments) == 1 && segments[0].Identifier == identifier {
		err := s.flagRepo.Remove(ctx, segmentConfigs)
		if err != nil {
			return err
		}
	}

	return s.inventory.Patch(ctx, s.config.Key(), func(assets map[string]int64) (map[string]int64, error) {
		_, ok := assets[segmentConfig]
		if ok {
			delete(assets, segmentConfig)
		}
		// delete segment configs entry
		if len(segments) == 1 && segments[0].Identifier == identifier {
			delete(assets, segmentConfigs)
		}
		return assets, nil
	})

}

func (s Refresher) updateSegmentConfigsEntry(ctx context.Context, env string, identifier string, segments []domain.Segment) error {
	updatedSegment := make([]domain.Segment, 0, len(segments))
	for _, s := range segments {
		if s.Identifier != identifier {
			updatedSegment = append(updatedSegment, s)
		}
	}
	return s.segmentRepo.Add(ctx, domain.SegmentConfig{
		EnvironmentID: env,
		Segments:      updatedSegment,
	})
}

func addFeatureItems(assets map[string]int64, env string, features []domain.FeatureFlag) (map[string]int64, error) {
	configsKey := domain.NewFeatureConfigsKey(env).String()

	for _, feature := range features {
		configKey := domain.NewFeatureConfigKey(env, feature.Feature).String()
		version := domain.SafePtrDereference(feature.Version)
		updateAsset(assets, configKey, version, configsKey)
	}

	return assets, nil
}

func addSegmentItems(assets map[string]int64, env string, features []domain.Segment) (map[string]int64, error) {
	configsKey := domain.NewSegmentsKey(env).String()

	for _, seg := range features {
		configKey := domain.NewSegmentKey(env, seg.Identifier).String()
		version := domain.SafePtrDereference(seg.Version)
		updateAsset(assets, configKey, version, configsKey)
	}

	return assets, nil
}

func updateAsset(assets map[string]int64, configKey string, newVersion int64, configsKey string) {
	if _, ok := assets[configsKey]; !ok {
		// Configs Keys aren't versioned; just set to 0 once.
		assets[configsKey] = 0
	}

	oldVersion, ok := assets[configsKey]
	if !ok {
		assets[configsKey] = newVersion
		return
	}

	if newVersion > oldVersion {
		assets[configKey] = newVersion
	}
}

func (s Refresher) addItems(assets map[string]int64, configKey, configsKey string) (map[string]int64, error) {
	version, ok := assets[configKey]
	if !ok {
		assets[configKey] = version
	}
	_, ok = assets[configsKey]
	if !ok {
		// Configs Keys aren't versioned the way keys for individual items are e.g. Flags, Segments are individually versioned,
		// but the Flag/Segment config for an entire environment isn't versioned, so we can just set this to 0.
		assets[configKey] = 0
	}
	return assets, nil
}

// NOTE: This is currently working with assumption that there is a single redis instance for proxy.
// logic will have to be chanced if redis instance is shared between proxy instances.
func (s Refresher) handleDeleteProxyKeyEvent(ctx context.Context) error {
	// function will delete all the keys for the proxy key deleted.
	proxyKey := s.config.Key()
	//delete all the assets
	inventory, err := s.inventory.Get(ctx, proxyKey)
	if err != nil {
		return err
	}

	for k := range inventory {
		err := s.inventory.Remove(ctx, k)
		if err != nil {
			return err
		}
	}
	keyInventoryEntry := string(domain.NewKeyInventory(proxyKey))
	return s.inventory.Remove(ctx, keyInventoryEntry)

}

func replaceSegmentConfig(newConfig domain.Segment, segmentConfigs *[]domain.Segment) {
	if segmentConfigs == nil {
		return
	}
	segmentUpdated := false

	for i := range *segmentConfigs {
		if (*segmentConfigs)[i].Identifier == newConfig.Identifier {
			(*segmentConfigs)[i] = newConfig
			segmentUpdated = true
			break
		}
	}

	if !segmentUpdated {
		*segmentConfigs = append(*segmentConfigs, newConfig)
	}
}
