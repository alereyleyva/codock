package state

import (
	"context"
	"database/sql"

	"github.com/alereyleyva/codock/internal/domain"
	"github.com/alereyleyva/codock/internal/logging"
)

type EnvironmentReadModel struct {
	ID                 domain.ID
	Project            string
	Environment        string
	ComposeProjectName string
	Status             domain.EnvironmentStatus
	Services           []ServiceReadModel
}

type ServiceReadModel struct {
	Name      string
	Status    domain.ServiceStatus
	Endpoints []EndpointReadModel
}

type EndpointReadModel struct {
	Name          string
	Service       string
	Kind          domain.EndpointKind
	Status        domain.EndpointStatus
	Host          string
	Port          int
	Scheme        string
	ReasonCode    domain.ErrorCode
	ReasonMessage string
}

func (store *Store) ListEnvironmentReadModels(ctx context.Context, project, environment string) ([]EnvironmentReadModel, error) {
	query := `
		SELECT e.id, p.slug, e.name, e.compose_project_name, e.status,
		       s.name, s.status,
		       ep.logical_name, ep.service_name, ep.kind, ep.status, ep.hostname, ep.public_port, ep.scheme, ep.reason_code, ep.reason_message
		FROM environments e
		JOIN projects p ON p.id = e.project_id
		LEFT JOIN services s ON s.environment_id = e.id
		LEFT JOIN endpoints ep ON ep.environment_id = e.id AND ep.service_name = s.name
		WHERE (? = '' OR p.slug = ?)
		  AND (? = '' OR e.name = ?)
		ORDER BY p.slug, e.name, s.name, ep.logical_name`
	var rows *sql.Rows
	var err error
	if store.tx != nil {
		rows, err = store.tx.QueryContext(ctx, query, project, project, environment, environment)
	} else {
		rows, err = store.db.QueryContext(ctx, query, project, project, environment, environment)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	models := make([]EnvironmentReadModel, 0)
	for rows.Next() {
		var environmentID domain.ID
		var projectName, environmentName, composeProjectName string
		var environmentStatus domain.EnvironmentStatus
		var serviceName, serviceStatus sql.NullString
		var endpointName, endpointService, endpointKind, endpointStatus, endpointHost sql.NullString
		var endpointPort sql.NullInt64
		var endpointScheme, reasonCode, reasonMessage sql.NullString
		if err := rows.Scan(
			&environmentID, &projectName, &environmentName, &composeProjectName, &environmentStatus,
			&serviceName, &serviceStatus,
			&endpointName, &endpointService, &endpointKind, &endpointStatus, &endpointHost, &endpointPort, &endpointScheme, &reasonCode, &reasonMessage,
		); err != nil {
			return nil, err
		}
		if len(models) == 0 || models[len(models)-1].ID != environmentID {
			models = append(models, EnvironmentReadModel{
				ID: environmentID, Project: projectName, Environment: environmentName,
				ComposeProjectName: composeProjectName, Status: environmentStatus, Services: []ServiceReadModel{},
			})
		}
		currentEnvironment := &models[len(models)-1]
		if !serviceName.Valid {
			continue
		}
		if len(currentEnvironment.Services) == 0 || currentEnvironment.Services[len(currentEnvironment.Services)-1].Name != serviceName.String {
			currentEnvironment.Services = append(currentEnvironment.Services, ServiceReadModel{
				Name: serviceName.String, Status: domain.ServiceStatus(serviceStatus.String), Endpoints: []EndpointReadModel{},
			})
		}
		if endpointName.Valid {
			currentService := &currentEnvironment.Services[len(currentEnvironment.Services)-1]
			currentService.Endpoints = append(currentService.Endpoints, EndpointReadModel{
				Name: endpointName.String, Service: endpointService.String, Kind: domain.EndpointKind(endpointKind.String),
				Status: domain.EndpointStatus(endpointStatus.String), Host: endpointHost.String, Port: int(endpointPort.Int64),
				Scheme: endpointScheme.String, ReasonCode: domain.ErrorCode(reasonCode.String), ReasonMessage: logging.Redact(reasonMessage.String),
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return models, nil
}

func (store *Store) EndpointReadModel(ctx context.Context, environmentID domain.ID, endpointName string) (EndpointReadModel, error) {
	var endpoint EndpointReadModel
	var scheme, reasonCode, reasonMessage sql.NullString
	err := store.queryRow(ctx, `
		SELECT logical_name, service_name, kind, status, hostname, public_port, scheme, reason_code, reason_message
		FROM endpoints
		WHERE environment_id = ? AND logical_name = ?`, environmentID, endpointName).Scan(
		&endpoint.Name, &endpoint.Service, &endpoint.Kind, &endpoint.Status, &endpoint.Host, &endpoint.Port, &scheme, &reasonCode, &reasonMessage,
	)
	if err != nil {
		return EndpointReadModel{}, err
	}
	endpoint.Scheme = scheme.String
	endpoint.ReasonCode = domain.ErrorCode(reasonCode.String)
	endpoint.ReasonMessage = logging.Redact(reasonMessage.String)
	return endpoint, nil
}
