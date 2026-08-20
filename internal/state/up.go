package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/logging"
)

type AcceptedUp struct {
	EnvironmentID domain.ID
	Generation    int64
	Project       domain.Project
	Services      []domain.Service
	Endpoints     []domain.Endpoint
	Allocations   []domain.IPAllocation
	Artifacts     []domain.GeneratedArtifact
	Resources     []domain.ManagedResource
	VolumeClaims  []domain.VolumeClaim
}

func (store *Store) PersistAcceptedUp(ctx context.Context, accepted AcceptedUp) error {
	if err := accepted.validate(); err != nil {
		return err
	}
	return store.Transaction(ctx, func(tx *Store) error {
		if err := tx.ensureResourceCreationAllowed(ctx); err != nil {
			return err
		}
		environment, err := tx.Environment(ctx, accepted.EnvironmentID)
		if err != nil {
			return fmt.Errorf("load accepted up environment: %w", err)
		}
		if environment.DesiredState != domain.DesiredStateUp || environment.DesiredGeneration != accepted.Generation {
			return fmt.Errorf("accepted up generation %d is not current for environment %s", accepted.Generation, accepted.EnvironmentID)
		}
		if err := tx.persistAcceptedProject(ctx, environment, accepted.Project); err != nil {
			return err
		}
		if err := tx.persistAcceptedServices(ctx, accepted); err != nil {
			return err
		}
		endpointIDs, err := tx.persistAcceptedEndpoints(ctx, accepted)
		if err != nil {
			return err
		}
		if err := tx.persistAcceptedAllocations(ctx, accepted, endpointIDs); err != nil {
			return err
		}
		if err := tx.persistAcceptedArtifacts(ctx, accepted); err != nil {
			return err
		}
		if err := tx.persistAcceptedResources(ctx, environment, accepted); err != nil {
			return err
		}
		return tx.persistAcceptedVolumeClaims(ctx, accepted)
	})
}

