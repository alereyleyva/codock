package diagnostics

import (
	"context"
	"sync"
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
	now := runner.Now
	if now == nil {
		now = time.Now
	}
	var clockMu sync.Mutex
	readTime := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now()
	}
	results := make([]Result, len(runner.Checks))
	var wait sync.WaitGroup
	for index, check := range runner.Checks {
		wait.Add(1)
		go func() {
			defer wait.Done()
			startedAt := readTime()
			result := check.Run(ctx)
			result.DurationMS = max(0, readTime().Sub(startedAt).Milliseconds())
			results[index] = result
		}()
	}
	wait.Wait()

	report := Report{Status: StatusOK, Checks: results}
	for _, result := range results {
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
