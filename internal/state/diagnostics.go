package state

import (
	"context"
	"database/sql"

	"github.com/alereyleyva/codock/internal/domain"
)

type DiagnosticEnvironment struct {
	ProjectRoot  string
	Project      string
	Environment  string
	DesiredState domain.DesiredState
	Status       domain.EnvironmentStatus
	Endpoints    []DiagnosticEndpoint
}

type DiagnosticEndpoint struct {
	Name          string
	Host          string
	Port          int
	Status        domain.EndpointStatus
	ReasonCode    domain.ErrorCode
	ReasonMessage string
}

func (store *Store) DiagnosticEnvironments(ctx context.Context) ([]DiagnosticEnvironment, error) {
	rows, err := store.query(ctx, `
		SELECT p.root_path, p.slug, e.name, e.desired_state, e.status,
		       ep.logical_name, ep.hostname, ep.public_port, ep.status, ep.reason_code, ep.reason_message
		FROM environments e
		JOIN projects p ON p.id = e.project_id
		LEFT JOIN endpoints ep ON ep.environment_id = e.id
		WHERE e.desired_state != ?
		ORDER BY p.slug, e.name, ep.logical_name`, domain.DesiredStateDeleted)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	environments := make([]DiagnosticEnvironment, 0)
	for rows.Next() {
		var current DiagnosticEnvironment
		var endpointName, endpointHost, endpointStatus, reasonCode, reasonMessage sql.NullString
		var endpointPort sql.NullInt64
		if err := rows.Scan(&current.ProjectRoot, &current.Project, &current.Environment, &current.DesiredState, &current.Status, &endpointName, &endpointHost, &endpointPort, &endpointStatus, &reasonCode, &reasonMessage); err != nil {
			return nil, err
		}
		if len(environments) == 0 || environments[len(environments)-1].Project != current.Project || environments[len(environments)-1].Environment != current.Environment {
			current.Endpoints = []DiagnosticEndpoint{}
			environments = append(environments, current)
		}
		if endpointName.Valid {
			environments[len(environments)-1].Endpoints = append(environments[len(environments)-1].Endpoints, DiagnosticEndpoint{
				Name: endpointName.String, Host: endpointHost.String, Port: int(endpointPort.Int64), Status: domain.EndpointStatus(endpointStatus.String),
				ReasonCode: domain.ErrorCode(reasonCode.String), ReasonMessage: reasonMessage.String,
			})
		}
	}
	return environments, rows.Err()
}
