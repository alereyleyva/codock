package domain

func AggregateEnvironmentStatus(services []Service, endpoints []Endpoint) EnvironmentStatus {
	availableEndpoints := 0
	allEndpointsAvailable := len(endpoints) > 0
	for _, endpoint := range endpoints {
		if endpoint.Status == EndpointStatusAvailable {
			availableEndpoints++
			continue
		}
		allEndpointsAvailable = false
	}
	if availableEndpoints == 0 {
		return EnvironmentStatusFailed
	}
	allRequestedServicesRunning := true
	for _, service := range services {
		if service.Requested && service.Status != ServiceStatusRunning {
			allRequestedServicesRunning = false
			break
		}
	}
	if allRequestedServicesRunning && allEndpointsAvailable {
		return EnvironmentStatusReady
	}
	return EnvironmentStatusDegraded
}
