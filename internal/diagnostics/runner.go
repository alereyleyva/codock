package diagnostics

import (
	"context"
	"time"
)

type Check interface {
	Name() string
	Run(context.Context) Result
}

type checkFunc struct {
	name string
	run  func(context.Context) Result
}

func CheckFunc(name string, run func(context.Context) Result) Check {
	return checkFunc{name: name, run: run}
}

func (check checkFunc) Name() string {
	return check.name
}

func (check checkFunc) Run(ctx context.Context) Result {
	result := check.run(ctx)
	result.Name = check.name
	return result
}

type Runner struct {
	Checks []Check
	Now    func() time.Time
}

func NewRunner(checks ...Check) *Runner {
	return &Runner{Checks: append([]Check(nil), checks...), Now: time.Now}
}

func (runner *Runner) Run(ctx context.Context) Report {
	report := Report{Status: StatusOK, Checks: make([]Result, 0, len(runner.Checks))}
	now := runner.Now
	if now == nil {
		now = time.Now
	}
	for _, check := range runner.Checks {
		startedAt := now()
		result := check.Run(ctx)
		result.DurationMS = max(0, now().Sub(startedAt).Milliseconds())
		report.Checks = append(report.Checks, result)
		switch result.Status {
		case StatusFailed:
			report.Status = StatusFailed
		case StatusWarning:
			if report.Status == StatusOK {
				report.Status = StatusWarning
			}
		}
	}
	return report
}
