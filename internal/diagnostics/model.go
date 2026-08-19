package diagnostics

type Status string

const (
	StatusOK      Status = "ok"
	StatusWarning Status = "warning"
	StatusFailed  Status = "failed"
)

type Confidence string

const (
	ConfidenceConfirmed Confidence = "confirmed"
	ConfidenceLikely    Confidence = "likely"
	ConfidenceSuspected Confidence = "suspected"
	ConfidenceUnknown   Confidence = "unknown"
)

type Result struct {
	Name        string     `json:"name"`
	Status      Status     `json:"status"`
	Resource    string     `json:"resource,omitempty"`
	Impact      string     `json:"impact,omitempty"`
	Message     string     `json:"message"`
	Remediation string     `json:"remediation,omitempty"`
	Confidence  Confidence `json:"confidence,omitempty"`
	DurationMS  int64      `json:"duration_ms"`
}

type Report struct {
	Status Status   `json:"status"`
	Checks []Result `json:"checks"`
}

func OK(name, resource, message string) Result {
	return Result{Name: name, Status: StatusOK, Resource: resource, Message: message}
}

func Warning(name, resource, impact, remediation string, confidence Confidence) Result {
	return Result{Name: name, Status: StatusWarning, Resource: resource, Impact: impact, Message: impact, Remediation: remediation, Confidence: confidence}
}

func Failed(name, resource, impact, message, remediation string) Result {
	return Result{Name: name, Status: StatusFailed, Resource: resource, Impact: impact, Message: message, Remediation: remediation}
}
