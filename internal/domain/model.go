package domain

import (
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type ID string

type DesiredState string

const (
	DesiredStateUp      DesiredState = "up"
	DesiredStateDown    DesiredState = "down"
	DesiredStateDeleted DesiredState = "deleted"
)

type EnvironmentStatus string

const (
	EnvironmentStatusUnknown  EnvironmentStatus = "unknown"
	EnvironmentStatusStarting EnvironmentStatus = "starting"
	EnvironmentStatusReady    EnvironmentStatus = "ready"
	EnvironmentStatusDegraded EnvironmentStatus = "degraded"
	EnvironmentStatusFailed   EnvironmentStatus = "failed"
	EnvironmentStatusStopping EnvironmentStatus = "stopping"
	EnvironmentStatusStopped  EnvironmentStatus = "stopped"
)

type EndpointKind string

const (
	EndpointKindHTTP EndpointKind = "http"
	EndpointKindTCP  EndpointKind = "tcp"
)

type EndpointStatus string

const (
	EndpointStatusPending     EndpointStatus = "pending"
	EndpointStatusAvailable   EndpointStatus = "available"
	EndpointStatusUnavailable EndpointStatus = "unavailable"
	EndpointStatusRemoving    EndpointStatus = "removing"
	EndpointStatusRemoved     EndpointStatus = "removed"
)

type ServiceStatus string

const (
	ServiceStatusUnknown  ServiceStatus = "unknown"
	ServiceStatusStarting ServiceStatus = "starting"
	ServiceStatusRunning  ServiceStatus = "running"
	ServiceStatusStopped  ServiceStatus = "stopped"
	ServiceStatusFailed   ServiceStatus = "failed"
	ServiceStatusMissing  ServiceStatus = "missing"
)

type OperationAction string

const (
	OperationActionSetup       OperationAction = "setup"
	OperationActionUp          OperationAction = "up"
	OperationActionDown        OperationAction = "down"
	OperationActionDownVolumes OperationAction = "down_volumes"
	OperationActionForget      OperationAction = "forget"
	OperationActionUninstall   OperationAction = "uninstall"
	OperationActionReconcile   OperationAction = "reconcile"
)

type OperationStatus string

const (
	OperationStatusQueued    OperationStatus = "queued"
	OperationStatusRunning   OperationStatus = "running"
	OperationStatusSucceeded OperationStatus = "succeeded"
	OperationStatusFailed    OperationStatus = "failed"
)

type ManagedResourceKind string

const (
	ManagedResourceKindContainer           ManagedResourceKind = "container"
	ManagedResourceKindNetwork             ManagedResourceKind = "network"
	ManagedResourceKindVolume              ManagedResourceKind = "volume"
	ManagedResourceKindGeneratedFile       ManagedResourceKind = "generated_file"
	ManagedResourceKindHostsBlock          ManagedResourceKind = "hosts_block"
	ManagedResourceKindLoopbackAlias       ManagedResourceKind = "loopback_alias"
	ManagedResourceKindHTTPRoute           ManagedResourceKind = "http_route"
	ManagedResourceKindTCPListener         ManagedResourceKind = "tcp_listener"
	ManagedResourceKindServiceRegistration ManagedResourceKind = "service_registration"
	ManagedResourceKindHelperInstallation  ManagedResourceKind = "helper_installation"
)

type ResourceProvider string

const (
	ResourceProviderDocker     ResourceProvider = "docker"
	ResourceProviderHost       ResourceProvider = "host"
	ResourceProviderFilesystem ResourceProvider = "filesystem"
	ResourceProviderGateway    ResourceProvider = "gateway"
	ResourceProviderDaemon     ResourceProvider = "daemon"
)

type VolumeClass string

const (
	VolumeClassEnvironmentOwned VolumeClass = "environment_owned"
	VolumeClassAmbiguous        VolumeClass = "ambiguous"
	VolumeClassExternal         VolumeClass = "external"
	VolumeClassBindMount        VolumeClass = "bind_mount"
)

type GeneratedArtifactKind string

const GeneratedArtifactKindComposeOverride GeneratedArtifactKind = "compose_override"

type HostChangeKind string

const (
	HostChangeKindHostsBlock          HostChangeKind = "hosts_block"
	HostChangeKindLoopbackAlias       HostChangeKind = "loopback_alias"
	HostChangeKindListenerService     HostChangeKind = "listener_service"
	HostChangeKindHelper              HostChangeKind = "helper"
	HostChangeKindServiceRegistration HostChangeKind = "service_registration"
)

type Installation struct {
	ID            ID
	OwnerUID      int
	SchemaVersion int
	Domain        string
	LoopbackCIDR  netip.Prefix
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type Project struct {
	ID             ID
	InstallationID ID
	Slug           string
	RootPath       string
	ManifestPath   string
	ManifestDigest []byte
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type Environment struct {
	ID                        ID
	ProjectID                 ID
	InstallationID            ID
	Name                      string
	ProjectSlug               string
	ComposeProjectName        string
	DesiredState              DesiredState
	DesiredGeneration         int64
	LatestRequestedGeneration int64
	ObservedGeneration        int64
	Status                    EnvironmentStatus
	StatusReasonCode          ErrorCode
	StatusMessage             string
	LastReconciledAt          *time.Time
	CreatedAt                 time.Time
	UpdatedAt                 time.Time
}

type Service struct {
	ID            ID
	EnvironmentID ID
	Name          string
	ConfigDigest  []byte
	Requested     bool
	ContainerIDs  []string
	Status        ServiceStatus
	ObservedAt    time.Time
}

type Endpoint struct {
	ID               ID
	EnvironmentID    ID
	LogicalName      string
	ServiceName      string
	Kind             EndpointKind
	Hostname         string
	PublicIP         netip.Addr
	PublicPort       int
	TargetPort       int
	Scheme           string
	UpstreamHostIP   *netip.Addr
	UpstreamHostPort int
	Status           EndpointStatus
	ReasonCode       ErrorCode
	ReasonMessage    string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

type IPAllocation struct {
	EndpointID        ID
	Address           netip.Addr
	AllocationVersion int
	AllocatedAt       time.Time
	ReleasedAt        *time.Time
}

type Operation struct {
	ID                    ID
	RequestID             ID
	EnvironmentID         ID
	Action                OperationAction
	RequestFingerprint    []byte
	TargetGeneration      *int64
	RequestedDesiredState *DesiredState
	ForgetAfterDown       bool
	Status                OperationStatus
	Phase                 string
	AttemptCount          int
	LastErrorCode         ErrorCode
	LastErrorMessage      string
	NextAttemptAt         *time.Time
	CreatedAt             time.Time
	StartedAt             *time.Time
	FinishedAt            *time.Time
}

type ManagedResource struct {
	ID                ID
	InstallationID    ID
	EnvironmentID     ID
	Kind              ManagedResourceKind
	Provider          ResourceProvider
	ExternalID        string
	OwnershipToken    string
	DesiredGeneration int64
	Metadata          map[string]any
	CreatedAt         time.Time
	LastObservedAt    time.Time
}

type VolumeClaim struct {
	ID             ID
	EnvironmentID  ID
	ComposeKey     string
	DockerVolumeID string
	Class          VolumeClass
	OwnershipToken string
	CreatedAt      time.Time
	LastObservedAt time.Time
}

type GeneratedArtifact struct {
	ID            ID
	EnvironmentID ID
	Kind          GeneratedArtifactKind
	Path          string
	ContentDigest []byte
	Generation    int64
	CreatedAt     time.Time
}

type HostChangeReceipt struct {
	ID             ID
	InstallationID ID
	Kind           HostChangeKind
	ReceiptID      ID
	Generation     int64
	ObservedDigest []byte
	UpdatedAt      time.Time
}

type EnvironmentTombstone struct {
	ID                 ID
	InstallationID     ID
	ProjectSlug        string
	EnvironmentName    string
	RootPath           string
	ComposeProjectName string
	ForgetOperationID  ID
	OwnershipDigest    []byte
	ForgottenAt        time.Time
	RetainUntil        time.Time
}

var (
	slugPattern        = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	composeNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	hostLabelPattern   = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	schemePattern      = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)
)

func (status EnvironmentStatus) CanTransitionTo(next EnvironmentStatus) bool {
	transitions := map[EnvironmentStatus]map[EnvironmentStatus]struct{}{
		EnvironmentStatusUnknown:  states(EnvironmentStatusStarting),
		EnvironmentStatusStarting: states(EnvironmentStatusReady, EnvironmentStatusDegraded, EnvironmentStatusFailed, EnvironmentStatusStopping),
		EnvironmentStatusReady:    states(EnvironmentStatusStarting, EnvironmentStatusDegraded, EnvironmentStatusFailed, EnvironmentStatusStopping),
		EnvironmentStatusDegraded: states(EnvironmentStatusStarting, EnvironmentStatusReady, EnvironmentStatusFailed, EnvironmentStatusStopping),
		EnvironmentStatusFailed:   states(EnvironmentStatusStarting, EnvironmentStatusReady, EnvironmentStatusDegraded, EnvironmentStatusStopping),
		EnvironmentStatusStopping: states(EnvironmentStatusStopped, EnvironmentStatusDegraded, EnvironmentStatusFailed),
		EnvironmentStatusStopped:  states(EnvironmentStatusStarting, EnvironmentStatusStopping),
	}
	_, ok := transitions[status][next]
	return ok
}

func (status EndpointStatus) CanTransitionTo(next EndpointStatus) bool {
	transitions := map[EndpointStatus]map[EndpointStatus]struct{}{
		EndpointStatusPending:     states(EndpointStatusAvailable, EndpointStatusUnavailable, EndpointStatusRemoving),
		EndpointStatusAvailable:   states(EndpointStatusUnavailable, EndpointStatusRemoving),
		EndpointStatusUnavailable: states(EndpointStatusAvailable, EndpointStatusRemoving),
		EndpointStatusRemoving:    states(EndpointStatusRemoved, EndpointStatusUnavailable),
		EndpointStatusRemoved:     states(EndpointStatusPending),
	}
	_, ok := transitions[status][next]
	return ok
}

func (status OperationStatus) CanTransitionTo(next OperationStatus) bool {
	transitions := map[OperationStatus]map[OperationStatus]struct{}{
		OperationStatusQueued:  states(OperationStatusRunning),
		OperationStatusRunning: states(OperationStatusSucceeded, OperationStatusFailed),
	}
	_, ok := transitions[status][next]
	return ok
}

func (installation Installation) Validate() error {
	if err := requireID("installation.id", installation.ID); err != nil {
		return err
	}
	if installation.OwnerUID < 0 {
		return errors.New("installation.owner_uid must be non-negative")
	}
	if installation.SchemaVersion <= 0 {
		return errors.New("installation.schema_version must be positive")
	}
	if installation.Domain != "dev.test" {
		return errors.New("installation.domain must be dev.test")
	}
	if !validLoopbackPrefix(installation.LoopbackCIDR) {
		return errors.New("installation.loopback_cidr must be a canonical IPv4 prefix inside 127.0.0.0/8")
	}
	return validateTimeRange("installation", installation.CreatedAt, installation.UpdatedAt)
}

func (project Project) Validate() error {
	if err := requireIDs(map[string]ID{"project.id": project.ID, "project.installation_id": project.InstallationID}); err != nil {
		return err
	}
	if !validSlug(project.Slug) {
		return errors.New("project.slug must use slug syntax")
	}
	if !canonicalAbsolutePath(project.RootPath) {
		return errors.New("project.root_path must be absolute and canonical")
	}
	if project.ManifestPath != filepath.Join(project.RootPath, "codock.yaml") {
		return errors.New("project.manifest_path must be root_path/codock.yaml")
	}
	if len(project.ManifestDigest) == 0 {
		return errors.New("project.manifest_digest is required")
	}
	return validateTimeRange("project", project.CreatedAt, project.UpdatedAt)
}

func (environment Environment) Validate() error {
	if err := requireIDs(map[string]ID{
		"environment.id":              environment.ID,
		"environment.project_id":      environment.ProjectID,
		"environment.installation_id": environment.InstallationID,
	}); err != nil {
		return err
	}
	if !validSlug(environment.Name) || !validSlug(environment.ProjectSlug) {
		return errors.New("environment.name and environment.project_slug must use slug syntax")
	}
	if !composeNamePattern.MatchString(environment.ComposeProjectName) {
		return errors.New("environment.compose_project_name is invalid")
	}
	if !validDesiredState(environment.DesiredState) {
		return errors.New("environment.desired_state is invalid")
	}
	if environment.DesiredGeneration < 0 || environment.LatestRequestedGeneration < 0 || environment.ObservedGeneration < 0 {
		return errors.New("environment generations must be non-negative")
	}
	if environment.ObservedGeneration > environment.DesiredGeneration {
		return errors.New("environment.observed_generation cannot exceed desired_generation")
	}
	if environment.DesiredGeneration > environment.LatestRequestedGeneration {
		return errors.New("environment.desired_generation cannot exceed latest_requested_generation")
	}
	if !validEnvironmentStatus(environment.Status) {
		return errors.New("environment.status is invalid")
	}
	if environment.LastReconciledAt != nil && environment.LastReconciledAt.Before(environment.CreatedAt) {
		return errors.New("environment.last_reconciled_at cannot precede created_at")
	}
	return validateTimeRange("environment", environment.CreatedAt, environment.UpdatedAt)
}

func (service Service) Validate() error {
	if err := requireIDs(map[string]ID{"service.id": service.ID, "service.environment_id": service.EnvironmentID}); err != nil {
		return err
	}
	if strings.TrimSpace(service.Name) == "" {
		return errors.New("service.name is required")
	}
	if len(service.ConfigDigest) == 0 {
		return errors.New("service.config_digest is required")
	}
	if service.ContainerIDs == nil {
		return errors.New("service.container_ids must be an empty or populated array")
	}
	for _, containerID := range service.ContainerIDs {
		if strings.TrimSpace(containerID) == "" {
			return errors.New("service.container_ids cannot contain an empty ID")
		}
	}
	if !validServiceStatus(service.Status) {
		return errors.New("service.status is invalid")
	}
	return requireTime("service.observed_at", service.ObservedAt)
}

func (endpoint Endpoint) Validate() error {
	if err := requireIDs(map[string]ID{"endpoint.id": endpoint.ID, "endpoint.environment_id": endpoint.EnvironmentID}); err != nil {
		return err
	}
	if !validSlug(endpoint.LogicalName) {
		return errors.New("endpoint.logical_name must use slug syntax")
	}
	if strings.TrimSpace(endpoint.ServiceName) == "" {
		return errors.New("endpoint.service_name is required")
	}
	if !validHostname(endpoint.Hostname) || !strings.HasSuffix(endpoint.Hostname, ".dev.test") {
		return errors.New("endpoint.hostname must be a valid hostname under dev.test")
	}
	if !validPort(endpoint.PublicPort) || !validPort(endpoint.TargetPort) {
		return errors.New("endpoint ports must be between 1 and 65535")
	}
	if !validEndpointStatus(endpoint.Status) {
		return errors.New("endpoint.status is invalid")
	}
	if endpoint.Kind == EndpointKindHTTP {
		if endpoint.PublicIP != netip.MustParseAddr("127.0.0.1") || endpoint.PublicPort != 80 || endpoint.Scheme != "http" {
			return errors.New("HTTP endpoint must use http on 127.0.0.1:80")
		}
	} else if endpoint.Kind == EndpointKindTCP {
		if !validLoopbackAddress(endpoint.PublicIP) {
			return errors.New("TCP endpoint public_ip must be an IPv4 loopback address")
		}
		if endpoint.Scheme != "" && !schemePattern.MatchString(endpoint.Scheme) {
			return errors.New("TCP endpoint scheme must be a URI scheme without credentials")
		}
	} else {
		return errors.New("endpoint.kind is invalid")
	}
	if endpoint.UpstreamHostIP == nil && endpoint.UpstreamHostPort != 0 {
		return errors.New("endpoint.upstream_host_port requires upstream_host_ip")
	}
	if endpoint.UpstreamHostIP != nil {
		if !validLoopbackAddress(*endpoint.UpstreamHostIP) || !validPort(endpoint.UpstreamHostPort) {
			return errors.New("endpoint upstream binding must use an IPv4 loopback address and valid port")
		}
	}
	return validateTimeRange("endpoint", endpoint.CreatedAt, endpoint.UpdatedAt)
}

func (allocation IPAllocation) Validate() error {
	if err := requireID("ip_allocation.endpoint_id", allocation.EndpointID); err != nil {
		return err
	}
	if !validLoopbackAddress(allocation.Address) {
		return errors.New("ip_allocation.address must be an IPv4 loopback address")
	}
	if allocation.AllocationVersion <= 0 {
		return errors.New("ip_allocation.allocation_version must be positive")
	}
	if err := requireTime("ip_allocation.allocated_at", allocation.AllocatedAt); err != nil {
		return err
	}
	if allocation.ReleasedAt != nil && allocation.ReleasedAt.Before(allocation.AllocatedAt) {
		return errors.New("ip_allocation.released_at cannot precede allocated_at")
	}
	return nil
}

func (operation Operation) Validate() error {
	if err := requireIDs(map[string]ID{"operation.id": operation.ID, "operation.request_id": operation.RequestID}); err != nil {
		return err
	}
	if !validOperationAction(operation.Action) || !validOperationStatus(operation.Status) {
		return errors.New("operation action or status is invalid")
	}
	if len(operation.RequestFingerprint) == 0 {
		return errors.New("operation.request_fingerprint is required")
	}
	if strings.TrimSpace(operation.Phase) == "" {
		return errors.New("operation.phase is required")
	}
	if operation.AttemptCount < 0 {
		return errors.New("operation.attempt_count must be non-negative")
	}
	if err := operation.validateScope(); err != nil {
		return err
	}
	if err := operation.validateLifecycle(); err != nil {
		return err
	}
	return requireTime("operation.created_at", operation.CreatedAt)
}

func (operation Operation) validateScope() error {
	isMutation := operation.Action == OperationActionUp || operation.Action == OperationActionDown || operation.Action == OperationActionDownVolumes || operation.Action == OperationActionForget
	if isMutation {
		terminalForget := operation.Action == OperationActionForget && operation.Status == OperationStatusSucceeded
		if (operation.EnvironmentID == "" && !terminalForget) || operation.TargetGeneration == nil || operation.RequestedDesiredState == nil {
			return errors.New("environment mutation requires environment_id, target_generation, and requested_desired_state")
		}
		if *operation.TargetGeneration <= 0 || !validDesiredState(*operation.RequestedDesiredState) {
			return errors.New("environment mutation target is invalid")
		}
		expectedStates := map[OperationAction]DesiredState{
			OperationActionUp:          DesiredStateUp,
			OperationActionDown:        DesiredStateDown,
			OperationActionDownVolumes: DesiredStateDeleted,
			OperationActionForget:      DesiredStateDown,
		}
		if *operation.RequestedDesiredState != expectedStates[operation.Action] {
			return errors.New("operation action and requested_desired_state do not match")
		}
	} else if operation.TargetGeneration != nil || operation.RequestedDesiredState != nil {
		return errors.New("non-mutation operation cannot request desired state or generation")
	}
	if (operation.Action == OperationActionSetup || operation.Action == OperationActionUninstall) && operation.EnvironmentID != "" {
		return errors.New("installation-wide operation cannot reference an environment")
	}
	if operation.ForgetAfterDown != (operation.Action == OperationActionForget) {
		return errors.New("operation.forget_after_down must be true only for forget")
	}
	return nil
}

func (operation Operation) validateLifecycle() error {
	if operation.StartedAt != nil && operation.StartedAt.Before(operation.CreatedAt) {
		return errors.New("operation.started_at cannot precede created_at")
	}
	if operation.FinishedAt != nil && (operation.StartedAt == nil || operation.FinishedAt.Before(*operation.StartedAt)) {
		return errors.New("operation.finished_at requires and cannot precede started_at")
	}
	switch operation.Status {
	case OperationStatusQueued:
		if operation.StartedAt != nil || operation.FinishedAt != nil {
			return errors.New("queued operation cannot have execution timestamps")
		}
	case OperationStatusRunning:
		if operation.StartedAt == nil || operation.FinishedAt != nil {
			return errors.New("running operation requires started_at and no finished_at")
		}
	case OperationStatusSucceeded, OperationStatusFailed:
		if operation.StartedAt == nil || operation.FinishedAt == nil {
			return errors.New("terminal operation requires started_at and finished_at")
		}
	}
	if operation.NextAttemptAt != nil && operation.Status != OperationStatusRunning {
		return errors.New("operation.next_attempt_at is valid only while running")
	}
	return nil
}

func (resource ManagedResource) Validate() error {
	if err := requireIDs(map[string]ID{"managed_resource.id": resource.ID, "managed_resource.installation_id": resource.InstallationID}); err != nil {
		return err
	}
	if !validManagedResourceKind(resource.Kind) || !validResourceProvider(resource.Provider) {
		return errors.New("managed_resource kind or provider is invalid")
	}
	if strings.TrimSpace(resource.ExternalID) == "" || strings.TrimSpace(resource.OwnershipToken) == "" {
		return errors.New("managed_resource external_id and ownership_token are required")
	}
	if resource.DesiredGeneration < 0 {
		return errors.New("managed_resource.desired_generation must be non-negative")
	}
	if resource.Metadata == nil {
		return errors.New("managed_resource.metadata must be an object")
	}
	return validateTimeRange("managed_resource", resource.CreatedAt, resource.LastObservedAt)
}

func (claim VolumeClaim) Validate() error {
	if err := requireIDs(map[string]ID{"volume_claim.id": claim.ID, "volume_claim.environment_id": claim.EnvironmentID}); err != nil {
		return err
	}
	if strings.TrimSpace(claim.ComposeKey) == "" || !validVolumeClass(claim.Class) {
		return errors.New("volume_claim compose_key or class is invalid")
	}
	if claim.Class == VolumeClassEnvironmentOwned && strings.TrimSpace(claim.OwnershipToken) == "" {
		return errors.New("environment-owned volume_claim requires ownership_token")
	}
	if claim.Class != VolumeClassEnvironmentOwned && claim.OwnershipToken != "" {
		return errors.New("non-owned volume_claim cannot have ownership_token")
	}
	return validateTimeRange("volume_claim", claim.CreatedAt, claim.LastObservedAt)
}

func (artifact GeneratedArtifact) Validate() error {
	if err := requireIDs(map[string]ID{"generated_artifact.id": artifact.ID, "generated_artifact.environment_id": artifact.EnvironmentID}); err != nil {
		return err
	}
	if artifact.Kind != GeneratedArtifactKindComposeOverride {
		return errors.New("generated_artifact.kind is invalid")
	}
	if !canonicalAbsolutePath(artifact.Path) {
		return errors.New("generated_artifact.path must be absolute and canonical")
	}
	if len(artifact.ContentDigest) == 0 || artifact.Generation < 0 {
		return errors.New("generated_artifact digest is required and generation must be non-negative")
	}
	return requireTime("generated_artifact.created_at", artifact.CreatedAt)
}

func (receipt HostChangeReceipt) Validate() error {
	if err := requireIDs(map[string]ID{
		"host_change_receipt.id":              receipt.ID,
		"host_change_receipt.installation_id": receipt.InstallationID,
		"host_change_receipt.receipt_id":      receipt.ReceiptID,
	}); err != nil {
		return err
	}
	if !validHostChangeKind(receipt.Kind) || receipt.Generation < 0 || len(receipt.ObservedDigest) == 0 {
		return errors.New("host_change_receipt kind, generation, or observed_digest is invalid")
	}
	return requireTime("host_change_receipt.updated_at", receipt.UpdatedAt)
}

func (tombstone EnvironmentTombstone) Validate() error {
	if err := requireIDs(map[string]ID{
		"environment_tombstone.id":                  tombstone.ID,
		"environment_tombstone.installation_id":     tombstone.InstallationID,
		"environment_tombstone.forget_operation_id": tombstone.ForgetOperationID,
	}); err != nil {
		return err
	}
	if !validSlug(tombstone.ProjectSlug) || !validSlug(tombstone.EnvironmentName) {
		return errors.New("environment_tombstone project_slug and environment_name must use slug syntax")
	}
	if !canonicalAbsolutePath(tombstone.RootPath) || !composeNamePattern.MatchString(tombstone.ComposeProjectName) {
		return errors.New("environment_tombstone root_path or compose_project_name is invalid")
	}
	if len(tombstone.OwnershipDigest) == 0 {
		return errors.New("environment_tombstone.ownership_digest is required")
	}
	return validateTimeRange("environment_tombstone", tombstone.ForgottenAt, tombstone.RetainUntil)
}

func states[T comparable](values ...T) map[T]struct{} {
	result := make(map[T]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}

func requireID(field string, id ID) error {
	if strings.TrimSpace(string(id)) == "" {
		return fmt.Errorf("%s is required", field)
	}
	return nil
}

func requireIDs(fields map[string]ID) error {
	for field, id := range fields {
		if err := requireID(field, id); err != nil {
			return err
		}
	}
	return nil
}

func requireTime(field string, value time.Time) error {
	if value.IsZero() {
		return fmt.Errorf("%s is required", field)
	}
	return nil
}

func validateTimeRange(entity string, start, end time.Time) error {
	if start.IsZero() || end.IsZero() {
		return fmt.Errorf("%s timestamps are required", entity)
	}
	if end.Before(start) {
		return fmt.Errorf("%s end timestamp cannot precede start timestamp", entity)
	}
	return nil
}

func canonicalAbsolutePath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path
}

func validSlug(value string) bool {
	return slugPattern.MatchString(value)
}

func validHostname(value string) bool {
	if len(value) == 0 || len(value) > 253 {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if !hostLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

func validLoopbackPrefix(prefix netip.Prefix) bool {
	return prefix.IsValid() && prefix.Addr().Is4() && prefix.Bits() >= 8 && prefix == prefix.Masked() && netip.MustParsePrefix("127.0.0.0/8").Contains(prefix.Addr())
}

func validLoopbackAddress(address netip.Addr) bool {
	return address.IsValid() && address.Is4() && address.IsLoopback()
}

func validPort(port int) bool {
	return port >= 1 && port <= 65535
}

func validDesiredState(state DesiredState) bool {
	_, ok := states(DesiredStateUp, DesiredStateDown, DesiredStateDeleted)[state]
	return ok
}

func validEnvironmentStatus(status EnvironmentStatus) bool {
	_, ok := states(EnvironmentStatusUnknown, EnvironmentStatusStarting, EnvironmentStatusReady, EnvironmentStatusDegraded, EnvironmentStatusFailed, EnvironmentStatusStopping, EnvironmentStatusStopped)[status]
	return ok
}

func validEndpointStatus(status EndpointStatus) bool {
	_, ok := states(EndpointStatusPending, EndpointStatusAvailable, EndpointStatusUnavailable, EndpointStatusRemoving, EndpointStatusRemoved)[status]
	return ok
}

func validServiceStatus(status ServiceStatus) bool {
	_, ok := states(ServiceStatusUnknown, ServiceStatusStarting, ServiceStatusRunning, ServiceStatusStopped, ServiceStatusFailed, ServiceStatusMissing)[status]
	return ok
}

func validOperationAction(action OperationAction) bool {
	_, ok := states(OperationActionSetup, OperationActionUp, OperationActionDown, OperationActionDownVolumes, OperationActionForget, OperationActionUninstall, OperationActionReconcile)[action]
	return ok
}

func validOperationStatus(status OperationStatus) bool {
	_, ok := states(OperationStatusQueued, OperationStatusRunning, OperationStatusSucceeded, OperationStatusFailed)[status]
	return ok
}

func validManagedResourceKind(kind ManagedResourceKind) bool {
	_, ok := states(
		ManagedResourceKindContainer,
		ManagedResourceKindNetwork,
		ManagedResourceKindVolume,
		ManagedResourceKindGeneratedFile,
		ManagedResourceKindHostsBlock,
		ManagedResourceKindLoopbackAlias,
		ManagedResourceKindHTTPRoute,
		ManagedResourceKindTCPListener,
		ManagedResourceKindServiceRegistration,
		ManagedResourceKindHelperInstallation,
	)[kind]
	return ok
}

func validResourceProvider(provider ResourceProvider) bool {
	_, ok := states(ResourceProviderDocker, ResourceProviderHost, ResourceProviderFilesystem, ResourceProviderGateway, ResourceProviderDaemon)[provider]
	return ok
}

func validVolumeClass(class VolumeClass) bool {
	_, ok := states(VolumeClassEnvironmentOwned, VolumeClassAmbiguous, VolumeClassExternal, VolumeClassBindMount)[class]
	return ok
}

func validHostChangeKind(kind HostChangeKind) bool {
	_, ok := states(HostChangeKindHostsBlock, HostChangeKindLoopbackAlias, HostChangeKindListenerService, HostChangeKindHelper, HostChangeKindServiceRegistration)[kind]
	return ok
}