func (accepted AcceptedUp) validate() error {
	if accepted.EnvironmentID == "" || accepted.Generation <= 0 {
		return errors.New("accepted up requires an environment and positive generation")
	}
	if err := accepted.Project.Validate(); err != nil {
		return fmt.Errorf("validate accepted project: %w", err)
	}
	serviceNames := make(map[string]struct{}, len(accepted.Services))
	for _, service := range accepted.Services {
		if err := service.Validate(); err != nil {
			return fmt.Errorf("validate accepted service: %w", err)
		}
		if service.EnvironmentID != accepted.EnvironmentID {
			return errors.New("accepted service belongs to another environment")
		}
		if _, exists := serviceNames[service.Name]; exists {
			return fmt.Errorf("accepted up contains duplicate service %q", service.Name)
		}
		serviceNames[service.Name] = struct{}{}
	}
	endpointIDs := make(map[domain.ID]domain.Endpoint, len(accepted.Endpoints))
	endpointNames := make(map[string]struct{}, len(accepted.Endpoints))
	for _, endpoint := range accepted.Endpoints {
		if err := endpoint.Validate(); err != nil {
			return fmt.Errorf("validate accepted endpoint: %w", err)
		}
		if endpoint.EnvironmentID != accepted.EnvironmentID {
			return errors.New("accepted endpoint belongs to another environment")
		}
		if _, exists := serviceNames[endpoint.ServiceName]; !exists {
			return fmt.Errorf("accepted endpoint %q references a service outside the accepted model", endpoint.LogicalName)
		}
		if logging.Redact(endpoint.ReasonMessage) != endpoint.ReasonMessage {
			return fmt.Errorf("accepted endpoint %q contains credential-bearing state", endpoint.LogicalName)
		}
		if _, exists := endpointIDs[endpoint.ID]; exists {
			return fmt.Errorf("accepted up contains duplicate endpoint ID %q", endpoint.ID)
		}
		if _, exists := endpointNames[endpoint.LogicalName]; exists {
			return fmt.Errorf("accepted up contains duplicate endpoint %q", endpoint.LogicalName)
		}
		endpointIDs[endpoint.ID] = endpoint
		endpointNames[endpoint.LogicalName] = struct{}{}
	}
	allocatedEndpoints := make(map[domain.ID]struct{}, len(accepted.Allocations))
	for _, allocation := range accepted.Allocations {
		if err := allocation.Validate(); err != nil {
			return fmt.Errorf("validate accepted allocation: %w", err)
		}
		endpoint, exists := endpointIDs[allocation.EndpointID]
		if !exists || endpoint.Kind != domain.EndpointKindTCP {
			return errors.New("accepted allocation must reference an accepted TCP endpoint")
		}
		if allocation.ReleasedAt != nil {
			return errors.New("accepted up allocation cannot be released")
		}
		if _, exists := allocatedEndpoints[allocation.EndpointID]; exists {
			return fmt.Errorf("accepted up contains duplicate allocation for endpoint %q", allocation.EndpointID)
		}
		allocatedEndpoints[allocation.EndpointID] = struct{}{}
	}
	for endpointID, endpoint := range endpointIDs {
		if endpoint.Kind == domain.EndpointKindTCP {
			if _, exists := allocatedEndpoints[endpointID]; !exists {
				return fmt.Errorf("accepted TCP endpoint %q has no allocation", endpoint.LogicalName)
			}
		}
	}
	artifactKeys := make(map[domain.GeneratedArtifactKind]struct{}, len(accepted.Artifacts))
	for _, artifact := range accepted.Artifacts {
		if err := artifact.Validate(); err != nil {
			return fmt.Errorf("validate accepted artifact: %w", err)
		}
		if artifact.EnvironmentID != accepted.EnvironmentID || artifact.Generation != accepted.Generation {
			return errors.New("accepted artifact does not match the accepted environment generation")
		}
		if _, exists := artifactKeys[artifact.Kind]; exists {
			return fmt.Errorf("accepted up contains duplicate artifact kind %q", artifact.Kind)
		}
		artifactKeys[artifact.Kind] = struct{}{}
	}
	resourceKeys := make(map[string]struct{}, len(accepted.Resources))
	for _, resource := range accepted.Resources {
		if err := resource.Validate(); err != nil {
			return fmt.Errorf("validate accepted resource: %w", err)
		}
		if resource.EnvironmentID != accepted.EnvironmentID || resource.DesiredGeneration != accepted.Generation {
			return errors.New("accepted resource does not match the accepted environment generation")
		}
		if containsCredentialMetadata(resource.Metadata) {
			return fmt.Errorf("accepted resource %q contains credential-bearing metadata", resource.ID)
		}
		key := string(resource.Provider) + "\x00" + resource.ExternalID
		if _, exists := resourceKeys[key]; exists {
			return fmt.Errorf("accepted up contains duplicate resource %q", resource.ExternalID)
		}
		resourceKeys[key] = struct{}{}
	}
	claimKeys := make(map[string]struct{}, len(accepted.VolumeClaims))
	for _, claim := range accepted.VolumeClaims {
		if err := claim.Validate(); err != nil {
			return fmt.Errorf("validate accepted volume claim: %w", err)
		}
		if claim.EnvironmentID != accepted.EnvironmentID {
			return errors.New("accepted volume claim belongs to another environment")
		}
		if _, exists := claimKeys[claim.ComposeKey]; exists {
			return fmt.Errorf("accepted up contains duplicate volume claim %q", claim.ComposeKey)
		}
		claimKeys[claim.ComposeKey] = struct{}{}
	}
	return nil
}

func (store *Store) persistAcceptedProject(ctx context.Context, environment domain.Environment, project domain.Project) error {
	current, err := store.Project(ctx, environment.ProjectID)
	if err != nil {
		return fmt.Errorf("load accepted project identity: %w", err)
	}
	if project.InstallationID != environment.InstallationID || project.InstallationID != current.InstallationID || project.Slug != current.Slug || project.RootPath != current.RootPath || project.ManifestPath != current.ManifestPath {
		return errors.New("accepted project does not match the retained project identity")
	}
	if project.UpdatedAt.Before(current.UpdatedAt) {
		return errors.New("accepted project update precedes retained state")
	}
	if err := store.exec(ctx, `UPDATE projects SET manifest_digest = ?, updated_at = ? WHERE id = ?`, project.ManifestDigest, encodeTime(project.UpdatedAt), current.ID); err != nil {
		return fmt.Errorf("persist accepted project: %w", err)
	}
	return nil
}

