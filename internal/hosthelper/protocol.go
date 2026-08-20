package hosthelper

import (
	"encoding/json"
	"errors"
	"io"

	"github.com/alereyleyva/codock/internal/domain"
)

const MaxRequestBodyBytes int64 = 64 * 1024

const (
	ErrorCodeStaleGeneration       domain.ErrorCode = "stale_generation"
	ErrorCodeGenerationConflict    domain.ErrorCode = "generation_conflict"
	ErrorCodeHostsExternalConflict domain.ErrorCode = "hosts_external_conflict"
	ErrorCodeHostsMalformed        domain.ErrorCode = "hosts_malformed"
	ErrorCodeListenerNotAuthorized domain.ErrorCode = "listener_not_authorized"
)

type Transport string

const TransportTCP Transport = "tcp"

type ListenerPurpose string

const (
	ListenerPurposeHTTPGateway ListenerPurpose = "http_gateway"
	ListenerPurposeTCPEndpoint ListenerPurpose = "tcp_endpoint"
)

type HostRecord struct {
	Address    string    `json:"address"`
	Hostname   string    `json:"hostname"`
	ListenerID string    `json:"listener_id,omitempty"`
	PublicPort int       `json:"public_port,omitempty"`
	Transport  Transport `json:"transport,omitempty"`
}

type HostsRequest struct {
	InstallationID string       `json:"installation_id"`
	Generation     int64        `json:"generation"`
	Records        []HostRecord `json:"records"`
}

type LoopbackRequest struct {
	InstallationID string   `json:"installation_id"`
	Generation     int64    `json:"generation"`
	Addresses      []string `json:"addresses"`
}

type ListenerRequest struct {
	InstallationID string          `json:"installation_id"`
	Generation     int64           `json:"generation"`
	ListenerID     string          `json:"listener_id"`
	Purpose        ListenerPurpose `json:"purpose"`
	Address        string          `json:"address"`
	Port           int             `json:"port"`
	Transport      Transport       `json:"transport"`
	Hostname       string          `json:"hostname,omitempty"`
}

type ReconcileResponse struct {
	ReceiptID     string `json:"receipt_id"`
	Generation    int64  `json:"generation"`
	Changed       bool   `json:"changed"`
	ContentDigest string `json:"content_digest"`
}

type ListenerResponse struct {
	ListenerID string    `json:"listener_id"`
	Address    string    `json:"address"`
	Port       int       `json:"port"`
	Transport  Transport `json:"transport"`
	ReceiptID  string    `json:"receipt_id"`
}

type UninstallRequest struct {
	Generation int64 `json:"generation"`
}

type InstallationGenerations struct {
	Hosts    int64 `json:"hosts"`
	Loopback int64 `json:"loopback"`
}

type InstallationInspection struct {
	HelperVersion      string                  `json:"helper_version"`
	ProtocolVersion    int                     `json:"protocol_version"`
	InstallMode        InstallMode             `json:"install_mode"`
	AuthorizedUID      int                     `json:"authorized_uid"`
	LoopbackCIDR       string                  `json:"loopback_cidr"`
	CurrentGenerations InstallationGenerations `json:"current_generations"`
}

type ErrorEnvelope struct {
	Error domain.Problem `json:"error"`
}

func decodeStrict(reader io.Reader, value any) error {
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
