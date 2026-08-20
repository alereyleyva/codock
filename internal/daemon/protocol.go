package daemon

import (
	"encoding/json"
	"errors"
	"io"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/reconcile"
)

const MaxRequestBodyBytes int64 = 64 * 1024

type BuildInfo struct {
	Version     string
	Commit      string
	BuildDate   string
	ProtocolMin int
	ProtocolMax int
}

type HandshakeRequest struct {
	CLIVersion  string `json:"cli_version"`
	ProtocolMin int    `json:"protocol_min"`
	ProtocolMax int    `json:"protocol_max"`
}

type HandshakeResponse struct {
	DaemonVersion    string `json:"daemon_version"`
	ProtocolMin      int    `json:"protocol_min"`
	ProtocolMax      int    `json:"protocol_max"`
	SelectedProtocol int    `json:"selected_protocol"`
	InstallationID   string `json:"installation_id"`
}

type UpRequest struct {
	RequestID    string `json:"request_id"`
	ProjectRoot  string `json:"project_root"`
	ManifestPath string `json:"manifest_path"`
	Environment  string `json:"environment"`
}

type DownRequest struct {
	RequestID     string `json:"request_id"`
	ProjectRoot   string `json:"project_root,omitempty"`
	Project       string `json:"project,omitempty"`
	Environment   string `json:"environment"`
	DeleteVolumes bool   `json:"delete_volumes"`
	Forget        bool   `json:"forget"`
}

type RequestIDRequest struct {
	RequestID string `json:"request_id"`
}

type SetupRequest struct {
	RequestID string `json:"request_id"`
}

type UninstallRequest struct {
	RequestID string `json:"request_id"`
}

type SetupPreviewChange struct {
	Name        string                      `json:"name"`
	Description string                      `json:"description"`
	Privileged  bool                        `json:"privileged"`
	Status      reconcile.SetupChangeStatus `json:"status"`
	Elevation   *reconcile.ElevationRequest `json:"elevation,omitempty"`
}

type SetupPreviewResponse struct {
	Checks  []reconcile.SetupCheck `json:"checks"`
	Changes []SetupPreviewChange   `json:"changes"`
}

type SetupResponse struct {
	Status  reconcile.SetupStatus   `json:"status"`
	Checks  []reconcile.SetupCheck  `json:"checks"`
	Changes []reconcile.SetupChange `json:"changes"`
}

type UninstallResponse struct {
	Status               reconcile.UninstallStatus  `json:"status"`
	Removed              []string                   `json:"removed"`
	ResidualActions      []reconcile.ResidualAction `json:"residual_actions"`
	PreservedProjectData []string                   `json:"preserved_project_data"`
}

type ReconcileRequest struct {
	RequestID     string `json:"request_id"`
	EnvironmentID string `json:"environment_id,omitempty"`
}

type OperationAcceptedResponse struct {
	OperationID      string                 `json:"operation_id"`
	Status           domain.OperationStatus `json:"status"`
	Project          string                 `json:"project,omitempty"`
	Environment      string                 `json:"environment,omitempty"`
	TargetGeneration int64                  `json:"target_generation,omitempty"`
}

type OperationResponse struct {
	ID                 string                 `json:"id"`
	Action             domain.OperationAction `json:"action"`
	Status             domain.OperationStatus `json:"status"`
	Phase              string                 `json:"phase"`
	Project            string                 `json:"project,omitempty"`
	Environment        string                 `json:"environment,omitempty"`
	ComposeProjectName string                 `json:"compose_project_name,omitempty"`
	TargetGeneration   int64                  `json:"target_generation,omitempty"`
	Result             *OperationResult       `json:"result"`
	Problem            *domain.Problem        `json:"problem"`
}

type OperationResult struct {
	EnvironmentStatus   domain.EnvironmentStatus `json:"environment_status"`
	Endpoints           []EndpointResponse       `json:"endpoints"`
	PreservedVolumes    []string                 `json:"preserved_volumes"`
	DeletedVolumes      []string                 `json:"deleted_volumes"`
	RemovedResources    []string                 `json:"removed_resources"`
	AllocationsRetained bool                     `json:"allocations_retained"`
	Forgotten           bool                     `json:"forgotten"`
	Setup               *SetupResponse           `json:"setup,omitempty"`
	Uninstall           *UninstallResponse       `json:"uninstall,omitempty"`
}

type EndpointResponse struct {
	Name    string                `json:"name"`
	Service string                `json:"service"`
	Kind    domain.EndpointKind   `json:"kind"`
	Status  domain.EndpointStatus `json:"status"`
	Host    string                `json:"host"`
	Port    int                   `json:"port"`
	Scheme  string                `json:"scheme,omitempty"`
	Problem *domain.Problem       `json:"problem"`
}

type EnvironmentListResponse struct {
	Environments []EnvironmentResponse `json:"environments"`
}

type EnvironmentResponse struct {
	ID                 string                   `json:"id,omitempty"`
	Project            string                   `json:"project"`
	Environment        string                   `json:"environment"`
	ComposeProjectName string                   `json:"compose_project_name"`
	Status             domain.EnvironmentStatus `json:"status"`
	Services           []ServiceResponse        `json:"services"`
}

type ServiceResponse struct {
	Name      string               `json:"name"`
	Status    domain.ServiceStatus `json:"status"`
	Endpoints []EndpointResponse   `json:"endpoints"`
}

type DiagnosticStatus string

const (
	DiagnosticStatusOK      DiagnosticStatus = "ok"
	DiagnosticStatusWarning DiagnosticStatus = "warning"
	DiagnosticStatusFailed  DiagnosticStatus = "failed"
)

type DoctorResponse struct {
	Status DiagnosticStatus  `json:"status"`
	Checks []DiagnosticCheck `json:"checks"`
}

type DiagnosticCheck struct {
	Name        string           `json:"name"`
	Status      DiagnosticStatus `json:"status"`
	Resource    string           `json:"resource,omitempty"`
	Impact      string           `json:"impact,omitempty"`
	Message     string           `json:"message"`
	Remediation string           `json:"remediation,omitempty"`
	Confidence  string           `json:"confidence,omitempty"`
	DurationMS  int64            `json:"duration_ms"`
}

type ErrorEnvelope struct {
	Error domain.Problem `json:"error"`
}

func DecodeStrict(reader io.Reader, value any) error {
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("request body must contain exactly one JSON value")
		}
		return err
	}
	return nil
}
