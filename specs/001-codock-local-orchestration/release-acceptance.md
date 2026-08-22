# Release Acceptance

**Assessment date**: 2026-08-22

**Release outcome**: BLOCKED

This checklist applies the [SC-001 through SC-012 measurement protocols](spec.md#measurable-outcomes) to recorded evidence only.
`PASS` means the exact protocol and threshold are complete.
`FAIL` means the complete protocol ran and missed its threshold.
`BLOCKED` means required evidence, host capability, release-target coverage, or participants are missing.
Injected-host, skipped, and partial runs are supporting evidence, not substitutes for the required protocol.
SC-007 accepts a verified container resource envelope because its protocol specifies CPU, memory, storage, fixture size, trial count, and command latency rather than a particular machine model.

No criterion has a completed protocol that missed its threshold, so none is marked `FAIL`.
The checklist is complete even though release approval is blocked.

## Summary

| Criterion | Status | Blocking reason |
|---|---|---|
| SC-001 | BLOCKED | The eight-endpoint run used injected listeners instead of helper-managed addresses and port 80. |
| SC-002 | BLOCKED | Its required same acceptance run is not complete on the real host path. |
| SC-003 | BLOCKED | The 20 runs used the injected host adapter rather than the release host path. |
| SC-004 | BLOCKED | Canonical-port tests and project-isolation tests are separate; helper-provisioned same-port project endpoints have not run. |
| SC-005 | BLOCKED | All three recovery cases reached 20 trials, and Linux Docker restart passed through the installed path; the complete recovery set has not passed on every release target. |
| SC-006 | BLOCKED | The ten-participant protocol has not run. |
| SC-007 | PASS | All 100 trials for each command passed with a four-logical-CPU cpuset and quota, `GOMAXPROCS=4`, an 8-GiB hard memory limit, and SSD-backed storage. |
| SC-008 | BLOCKED | Automated scripts passed, but the required ten-participant result has not been collected. |
| SC-009 | BLOCKED | No external peer with a successful LAN positive control has tested the real managed host path. |
| SC-010 | BLOCKED | The 20 deletion trials passed, but complete real-host shutdown and uninstall preservation evidence is missing. |
| SC-011 | BLOCKED | No release-matrix row has passed the complete package and host path. |
| SC-012 | BLOCKED | The ten-participant alternating-order comparison has not run. |

## Evidence

### SC-001: BLOCKED

- Automated evidence: [`TestTwoConflictingProjectsExposeEightStableEndpointsWithoutSourceMutation`](../../test/e2e/multi_project_test.go#L16) checks two real Compose projects, eight responses, and isolation.
- Host evidence: [T041 passed on macOS arm64 with OrbStack and an injected host adapter](runtime-validation.md#2026-08-18-us1-vertical-slice). The adapter replaced helper-managed aliases and the privileged port 80 listener, so it did not exercise the exact public endpoint path.
- Human evidence: Not required by SC-001.
- Decision: `BLOCKED` until all eight reported endpoints are exercised through the installed helper, resolver, and canonical listeners on a release host.

### SC-002: BLOCKED

- Automated evidence: [`TestTwoConflictingProjectsExposeEightStableEndpointsWithoutSourceMutation`](../../test/e2e/multi_project_test.go#L16) hashes every fixture file before startup, checks the hashes afterward, and validates the stable endpoint surface.
- Host evidence: [T041 recorded unchanged source checksums and canonical-only operation output](runtime-validation.md#2026-08-18-us1-vertical-slice), but the same run used injected host listeners. [The initial OrbStack validation](runtime-validation.md#results) also recorded unchanged source files and distinct Docker-assigned loopback ports.
- Human evidence: Not required by SC-002.
- Decision: `BLOCKED` because SC-002 requires the same exact acceptance run as SC-001, which remains incomplete on the real host path.

### SC-003: BLOCKED

- Automated evidence: [`TestMainAndFeatureEnvironmentIsolationAndConcurrency`](../../test/e2e/multi_environment_test.go#L16) starts `main` and `feature-auth` concurrently and checks hostnames, Compose resources, PostgreSQL data, and Redis data.
- Host evidence: [T079 completed 20 of 20 Docker-backed trials](runtime-validation.md#2026-08-18-us2-parallel-environments), but the section states that this is OrbStack and injected-host evidence only.
- Human evidence: Not required by SC-003.
- Decision: `BLOCKED` until the 20-run acceptance protocol exercises the installed resolver and helper-managed listeners rather than the injected adapter.

### SC-004: BLOCKED

- Automated evidence: [`TestTCPProxyIsolatesPostgreSQLOnCanonicalPort`](../../test/integration/tcp_proxy_test.go#L147) and [`TestTCPProxyIsolatesRedisOnCanonicalPort`](../../test/integration/tcp_proxy_test.go#L181) check isolated data through two listeners on ports 5432 and 6379. [`TestTwoConflictingProjectsExposeEightStableEndpointsWithoutSourceMutation`](../../test/e2e/multi_project_test.go#L16) separately checks two real Compose projects through injected listeners.
- Host evidence: [T032 passed real PostgreSQL and Redis forwarding](runtime-validation.md#2026-08-18-us1-spike-run), and [T041 passed project isolation with an injected host adapter](runtime-validation.md#2026-08-18-us1-vertical-slice). The [remaining gates](runtime-validation.md#remaining-gates) explicitly require same-port isolation through helper-provisioned addresses.
- Human evidence: Not required by SC-004.
- Decision: `BLOCKED` because no recorded run combines two prepared projects, both canonical ports, stable names, helper-provisioned addresses, and simultaneous data-isolation checks.

### SC-005: BLOCKED

- Automated evidence: [`TestContainerRestartRebindsStableEndpointsWithinThirtySeconds`](../../test/e2e/recovery_test.go#L20), [`TestDaemonRestartRestoresRoutesListenersAndStatusesWithinThirtySeconds`](../../test/e2e/recovery_test.go#L60), and the gated [`TestDockerRestartRestoresStableEndpointsWithinThirtySeconds`](../../test/e2e/recovery_test.go#L108) implement the three recovery cases.
- Host evidence: [The recovery run](runtime-validation.md#2026-08-19-us4-recovery-and-interruption-slice) records service recreation at 20 of 20. [The quickstart run](runtime-validation.md#2026-08-20-t154-quickstart-run) records 20 Codock restarts with injected host listeners. [The native Linux Docker restart run](runtime-validation.md#2026-08-21-native-linux-docker-restart-run) records 20 real Docker daemon restarts first with injected listeners and then through the installed source-development helper, resolver, and listeners. Other release targets and the full installed recovery set remain open.
- Human evidence: Not required by SC-005.
- Decision: `BLOCKED` until the same 20-trial recovery set passes through the installed host path on every release target with all prerequisites verified before each trial.

### SC-006: BLOCKED

- Automated evidence: None can satisfy this participant criterion.
- Host evidence: No fully supported host is available; [the release support matrix has no supported row](../../docs/release-support.md#validation-status).
- Human evidence: None. [T155 remains open](tasks.md#phase-9-polish-and-cross-cutting-concerns), and the required `usability-validation.md` result does not exist.
- Decision: `BLOCKED` until at least 9 of 10 eligible first-time participants complete the protocol in under 10 minutes on a supported prepared host.

### SC-007: PASS

- Automated evidence: [`TestCommandFixtureHasTenActiveEnvironmentsAndOneHundredEndpoints`](../../test/performance/commands_test.go#L46) verifies the fixture size, and [`TestCommandLatencyDistributions`](../../test/performance/commands_test.go#L69) runs 100 process-level trials for each command and enforces at least 95 under two seconds.
- Host evidence: [The constrained rerun](runtime-validation.md#2026-08-20-t150-constrained-command-performance) passed all 300 trials in one Linux arm64 OrbStack container confined to VM logical CPUs 0-3, with a four-CPU aggregate quota, `GOMAXPROCS=4`, an 8-GiB hard memory limit, no swap, and an SSD-backed bind mount. The physical macOS host had 14 logical CPUs and 24 GB RAM, so this is constrained evidence rather than a physical four-core machine.
- Human evidence: Not required by SC-007.
- Decision: `PASS`. The verified container constraints match the SC-007 resource envelope, and each command returned complete output under two seconds in 100 of 100 trials.

### SC-008: BLOCKED

- Automated evidence: [`TestSC008ScriptedFirstUserFailures`](../../test/e2e/diagnostics_test.go#L16) checks all five scripted failures for the required resource and remediation.
- Host evidence: [T118 and T127 passed as automated evidence](runtime-validation.md#2026-08-19-us5-diagnostics-slice). The record explicitly says this is not the required participant result.
- Human evidence: None. [T155 remains open](tasks.md#phase-9-polish-and-cross-cutting-concerns), and no participant results have been recorded.
- Decision: `BLOCKED` until at least 9 of the 10 SC-006 participants identify the resource and next action in at least four of five scenarios.

### SC-009: BLOCKED

- Automated evidence: [`TestExternalDockerPeerCannotReachLocalOnlyEndpoints`](../../test/e2e/local_only_test.go#L13) checks HTTP, PostgreSQL, and Redis through injected listeners. [`TestSecuritySpikeExternalDockerPeerCannotReachLoopbackListener`](../../test/integration/security_spike_test.go#L20) requires a reachable wildcard listener as its positive control before accepting peer-refusal evidence.
- Host evidence: [T042 passed against an OrbStack container but is not physical-LAN release evidence](runtime-validation.md#2026-08-18-us1-vertical-slice). [T129 skipped the isolation assertion](runtime-validation.md#2026-08-20-us6-adoption-and-uninstall-slice) because the peer could not reach the positive-control listener.
- Human evidence: Not required by SC-009.
- Decision: `BLOCKED` until a separate physical peer or Linux network namespace can reach a positive control and cannot reach any real managed endpoint through the host LAN address.

### SC-010: BLOCKED

- Automated evidence: [`TestOwnedVolumeDeletionSafetyTwentyTrials`](../../test/e2e/volume_safety_test.go#L24) checks exact owned-volume deletion and preservation of ambiguous, external, bind-mounted, and replacement data for 20 trials. [`TestComposeDownPreservesNamedVolumeByDefault`](../../test/integration/down_test.go#L20), [`TestDownIsIsolatedAndRetainsEndpointAllocationAndData`](../../test/e2e/down_isolation_test.go#L15), and [`TestInterruptedUninstallPreservesModifiedArtifactsAndProjectData`](../../test/e2e/uninstall_test.go#L51) cover parts of shutdown and removal preservation.
- Host evidence: [The 20 current-host volume-safety trials passed](runtime-validation.md#2026-08-19-us4-volume-safety-slice). [Down and forget used real Compose with injected host operations](runtime-validation.md#2026-08-19-us4-down-and-forget-slice). The [native Ubuntu arm64 run](runtime-validation.md#2026-08-20-native-linux-source-development-run) and [macOS arm64 source-development run](runtime-validation.md#2026-08-20-macos-source-development-run) completed receipt-verified uninstall, repeated uninstall, and the ordinary Compose escape hatch with real host operations, but they did not cover every SC-010 data class.
- Human evidence: Not required by SC-010.
- Decision: `BLOCKED` until one complete real-host protocol verifies normal shutdown and installed Codock removal while preserving every listed data and unrelated-resource class. The explicit deletion half has passing 20-trial evidence.

### SC-011: BLOCKED

- Automated evidence: The relevant suites exist, but cross-compilation and per-platform tests do not establish host support. [T148 remains open](tasks.md#phase-8-user-story-6---adopt-codock-without-surrendering-project-control-priority-p6).
- Host evidence: [The release matrix](../../docs/release-support.md#validation-status) has partial macOS arm64 and Ubuntu 24.04 arm64 rows but no supported rows. [Runtime validation](runtime-validation.md#2026-08-22-release-package-validation) records a complete Debian package install, setup, data-plane, Codock uninstall, and package-removal lifecycle on Ubuntu 24.04 arm64. Docker Desktop, rootless Docker, signed macOS packages, package-installed recovery counts, and the other Linux rows remain untested.
- Human evidence: Not required by SC-011.
- Decision: `BLOCKED` until SC-001 through SC-005, SC-009 through SC-010, and User Story 6 scenarios 1-13 pass on every matrix combination selected for the release.

### SC-012: BLOCKED

- Automated evidence: None can establish participant preference or unassisted completion of the comparison task.
- Host evidence: No supported prepared host has run this protocol; [the release support matrix has no supported row](../../docs/release-support.md#validation-status).
- Human evidence: None. [T155 remains open](tasks.md#phase-9-polish-and-cross-cutting-concerns), and the alternating-order results have not been recorded.
- Decision: `BLOCKED` until at least 8 of the 10 SC-006 participants prefer stable names and complete both simultaneous-project connection tasks without assistance.

## Release Gates

Release approval remains blocked by signed package validation, installed-path recovery trials, external-peer positive-control testing, the complete release-target matrix, the complete SC-010 data-preservation protocol, and participant protocols.
The source dependency scan passed with zero reachable vulnerabilities on 2026-08-22; credentialed package signing and artifact scanning remain open.
These gaps agree with the [runtime remaining gates](runtime-validation.md#remaining-gates), the open validation tasks in [`tasks.md`](tasks.md), and the [release support matrix](../../docs/release-support.md#validation-status).