func (store *Store) persistAcceptedServices(ctx context.Context, accepted AcceptedUp) error {
	for _, service := range accepted.Services {
		var currentID domain.ID
		err := store.queryRow(ctx, `SELECT id FROM services WHERE environment_id = ? AND name = ?`, accepted.EnvironmentID, service.Name).Scan(&currentID)
		if errors.Is(err, sql.ErrNoRows) {
			if err := store.CreateService(ctx, service); err != nil {
				return fmt.Errorf("persist accepted service %q: %w", service.Name, err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("load accepted service %q: %w", service.Name, err)
		}
		current, err := store.Service(ctx, currentID)
		if err != nil {
			return fmt.Errorf("load accepted service %q: %w", service.Name, err)
		}
		if service.ObservedAt.Before(current.ObservedAt) {
			return fmt.Errorf("accepted service %q observation precedes retained state", service.Name)
		}
		containerIDs, err := encodeJSON(service.ContainerIDs)
		if err != nil {
			return fmt.Errorf("encode accepted service %q: %w", service.Name, err)
		}
		if err := store.exec(ctx, `UPDATE services SET config_digest = ?, requested = ?, container_ids = ?, status = ?, observed_at = ? WHERE id = ?`, service.ConfigDigest, service.Requested, containerIDs, service.Status, encodeTime(service.ObservedAt), current.ID); err != nil {
			return fmt.Errorf("persist accepted service %q: %w", service.Name, err)
		}
	}
	return nil
}

func (store *Store) persistAcceptedEndpoints(ctx context.Context, accepted AcceptedUp) (map[domain.ID]domain.ID, error) {
	persistedIDs := make(map[domain.ID]domain.ID, len(accepted.Endpoints))
	acceptedNames := make(map[string]struct{}, len(accepted.Endpoints))
	for _, endpoint := range accepted.Endpoints {
		acceptedNames[endpoint.LogicalName] = struct{}{}
		var currentID domain.ID
		err := store.queryRow(ctx, `SELECT id FROM endpoints WHERE environment_id = ? AND logical_name = ?`, accepted.EnvironmentID, endpoint.LogicalName).Scan(&currentID)
		if errors.Is(err, sql.ErrNoRows) {
			if err := store.CreateEndpoint(ctx, endpoint); err != nil {
				return nil, fmt.Errorf("persist accepted endpoint %q: %w", endpoint.LogicalName, err)
			}
			persistedIDs[endpoint.ID] = endpoint.ID
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("load accepted endpoint %q: %w", endpoint.LogicalName, err)
		}
		current, err := store.Endpoint(ctx, currentID)
		if err != nil {
			return nil, fmt.Errorf("load accepted endpoint %q: %w", endpoint.LogicalName, err)
		}
		if endpoint.Kind != current.Kind || endpoint.Hostname != current.Hostname || endpoint.PublicIP != current.PublicIP || endpoint.PublicPort != current.PublicPort {
			return nil, fmt.Errorf("accepted endpoint %q attempts to replace its stable address", endpoint.LogicalName)
		}
		if endpoint.UpdatedAt.Before(current.UpdatedAt) {
			return nil, fmt.Errorf("accepted endpoint %q update precedes retained state", endpoint.LogicalName)
		}
		var upstreamIP any
		var upstreamPort any
		if endpoint.UpstreamHostIP != nil {
			upstreamIP = endpoint.UpstreamHostIP.String()
			upstreamPort = endpoint.UpstreamHostPort
		}
		if err := store.exec(ctx, `UPDATE endpoints SET service_name = ?, target_port = ?, scheme = ?, upstream_host_ip = ?, upstream_host_port = ?, status = ?, reason_code = ?, reason_message = ?, updated_at = ? WHERE id = ?`, endpoint.ServiceName, endpoint.TargetPort, nullableString(endpoint.Scheme), upstreamIP, upstreamPort, endpoint.Status, nullableString(string(endpoint.ReasonCode)), nullableString(credentialSafeStateText(endpoint.ReasonMessage)), encodeTime(endpoint.UpdatedAt), current.ID); err != nil {
			return nil, fmt.Errorf("persist accepted endpoint %q: %w", endpoint.LogicalName, err)
		}
		persistedIDs[endpoint.ID] = current.ID
	}
	retained, err := store.EndpointsByEnvironment(ctx, accepted.EnvironmentID)
	if err != nil {
		return nil, fmt.Errorf("load retained endpoints: %w", err)
	}
	for _, endpoint := range retained {
		if _, desired := acceptedNames[endpoint.LogicalName]; desired || endpoint.Status == domain.EndpointStatusRemoved {
			continue
		}
		removedAt := accepted.Project.UpdatedAt
		if removedAt.Before(endpoint.UpdatedAt) {
			removedAt = endpoint.UpdatedAt
		}
		if err := store.exec(ctx, `UPDATE endpoints SET upstream_host_ip = NULL, upstream_host_port = NULL, status = 'removed', reason_code = NULL, reason_message = NULL, updated_at = ? WHERE id = ?`, encodeTime(removedAt), endpoint.ID); err != nil {
			return nil, fmt.Errorf("remove omitted endpoint %q: %w", endpoint.LogicalName, err)
		}
	}
	return persistedIDs, nil
}

func (store *Store) persistAcceptedAllocations(ctx context.Context, accepted AcceptedUp, endpointIDs map[domain.ID]domain.ID) error {
	for _, allocation := range accepted.Allocations {
		persistedEndpointID := endpointIDs[allocation.EndpointID]
		current, err := store.IPAllocation(ctx, persistedEndpointID)
		if errors.Is(err, sql.ErrNoRows) {
			allocation.EndpointID = persistedEndpointID
			if err := store.CreateIPAllocation(ctx, allocation); err != nil {
				return fmt.Errorf("persist accepted allocation for endpoint %q: %w", persistedEndpointID, err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("load accepted allocation for endpoint %q: %w", persistedEndpointID, err)
		}
		candidate := allocation
		candidate.EndpointID = persistedEndpointID
		if !reflect.DeepEqual(candidate, current) {
			return fmt.Errorf("accepted allocation for endpoint %q attempts to replace its retained address", persistedEndpointID)
		}
	}
	return nil
}

func (store *Store) persistAcceptedArtifacts(ctx context.Context, accepted AcceptedUp) error {
	for _, artifact := range accepted.Artifacts {
		var currentID domain.ID
		err := store.queryRow(ctx, `SELECT id FROM generated_artifacts WHERE environment_id = ? AND kind = ? AND generation = ?`, accepted.EnvironmentID, artifact.Kind, accepted.Generation).Scan(&currentID)
		if errors.Is(err, sql.ErrNoRows) {
			if err := store.CreateGeneratedArtifact(ctx, artifact); err != nil {
				return fmt.Errorf("persist accepted artifact %q: %w", artifact.Kind, err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("load accepted artifact %q: %w", artifact.Kind, err)
		}
		current, err := store.GeneratedArtifact(ctx, currentID)
		if err != nil {
			return fmt.Errorf("load accepted artifact %q: %w", artifact.Kind, err)
		}
		if artifact.Path != current.Path || !reflect.DeepEqual(artifact.ContentDigest, current.ContentDigest) {
			return fmt.Errorf("accepted artifact %q changed within generation %d", artifact.Kind, accepted.Generation)
		}
	}
	return nil
}

func (store *Store) persistAcceptedResources(ctx context.Context, environment domain.Environment, accepted AcceptedUp) error {
	for _, resource := range accepted.Resources {
		if resource.InstallationID != environment.InstallationID {
			return fmt.Errorf("accepted resource %q belongs to another installation", resource.ID)
		}
		var currentID domain.ID
		err := store.queryRow(ctx, `SELECT id FROM managed_resources WHERE provider = ? AND external_id = ?`, resource.Provider, resource.ExternalID).Scan(&currentID)
		if errors.Is(err, sql.ErrNoRows) {
			if err := store.CreateManagedResource(ctx, resource); err != nil {
				return fmt.Errorf("persist accepted resource %q: %w", resource.ExternalID, err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("load accepted resource %q: %w", resource.ExternalID, err)
		}
		current, err := store.ManagedResource(ctx, currentID)
		if err != nil {
			return fmt.Errorf("load accepted resource %q: %w", resource.ExternalID, err)
		}
		sameOwner := resource.InstallationID == current.InstallationID && resource.EnvironmentID == current.EnvironmentID && resource.Kind == current.Kind
		rotatingGeneratedDigest := resource.Kind == domain.ManagedResourceKindGeneratedFile && resource.Provider == domain.ResourceProviderFilesystem && current.Provider == domain.ResourceProviderFilesystem
		if !sameOwner || (resource.OwnershipToken != current.OwnershipToken && !rotatingGeneratedDigest) {
			return fmt.Errorf("accepted resource %q does not match retained ownership", resource.ExternalID)
		}
		if resource.LastObservedAt.Before(current.LastObservedAt) {
			return fmt.Errorf("accepted resource %q observation precedes retained state", resource.ExternalID)
		}
		metadata, err := encodeJSON(resource.Metadata)
		if err != nil {
			return fmt.Errorf("encode accepted resource %q: %w", resource.ExternalID, err)
		}
		if err := store.exec(ctx, `UPDATE managed_resources SET ownership_token = ?, desired_generation = ?, metadata = ?, last_observed_at = ? WHERE id = ?`, resource.OwnershipToken, resource.DesiredGeneration, metadata, encodeTime(resource.LastObservedAt), current.ID); err != nil {
			return fmt.Errorf("persist accepted resource %q: %w", resource.ExternalID, err)
		}
	}
	return nil
}

func (store *Store) persistAcceptedVolumeClaims(ctx context.Context, accepted AcceptedUp) error {
	for _, claim := range accepted.VolumeClaims {
		var count int
		var currentID sql.NullString
		if err := store.queryRow(ctx, `SELECT count(*), min(id) FROM volume_claims WHERE environment_id = ? AND compose_key = ?`, accepted.EnvironmentID, claim.ComposeKey).Scan(&count, &currentID); err != nil {
			return fmt.Errorf("load accepted volume claim %q: %w", claim.ComposeKey, err)
		}
		if count == 0 {
			if err := store.CreateVolumeClaim(ctx, claim); err != nil {
				return fmt.Errorf("persist accepted volume claim %q: %w", claim.ComposeKey, err)
			}
			continue
		}
		if count != 1 {
			return fmt.Errorf("retained volume claim %q is ambiguous", claim.ComposeKey)
		}
		current, err := store.VolumeClaim(ctx, domain.ID(currentID.String))
		if err != nil {
			return fmt.Errorf("load accepted volume claim %q: %w", claim.ComposeKey, err)
		}
		if claim.Class != current.Class || claim.OwnershipToken != current.OwnershipToken {
			return fmt.Errorf("accepted volume claim %q does not match retained ownership", claim.ComposeKey)
		}
		if claim.LastObservedAt.Before(current.LastObservedAt) {
			return fmt.Errorf("accepted volume claim %q observation precedes retained state", claim.ComposeKey)
		}
		if err := store.exec(ctx, `UPDATE volume_claims SET docker_volume_id = ?, last_observed_at = ? WHERE id = ?`, nullableString(claim.DockerVolumeID), encodeTime(claim.LastObservedAt), current.ID); err != nil {
			return fmt.Errorf("persist accepted volume claim %q: %w", claim.ComposeKey, err)
		}
	}
	return nil
}

func containsCredentialMetadata(value any) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	var normalized any
	if err := json.Unmarshal(encoded, &normalized); err != nil {
		return false
	}
	return containsCredentialValue(normalized)
}

func containsCredentialValue(value any) bool {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if sensitiveStateKey(key) || containsCredentialValue(child) {
				return true
			}
		}
	case []any:
		for _, child := range typed {
			if containsCredentialValue(child) {
				return true
			}
		}
	case string:
		return logging.Redact(typed) != typed
	}
	return false
}

func sensitiveStateKey(key string) bool {
	normalized := strings.Map(func(character rune) rune {
		if unicode.IsLetter(character) || unicode.IsDigit(character) {
			return unicode.ToLower(character)
		}
		return -1
	}, key)
	for _, term := range []string{"authorization", "cookie", "credential", "passwd", "password", "pwd", "secret", "token", "apikey"} {
		if strings.Contains(normalized, term) {
			return true
		}
	}
	return false
}
