package reconcile

import "github.com/alereyleyva/codock/internal/domain"

func AggregateStatus(services []domain.Service, endpoints []domain.Endpoint, failures map[domain.ID]error) (domain.EnvironmentStatus, []domain.Endpoint) {
	result := append([]domain.Endpoint(nil), endpoints...)
	for index := range result {
		if failures[result[index].ID] == nil {
			result[index].Status = domain.EndpointStatusAvailable
			result[index].ReasonCode = ""
			result[index].ReasonMessage = ""
			continue
		}
		result[index].Status = domain.EndpointStatusUnavailable
		result[index].ReasonCode = domain.ErrorCodeCapabilityUnavailable
		result[index].ReasonMessage = "The endpoint did not pass its local reachability check."
	}
	return domain.AggregateEnvironmentStatus(services, result), result
}
