package postgres

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"github.com/radiation/coyote-ci/backend/internal/domain"
	"github.com/radiation/coyote-ci/backend/internal/repository"
)

func TestBindWorkloadTransaction(t *testing.T) {
	identity := repository.WorkloadBinding{Namespace: "ci", JobUID: "job", PodUID: "pod"}
	for _, scenario := range []string{"register", "adopt", "wrong owner", "unbound stale", "unique conflict", "gap", "terminal", "query error", "binding error", "insert error"} {
		t.Run(scenario, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			mock.ExpectBegin()
			expires := time.Now().Add(time.Minute)
			if scenario == "gap" {
				expires = time.Now().Add(-time.Minute)
			}
			state := "running"
			if scenario == "terminal" {
				state = "success"
			}
			jobQuery := mock.ExpectQuery("SELECT status, claim_token, claim_expires_at .* FOR UPDATE").WithArgs("execution")
			if scenario == "query error" {
				jobQuery.WillReturnError(sql.ErrNoRows)
			} else {
				jobQuery.WillReturnRows(sqlmock.NewRows([]string{"status", "claim", "expiry"}).AddRow(state, "current", expires))
				rows := sqlmock.NewRows([]string{"namespace", "job_uid", "pod_uid"})
				switch scenario {
				case "adopt", "gap":
					rows.AddRow("ci", "job", "pod")
				case "wrong owner":
					rows.AddRow("ci", "recreated", "pod")
				}
				query := mock.ExpectQuery("SELECT namespace, job_uid, pod_uid")
				if scenario == "binding error" {
					query.WillReturnError(errors.New("unavailable"))
				} else {
					query.WillReturnRows(rows)
				}
			}
			if scenario == "register" || scenario == "unique conflict" || scenario == "insert error" {
				insert := mock.ExpectExec("INSERT INTO execution_workload_bindings").WithArgs("execution", "ci", "job", "pod")
				switch scenario {
				case "register":
					insert.WillReturnResult(sqlmock.NewResult(0, 1))
				case "unique conflict":
					insert.WillReturnResult(sqlmock.NewResult(0, 0))
				default:
					insert.WillReturnError(errors.New("unavailable"))
				}
			}
			ok := scenario == "register" || scenario == "adopt"
			if ok {
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			launch := domain.ExecutionJobClaimDigest("current")
			if scenario == "adopt" || scenario == "unbound stale" {
				launch = "old"
			}
			got, bindErr := NewExecutionJobRepository(db).BindWorkload(t.Context(), "execution", identity, launch)
			if ok != (bindErr == nil) || ok && got != domain.ExecutionJobClaimDigest("current") {
				t.Fatal(got, bindErr)
			}
			if scenario == "gap" && !errors.Is(bindErr, repository.ErrWorkloadLeaseTransition) {
				t.Fatal(bindErr)
			}
			if mockErr := mock.ExpectationsWereMet(); mockErr != nil {
				t.Fatal(mockErr)
			}
		})
	}
}

func TestExecutionJobRepository_CreateAndLookup(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sql mock: %v", err)
	}

	repo := NewExecutionJobRepository(db)
	now := time.Now().UTC()
	timeout := 30

	mock.ExpectBegin()
	mock.ExpectQuery("INSERT INTO build_jobs").WillReturnRows(
		sqlmock.NewRows(executionJobMockColumns).
			AddRow("job-1", "build-1", "step-1", nil, nil, "[]", "test", 0, 1, nil, nil, "queued", nil, "golang:1.24", ".", `["sh","-c","go test ./..."]`, `{"A":"1"}`, timeout, ".coyote/pipeline.yml", ".", "https://github.com/acme/repo.git", "abc123", "main", nil, nil, 1, "digest", `{"version":1}`, nil, nil, nil, now, nil, nil, nil, nil, nil, `[]`),
	)
	mock.ExpectCommit()

	created, err := repo.CreateJobsForBuild(context.Background(), []domain.ExecutionJob{{
		ID:               "job-1",
		BuildID:          "build-1",
		StepID:           "step-1",
		Name:             "test",
		StepIndex:        0,
		Status:           domain.ExecutionJobStatusQueued,
		Image:            "golang:1.24",
		WorkingDir:       ".",
		Command:          []string{"sh", "-c", "go test ./..."},
		Environment:      map[string]string{"A": "1"},
		TimeoutSeconds:   &timeout,
		SpecVersion:      1,
		ResolvedSpecJSON: `{"version":1}`,
		CreatedAt:        now,
		Source: domain.SourceSnapshotRef{
			RepositoryURL: "https://github.com/acme/repo.git",
			CommitSHA:     "abc123",
			RefName:       stringPtr("main"),
		},
	}})
	if err != nil {
		t.Fatalf("create jobs failed: %v", err)
	}
	if len(created) != 1 {
		t.Fatalf("expected one created job, got %d", len(created))
	}

	mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE step_id = \$1`).WithArgs("step-1").WillReturnRows(
		sqlmock.NewRows(executionJobMockColumns).
			AddRow("job-1", "build-1", "step-1", nil, nil, "[]", "test", 0, 1, nil, nil, "queued", nil, "golang:1.24", ".", `["sh","-c","go test ./..."]`, `{"A":"1"}`, timeout, ".coyote/pipeline.yml", ".", "https://github.com/acme/repo.git", "abc123", "main", nil, nil, 1, "digest", `{"version":1}`, nil, nil, nil, now, nil, nil, nil, nil, nil, `[]`),
	)

	job, err := repo.GetJobByStepID(context.Background(), "step-1")
	if err != nil {
		t.Fatalf("get by step failed: %v", err)
	}
	if job.Source.CommitSHA != "abc123" {
		t.Fatalf("expected commit sha abc123, got %q", job.Source.CommitSHA)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestExecutionJobRepository_RenewAndComplete(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sql mock: %v", err)
	}

	repo := NewExecutionJobRepository(db)
	now := time.Now().UTC()
	lease := now.Add(time.Minute)
	finished := now.Add(2 * time.Minute)

	mock.ExpectQuery(`UPDATE build_jobs\s+SET claim_expires_at`).WithArgs("job-1", "claim-1", lease).WillReturnRows(
		sqlmock.NewRows(executionJobMockColumns).
			AddRow("job-1", "build-1", "step-1", nil, nil, "[]", "test", 0, 1, nil, nil, "running", nil, "golang:1.24", ".", `["sh","-c","go test ./..."]`, `{"A":"1"}`, nil, nil, nil, "https://github.com/acme/repo.git", "abc123", nil, nil, nil, 1, nil, `{}`, "claim-1", "worker-1", lease, now, now, nil, nil, nil, nil, `[]`),
	)

	_, outcome, err := repo.RenewJobLease(context.Background(), "job-1", "claim-1", lease)
	if err != nil {
		t.Fatalf("renew failed: %v", err)
	}
	if outcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed outcome, got %q", outcome)
	}

	mock.ExpectQuery(`UPDATE build_jobs\s+SET status = \$3`).WithArgs("job-1", "claim-1", "success", finished, nil, nil, 0, `[]`).WillReturnRows(
		sqlmock.NewRows(executionJobMockColumns).
			AddRow("job-1", "build-1", "step-1", nil, nil, "[]", "test", 0, 1, nil, nil, "success", nil, "golang:1.24", ".", `["sh","-c","go test ./..."]`, `{"A":"1"}`, nil, nil, nil, "https://github.com/acme/repo.git", "abc123", nil, nil, nil, 1, nil, `{}`, nil, nil, nil, now, now, finished, nil, nil, 0, `[]`),
	)

	_, outcome, err = repo.CompleteJobSuccess(context.Background(), "job-1", "claim-1", finished, 0, nil)
	if err != nil {
		t.Fatalf("complete success failed: %v", err)
	}
	if outcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed outcome, got %q", outcome)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestExecutionJobRepository_GetJobTiming(t *testing.T) {
	db, mock, setupErr := sqlmock.New()
	if setupErr != nil {
		t.Fatalf("new sql mock: %v", setupErr)
	}
	mock.ExpectQuery(`SELECT timing_json FROM execution_job_timings WHERE execution_job_id = \$1`).WithArgs("job-1").WillReturnRows(sqlmock.NewRows([]string{"timing_json"}).AddRow(`{"phases":[{"name":"pod_scheduled"}]}`))
	timing, getErr := NewExecutionJobRepository(db).GetJobTiming(context.Background(), "job-1")
	if getErr != nil || timing == nil || len(timing.Phases) != 1 || timing.Phases[0].Name != "pod_scheduled" {
		t.Fatalf("timing=%+v err=%v", timing, getErr)
	}
	if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
		t.Fatalf("unmet sql expectations: %v", expectationsErr)
	}
}

func TestExecutionJobRepository_GetJobTimingHandlesAbsentAndMalformedData(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		configure  func(sqlmock.Sqlmock)
		wantAbsent bool
	}{
		{name: "absent", wantAbsent: true, configure: func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(`SELECT timing_json FROM execution_job_timings WHERE execution_job_id = \$1`).WithArgs("job-1").WillReturnError(sql.ErrNoRows)
		}},
		{name: "malformed", configure: func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(`SELECT timing_json FROM execution_job_timings WHERE execution_job_id = \$1`).WithArgs("job-1").WillReturnRows(sqlmock.NewRows([]string{"timing_json"}).AddRow("{"))
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			db, mock, setupErr := sqlmock.New()
			if setupErr != nil {
				t.Fatalf("new sql mock: %v", setupErr)
			}
			testCase.configure(mock)
			timing, getErr := NewExecutionJobRepository(db).GetJobTiming(context.Background(), "job-1")
			if testCase.wantAbsent {
				if getErr != nil || timing != nil {
					t.Fatalf("timing=%+v err=%v", timing, getErr)
				}
			} else if getErr == nil || timing != nil {
				t.Fatalf("expected malformed timing error, timing=%+v err=%v", timing, getErr)
			}
			if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
				t.Fatalf("unmet sql expectations: %v", expectationsErr)
			}
		})
	}
}

func TestExecutionJobRepository_GetJobTimings(t *testing.T) {
	db, mock, setupErr := sqlmock.New()
	if setupErr != nil {
		t.Fatalf("new sql mock: %v", setupErr)
	}
	mock.ExpectQuery(`SELECT execution_job_id, timing_json FROM execution_job_timings WHERE execution_job_id IN \(\$1, \$2\)`).WithArgs("job-1", "job-2").WillReturnRows(sqlmock.NewRows([]string{"execution_job_id", "timing_json"}).AddRow("job-1", `{"phases":[{"name":"scheduling"}]}`))
	timings, getErr := NewExecutionJobRepository(db).GetJobTimings(context.Background(), []string{"job-1", "job-2"})
	if getErr != nil || len(timings) != 1 || timings["job-1"] == nil || timings["job-1"].Phases[0].Name != "scheduling" {
		t.Fatalf("timings=%+v err=%v", timings, getErr)
	}
	if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
		t.Fatalf("unmet sql expectations: %v", expectationsErr)
	}
}

func TestExecutionJobRepository_UpdateJobTiming(t *testing.T) {
	now := time.Now().UTC()
	claimExpiresAt := now.Add(time.Minute)
	timing := domain.ExecutionTiming{Phases: []domain.ExecutionPhaseTiming{{Name: "scheduling", StartedAt: &now}}}
	const updateTimingQueryPattern = `INSERT INTO execution_job_timings[\s\S]*WHERE id = \$1 AND status = 'running' AND claim_token = \$2[\s\S]*ON CONFLICT \(execution_job_id\) DO UPDATE`

	t.Run("updates active claim", func(t *testing.T) {
		db, mock, setupErr := sqlmock.New()
		if setupErr != nil {
			t.Fatalf("new sql mock: %v", setupErr)
		}
		mock.ExpectQuery(updateTimingQueryPattern).WithArgs("job-1", "claim-1", sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"execution_job_id"}).AddRow("job-1"))
		mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, claimExpiresAt, "running", "claim-1"))

		job, outcome, updateErr := NewExecutionJobRepository(db).UpdateJobTiming(context.Background(), "job-1", "claim-1", timing)
		if updateErr != nil || outcome != repository.StepCompletionCompleted || job.Timing == nil || len(job.Timing.Phases) != 1 {
			t.Fatalf("job=%+v outcome=%q err=%v", job, outcome, updateErr)
		}
		if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
			t.Fatalf("unmet sql expectations: %v", expectationsErr)
		}
	})

	for _, testCase := range []struct {
		name    string
		status  string
		outcome repository.StepCompletionOutcome
	}{
		{name: "terminal job", status: "success", outcome: repository.StepCompletionDuplicateTerminal},
		{name: "stale claim", status: "running", outcome: repository.StepCompletionStaleClaim},
		{name: "queued job", status: "queued", outcome: repository.StepCompletionInvalidTransition},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			db, mock, setupErr := sqlmock.New()
			if setupErr != nil {
				t.Fatalf("new sql mock: %v", setupErr)
			}
			mock.ExpectQuery(updateTimingQueryPattern).WithArgs("job-1", "claim-1", sqlmock.AnyArg()).WillReturnError(sql.ErrNoRows)
			mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, claimExpiresAt, testCase.status, "other-claim"))

			_, outcome, updateErr := NewExecutionJobRepository(db).UpdateJobTiming(context.Background(), "job-1", "claim-1", timing)
			if updateErr != nil || outcome != testCase.outcome {
				t.Fatalf("outcome=%q want %q err=%v", outcome, testCase.outcome, updateErr)
			}
			if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
				t.Fatalf("unmet sql expectations: %v", expectationsErr)
			}
		})
	}
}

func TestExecutionJobRepository_CompleteJobFailurePersistsFailureKind(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sql mock: %v", err)
	}

	repo := NewExecutionJobRepository(db)
	now := time.Now().UTC()
	finished := now.Add(time.Minute)
	exitCode := -1

	mock.ExpectQuery(`UPDATE build_jobs\s+SET status = \$3`).
		WithArgs("job-timeout", "claim-timeout", "failed", finished, "step timed out", domain.ExecutionFailureKindTimeout, &exitCode, `[]`).
		WillReturnRows(sqlmock.NewRows(executionJobMockColumns).
			AddRow("job-timeout", "build-1", "step-1", nil, nil, "[]", "test", 0, 1, nil, nil, "failed", nil, "golang:1.24", ".", `["sh","-c","go test ./..."]`, `{"A":"1"}`, nil, nil, nil, "https://github.com/acme/repo.git", "abc123", nil, nil, nil, 1, nil, `{}`, nil, nil, nil, now, now, finished, "step timed out", "timeout", -1, `[]`))
	mock.ExpectClose()

	job, outcome, completeErr := repo.CompleteJobFailure(context.Background(), "job-timeout", "claim-timeout", finished, "step timed out", domain.ExecutionFailureKindTimeout, &exitCode, nil)
	if completeErr != nil {
		t.Fatalf("complete failed job: %v", completeErr)
	}
	if outcome != repository.StepCompletionCompleted {
		t.Fatalf("expected completed outcome, got %q", outcome)
	}
	if job.FailureKind == nil || *job.FailureKind != domain.ExecutionFailureKindTimeout {
		t.Fatalf("expected timeout failure kind, got %v", job.FailureKind)
	}
	if closeErr := db.Close(); closeErr != nil {
		t.Fatalf("close sql mock database: %v", closeErr)
	}

	if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
		t.Fatalf("unmet sql expectations: %v", expectationsErr)
	}
}

func TestExecutionJobRepository_ClaimNextRunnableJob(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sql mock: %v", err)
	}

	repo := NewExecutionJobRepository(db)
	now := time.Now().UTC()
	lease := now.Add(time.Minute)

	mock.ExpectQuery(`WITH candidate AS \(\s*SELECT bj\.id\s*FROM build_jobs AS bj`).WithArgs(now, "worker-1", "claim-1", lease).WillReturnRows(
		sqlmock.NewRows(executionJobMockColumns).
			AddRow("job-1", "build-1", "step-1", nil, nil, "[]", "test", 0, 1, nil, nil, "running", nil, "golang:1.24", ".", `["sh","-c","go test ./..."]`, `{"A":"1"}`, 30, ".coyote/pipeline.yml", ".", "https://github.com/acme/repo.git", "abc123", "main", nil, nil, 1, "digest", `{"version":1}`, "claim-1", "worker-1", lease, now, now, nil, nil, nil, nil, `[]`),
	)

	job, claimed, err := repo.ClaimNextRunnableJob(context.Background(), repository.StepClaim{
		WorkerID:       "worker-1",
		ClaimToken:     "claim-1",
		ClaimedAt:      now,
		LeaseExpiresAt: lease,
	})
	if err != nil {
		t.Fatalf("claim next runnable job failed: %v", err)
	}
	if !claimed {
		t.Fatal("expected claim to succeed")
	}
	if job.ID != "job-1" {
		t.Fatalf("expected claimed job-1, got %q", job.ID)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestExecutionJobRepository_ClaimNextRunnableJob_UsesBuildPriorityOrdering(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sql mock: %v", err)
	}

	repo := NewExecutionJobRepository(db)
	now := time.Now().UTC()
	lease := now.Add(time.Minute)

	mock.ExpectQuery(`ORDER BY\s+b\.priority DESC,\s+COALESCE\(b\.queued_at, b\.created_at\) ASC,\s+bj\.created_at ASC,\s+bj\.step_index ASC,\s+bj\.attempt_number ASC,\s+bj\.id ASC`).
		WithArgs(now, "worker-1", "claim-1", lease).
		WillReturnRows(sqlmock.NewRows(executionJobMockColumns).
			AddRow("job-priority", "build-priority", "step-1", nil, nil, "[]", "test", 0, 1, nil, nil, "running", nil, "golang:1.24", ".", `["sh","-c","go test ./..."]`, `{"A":"1"}`, 30, ".coyote/pipeline.yml", ".", "https://github.com/acme/repo.git", "abc123", "main", nil, nil, 1, "digest", `{"version":1}`, "claim-1", "worker-1", lease, now, now, nil, nil, nil, nil, `[]`))

	job, claimed, err := repo.ClaimNextRunnableJob(context.Background(), repository.StepClaim{
		WorkerID:       "worker-1",
		ClaimToken:     "claim-1",
		ClaimedAt:      now,
		LeaseExpiresAt: lease,
	})
	if err != nil {
		t.Fatalf("claim next runnable job failed: %v", err)
	}
	if !claimed {
		t.Fatal("expected claim to succeed")
	}
	if job.ID != "job-priority" {
		t.Fatalf("expected job-priority, got %q", job.ID)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestExecutionJobRepository_ClaimJobByStepID_RequiresRunningBuild(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sql mock: %v", err)
	}

	repo := NewExecutionJobRepository(db)
	now := time.Now().UTC()
	lease := now.Add(time.Minute)

	mock.ExpectQuery(`INNER JOIN builds AS b ON b\.id = bj\.build_id[\s\S]*AND b\.status = 'running'`).
		WithArgs("step-1", "worker-1", "claim-1", lease, now).
		WillReturnError(sql.ErrNoRows)

	_, claimed, err := repo.ClaimJobByStepID(context.Background(), "step-1", repository.StepClaim{
		WorkerID:       "worker-1",
		ClaimToken:     "claim-1",
		ClaimedAt:      now,
		LeaseExpiresAt: lease,
	})
	if err != nil {
		t.Fatalf("claim job by step failed: %v", err)
	}
	if claimed {
		t.Fatal("expected claim to be skipped when no running build candidate exists")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestExecutionJobRepository_CompleteJobSuccess_CanceledJobIsDuplicateTerminal(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sql mock: %v", err)
	}

	repo := NewExecutionJobRepository(db)
	now := time.Now().UTC()
	finished := now.Add(2 * time.Minute)

	mock.ExpectQuery(`UPDATE build_jobs\s+SET status = \$3`).
		WithArgs("job-1", "claim-1", "success", finished, nil, nil, 0, `[]`).
		WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1`).WithArgs("job-1").WillReturnRows(
		sqlmock.NewRows(executionJobMockColumns).
			AddRow("job-1", "build-1", "step-1", nil, nil, "[]", "test", 0, 1, nil, nil, "canceled", nil, "golang:1.24", ".", `["sh","-c","go test ./..."]`, `{"A":"1"}`, nil, nil, nil, "https://github.com/acme/repo.git", "abc123", nil, nil, nil, 1, nil, `{}`, nil, nil, nil, now, now, finished, "operator canceled", nil, nil, `[]`),
	)

	job, outcome, err := repo.CompleteJobSuccess(context.Background(), "job-1", "claim-1", finished, 0, nil)
	if err != nil {
		t.Fatalf("complete job success failed: %v", err)
	}
	if outcome != repository.StepCompletionDuplicateTerminal {
		t.Fatalf("expected duplicate terminal outcome, got %q", outcome)
	}
	if job.Status != domain.ExecutionJobStatusCanceled {
		t.Fatalf("expected job to remain canceled, got %q", job.Status)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestExecutionJobRepository_CompleteSuccessfulStepAndJob_CommitsStepAndJobSuccess(t *testing.T) {
	db, mock, setupErr := sqlmock.New()
	if setupErr != nil {
		t.Fatalf("failed to create sql mock: %v", setupErr)
	}

	repo := NewExecutionJobRepository(db)
	now := time.Now().UTC()
	claimExpiresAt := now.Add(time.Minute)
	finishedAt := now.Add(2 * time.Minute)
	claimToken := "claim-1"
	exitCode := 0

	mock.ExpectBegin()
	expectBuildCompletionLock(mock)
	mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, claimExpiresAt, "running", claimToken))
	mock.ExpectQuery("UPDATE build_steps").WillReturnRows(atomicCompletionStepRows(now, "success", &exitCode))
	mock.ExpectQuery(`UPDATE build_jobs\s+SET status = 'success'`).WithArgs("job-1", finishedAt, exitCode).WillReturnRows(atomicCompletionJobRows(now, time.Time{}, "success", ""))
	mock.ExpectExec("UPDATE builds").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT\\s+COUNT\\(\\*\\)::int AS total_count").WithArgs("build-1").WillReturnRows(sqlmock.NewRows([]string{"total_count", "success_count", "failed_count", "pending_count", "running_count"}).AddRow(2, 1, 0, 1, 0))
	mock.ExpectQuery("SELECT EXISTS").WithArgs("build-1").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectCommit()

	result, job, outcome, completeErr := repo.CompleteSuccessfulStepAndJob(context.Background(), atomicCompletionRequest(claimToken, finishedAt, exitCode))
	if completeErr != nil {
		t.Fatalf("complete successful step and job: %v", completeErr)
	}
	if outcome != repository.StepCompletionCompleted || result.Step.Status != domain.BuildStepStatusSuccess || job.Status != domain.ExecutionJobStatusSuccess {
		t.Fatalf("expected committed step/job success, result=%#v job=%#v outcome=%q", result, job, outcome)
	}
	if result.BuildBecameSuccessful {
		t.Fatal("nonfinal step must not own the build success transition")
	}

	if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
		t.Fatalf("unmet sql expectations: %v", expectationsErr)
	}
}

func TestExecutionJobRepository_CompleteFailedStepAndJob_CommitsStepAndJobFailure(t *testing.T) {
	db, mock, setupErr := sqlmock.New()
	if setupErr != nil {
		t.Fatalf("failed to create sql mock: %v", setupErr)
	}
	repo := NewExecutionJobRepository(db)

	now := time.Now().UTC()
	claimExpiresAt := now.Add(time.Minute)
	finishedAt := now.Add(2 * time.Minute)
	claimToken := "claim-1"
	exitCode := 1
	request := repository.CompleteFailedStepAndJobRequest{JobID: "job-1", ClaimToken: claimToken, FinishedAt: finishedAt, ErrorMessage: "step timed out", FailureKind: domain.ExecutionFailureKindTimeout, ExitCode: &exitCode, StepRequest: repository.CompleteStepRequest{BuildID: "build-1", StepIndex: 0, ClaimToken: claimToken, RequireClaim: true, Update: repository.StepUpdate{Status: domain.BuildStepStatusFailed, ExitCode: &exitCode, StartedAt: &now, FinishedAt: &finishedAt}}}

	mock.ExpectBegin()
	expectBuildCompletionLock(mock)
	mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, claimExpiresAt, "running", claimToken))
	mock.ExpectQuery("UPDATE build_steps").WillReturnRows(atomicCompletionStepRows(now, "failed", &exitCode))
	mock.ExpectQuery(`UPDATE build_jobs\s+SET status = 'failed'`).WithArgs("job-1", finishedAt, "step timed out", domain.ExecutionFailureKindTimeout, &exitCode).WillReturnRows(atomicCompletionJobRows(now, time.Time{}, "failed", ""))
	mock.ExpectQuery("SELECT\\s+COUNT\\(\\*\\)::int AS total_count").WithArgs("build-1").WillReturnRows(sqlmock.NewRows([]string{"total_count", "success_count", "failed_count", "pending_count", "running_count"}).AddRow(2, 0, 1, 1, 0))
	mock.ExpectQuery("SELECT EXISTS").WithArgs("build-1").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectExec("UPDATE builds").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	result, job, outcome, completeErr := repo.CompleteFailedStepAndJob(context.Background(), request)
	if completeErr != nil || outcome != repository.StepCompletionCompleted || result.Step.Status != domain.BuildStepStatusFailed || job.Status != domain.ExecutionJobStatusFailed {
		t.Fatalf("expected committed step/job failure, result=%#v job=%#v outcome=%q err=%v", result, job, outcome, completeErr)
	}
	if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
		t.Fatalf("unmet sql expectations: %v", expectationsErr)
	}
}

func TestExecutionJobRepository_CompleteFailedStepAndJob_RollsBackMutationFailures(t *testing.T) {
	tests := []struct {
		name      string
		configure func(sqlmock.Sqlmock, time.Time, time.Time)
	}{
		{
			name: "step mutation failure",
			configure: func(mock sqlmock.Sqlmock, now time.Time, claimExpiresAt time.Time) {
				mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, claimExpiresAt, "running", "claim-1"))
				mock.ExpectQuery("UPDATE build_steps").WillReturnError(errors.New("step update failed"))
			},
		},
		{
			name: "execution job mutation failure",
			configure: func(mock sqlmock.Sqlmock, now time.Time, claimExpiresAt time.Time) {
				exitCode := 1
				mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, claimExpiresAt, "running", "claim-1"))
				mock.ExpectQuery("UPDATE build_steps").WillReturnRows(atomicCompletionStepRows(now, "failed", &exitCode))
				mock.ExpectQuery(`UPDATE build_jobs\s+SET status = 'failed'`).WillReturnError(errors.New("job update failed"))
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			db, mock, setupErr := sqlmock.New()
			if setupErr != nil {
				t.Fatalf("failed to create sql mock: %v", setupErr)
			}
			now := time.Now().UTC()
			mock.ExpectBegin()
			expectBuildCompletionLock(mock)
			testCase.configure(mock, now, now.Add(time.Minute))
			mock.ExpectRollback()

			_, _, _, completeErr := NewExecutionJobRepository(db).CompleteFailedStepAndJob(context.Background(), atomicFailedCompletionRequest("claim-1", now.Add(2*time.Minute), 1))
			if completeErr == nil {
				t.Fatal("expected completion error")
			}
			if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
				t.Fatalf("unmet sql expectations: %v", expectationsErr)
			}
		})
	}
}

func TestExecutionJobRepository_CompleteFailedStepAndJob_RejectsInvalidClaims(t *testing.T) {
	now := time.Now().UTC()
	tests := []struct {
		name           string
		rows           *sqlmock.Rows
		expectNotFound bool
	}{
		{name: "missing job", expectNotFound: true},
		{name: "wrong token", rows: atomicCompletionJobRows(now, now.Add(time.Minute), "running", "other-claim")},
		{name: "expired claim", rows: atomicCompletionJobRows(now, now.Add(-time.Minute), "running", "claim-1")},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			db, mock, setupErr := sqlmock.New()
			if setupErr != nil {
				t.Fatalf("failed to create sql mock: %v", setupErr)
			}
			mock.ExpectBegin()
			expectBuildCompletionLock(mock)
			expectation := mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1")
			if testCase.expectNotFound {
				expectation.WillReturnError(sql.ErrNoRows)
				mock.ExpectRollback()
			} else {
				expectation.WillReturnRows(testCase.rows)
				mock.ExpectCommit()
			}

			_, _, outcome, completeErr := NewExecutionJobRepository(db).CompleteFailedStepAndJob(context.Background(), atomicFailedCompletionRequest("claim-1", now.Add(2*time.Minute), 1))
			if testCase.expectNotFound {
				if !errors.Is(completeErr, repository.ErrExecutionJobNotFound) {
					t.Fatalf("expected execution job not found, got %v", completeErr)
				}
			} else if completeErr != nil || outcome != repository.StepCompletionStaleClaim {
				t.Fatalf("expected stale-claim rejection, outcome=%q err=%v", outcome, completeErr)
			}
			if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
				t.Fatalf("unmet sql expectations: %v", expectationsErr)
			}
		})
	}
}

func TestExecutionJobRepository_CompleteFailedStepAndJob_DuplicateTerminalAndCommitFailure(t *testing.T) {
	t.Run("duplicate terminal", func(t *testing.T) {
		db, mock, setupErr := sqlmock.New()
		if setupErr != nil {
			t.Fatalf("failed to create sql mock: %v", setupErr)
		}
		now := time.Now().UTC()
		mock.ExpectBegin()
		expectBuildCompletionLock(mock)
		mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, time.Time{}, "failed", ""))
		mock.ExpectCommit()

		_, job, outcome, completeErr := NewExecutionJobRepository(db).CompleteFailedStepAndJob(context.Background(), atomicFailedCompletionRequest("claim-1", now, 1))
		if completeErr != nil || outcome != repository.StepCompletionDuplicateTerminal || job.Status != domain.ExecutionJobStatusFailed {
			t.Fatalf("expected duplicate terminal failure, job=%#v outcome=%q err=%v", job, outcome, completeErr)
		}
		if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
			t.Fatalf("unmet sql expectations: %v", expectationsErr)
		}
	})

	t.Run("commit failure", func(t *testing.T) {
		db, mock, setupErr := sqlmock.New()
		if setupErr != nil {
			t.Fatalf("failed to create sql mock: %v", setupErr)
		}
		now := time.Now().UTC()
		claimExpiresAt := now.Add(time.Minute)
		exitCode := 1
		mock.ExpectBegin()
		expectBuildCompletionLock(mock)
		mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, claimExpiresAt, "running", "claim-1"))
		mock.ExpectQuery("UPDATE build_steps").WillReturnRows(atomicCompletionStepRows(now, "failed", &exitCode))
		mock.ExpectQuery(`UPDATE build_jobs\s+SET status = 'failed'`).WithArgs("job-1", now.Add(2*time.Minute), "step failed", domain.ExecutionFailureKindExecution, &exitCode).WillReturnRows(atomicCompletionJobRows(now, time.Time{}, "failed", ""))
		mock.ExpectQuery("SELECT\\s+COUNT\\(\\*\\)::int AS total_count").WithArgs("build-1").WillReturnRows(sqlmock.NewRows([]string{"total_count", "success_count", "failed_count", "pending_count", "running_count"}).AddRow(1, 0, 1, 0, 0))
		mock.ExpectQuery("SELECT EXISTS").WithArgs("build-1").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
		mock.ExpectExec("UPDATE builds").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit().WillReturnError(errors.New("commit failed"))

		_, _, _, completeErr := NewExecutionJobRepository(db).CompleteFailedStepAndJob(context.Background(), atomicFailedCompletionRequest("claim-1", now.Add(2*time.Minute), exitCode))
		if completeErr == nil || completeErr.Error() != "commit failed" {
			t.Fatalf("expected commit failure, got %v", completeErr)
		}
		if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
			t.Fatalf("unmet sql expectations: %v", expectationsErr)
		}
	})
}

func atomicFailedCompletionRequest(claimToken string, finishedAt time.Time, exitCode int) repository.CompleteFailedStepAndJobRequest {
	return repository.CompleteFailedStepAndJobRequest{
		JobID: "job-1", ClaimToken: claimToken, FinishedAt: finishedAt, ErrorMessage: "step failed", FailureKind: domain.ExecutionFailureKindExecution, ExitCode: &exitCode,
		StepRequest: repository.CompleteStepRequest{BuildID: "build-1", StepIndex: 0, ClaimToken: claimToken, RequireClaim: true, Update: repository.StepUpdate{Status: domain.BuildStepStatusFailed, StartedAt: &finishedAt, FinishedAt: &finishedAt, ExitCode: &exitCode}},
	}
}

func TestExecutionJobRepository_CompleteSuccessfulStepAndJob_RollsBackMutationFailures(t *testing.T) {
	tests := []struct {
		name      string
		configure func(sqlmock.Sqlmock, time.Time, time.Time)
	}{
		{
			name: "step mutation failure",
			configure: func(mock sqlmock.Sqlmock, now time.Time, claimExpiresAt time.Time) {
				mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, claimExpiresAt, "running", "claim-1"))
				mock.ExpectQuery("UPDATE build_steps").WillReturnError(errors.New("step update failed"))
			},
		},
		{
			name: "execution job mutation failure",
			configure: func(mock sqlmock.Sqlmock, now time.Time, claimExpiresAt time.Time) {
				exitCode := 0
				mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, claimExpiresAt, "running", "claim-1"))
				mock.ExpectQuery("UPDATE build_steps").WillReturnRows(atomicCompletionStepRows(now, "success", &exitCode))
				mock.ExpectQuery(`UPDATE build_jobs\s+SET status = 'success'`).WillReturnError(errors.New("job update failed"))
			},
		},
	}

	for _, testCase := range tests {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			db, mock, setupErr := sqlmock.New()
			if setupErr != nil {
				t.Fatalf("failed to create sql mock: %v", setupErr)
			}
			now := time.Now().UTC()
			claimExpiresAt := now.Add(time.Minute)
			mock.ExpectBegin()
			expectBuildCompletionLock(mock)
			testCase.configure(mock, now, claimExpiresAt)
			mock.ExpectRollback()

			_, _, _, completeErr := NewExecutionJobRepository(db).CompleteSuccessfulStepAndJob(context.Background(), atomicCompletionRequest("claim-1", now.Add(2*time.Minute), 0))
			if completeErr == nil {
				t.Fatal("expected completion error")
			}
			if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
				t.Fatalf("unmet sql expectations: %v", expectationsErr)
			}
		})
	}
}

func TestExecutionJobRepository_CompleteSuccessfulStepAndJob_RejectsInvalidClaims(t *testing.T) {
	now := time.Now().UTC()
	tests := []struct {
		name           string
		rows           *sqlmock.Rows
		expectNotFound bool
	}{
		{name: "missing job", rows: nil, expectNotFound: true},
		{name: "wrong token", rows: atomicCompletionJobRows(now, now.Add(time.Minute), "running", "other-claim")},
		{name: "expired claim", rows: atomicCompletionJobRows(now, now.Add(-time.Minute), "running", "claim-1")},
	}

	for _, testCase := range tests {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			db, mock, setupErr := sqlmock.New()
			if setupErr != nil {
				t.Fatalf("failed to create sql mock: %v", setupErr)
			}
			mock.ExpectBegin()
			expectBuildCompletionLock(mock)
			expectation := mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1")
			if testCase.expectNotFound {
				expectation.WillReturnError(sql.ErrNoRows)
				mock.ExpectRollback()
			} else {
				expectation.WillReturnRows(testCase.rows)
				mock.ExpectCommit()
			}

			_, _, outcome, completeErr := NewExecutionJobRepository(db).CompleteSuccessfulStepAndJob(context.Background(), atomicCompletionRequest("claim-1", now.Add(2*time.Minute), 0))
			if testCase.expectNotFound {
				if !errors.Is(completeErr, repository.ErrExecutionJobNotFound) {
					t.Fatalf("expected execution job not found, got %v", completeErr)
				}
			} else if completeErr != nil || outcome != repository.StepCompletionStaleClaim {
				t.Fatalf("expected stale-claim rejection, outcome=%q err=%v", outcome, completeErr)
			}
			if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
				t.Fatalf("unmet sql expectations: %v", expectationsErr)
			}
		})
	}
}

func TestExecutionJobRepository_CompleteSuccessfulStepAndJob_DuplicateTerminalAndCommitFailure(t *testing.T) {
	t.Run("duplicate terminal", func(t *testing.T) {
		db, mock, setupErr := sqlmock.New()
		if setupErr != nil {
			t.Fatalf("failed to create sql mock: %v", setupErr)
		}
		now := time.Now().UTC()
		mock.ExpectBegin()
		expectBuildCompletionLock(mock)
		mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, time.Time{}, "success", ""))
		mock.ExpectCommit()

		result, job, outcome, completeErr := NewExecutionJobRepository(db).CompleteSuccessfulStepAndJob(context.Background(), atomicCompletionRequest("claim-1", now, 0))
		if completeErr != nil || outcome != repository.StepCompletionDuplicateTerminal || job.Status != domain.ExecutionJobStatusSuccess {
			t.Fatalf("expected duplicate terminal success, job=%#v outcome=%q err=%v", job, outcome, completeErr)
		}
		if result.BuildBecameSuccessful {
			t.Fatal("duplicate must not own the build success transition")
		}
		if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
			t.Fatalf("unmet sql expectations: %v", expectationsErr)
		}
	})

	t.Run("commit failure", func(t *testing.T) {
		db, mock, setupErr := sqlmock.New()
		if setupErr != nil {
			t.Fatalf("failed to create sql mock: %v", setupErr)
		}
		now := time.Now().UTC()
		claimExpiresAt := now.Add(time.Minute)
		exitCode := 0
		mock.ExpectBegin()
		expectBuildCompletionLock(mock)
		mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, claimExpiresAt, "running", "claim-1"))
		mock.ExpectQuery("UPDATE build_steps").WillReturnRows(atomicCompletionStepRows(now, "success", &exitCode))
		mock.ExpectQuery(`UPDATE build_jobs\s+SET status = 'success'`).WillReturnRows(atomicCompletionJobRows(now, time.Time{}, "success", ""))
		mock.ExpectExec("UPDATE builds").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery("SELECT\\s+COUNT\\(\\*\\)::int AS total_count").WithArgs("build-1").WillReturnRows(sqlmock.NewRows([]string{"total_count", "success_count", "failed_count", "pending_count", "running_count"}).AddRow(2, 1, 0, 1, 0))
		mock.ExpectQuery("SELECT EXISTS").WithArgs("build-1").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
		mock.ExpectCommit().WillReturnError(errors.New("commit failed"))

		_, _, _, completeErr := NewExecutionJobRepository(db).CompleteSuccessfulStepAndJob(context.Background(), atomicCompletionRequest("claim-1", now.Add(2*time.Minute), exitCode))
		if completeErr == nil || completeErr.Error() != "commit failed" {
			t.Fatalf("expected commit failure, got %v", completeErr)
		}
		if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
			t.Fatalf("unmet sql expectations: %v", expectationsErr)
		}
	})
}

func TestExecutionJobRepository_CompleteSuccessfulStepAndJob_ReturnsPreMutationTransactionErrors(t *testing.T) {
	tests := []struct {
		name      string
		configure func(sqlmock.Sqlmock)
	}{
		{
			name: "begin failure",
			configure: func(mock sqlmock.Sqlmock) {
				mock.ExpectBegin().WillReturnError(errors.New("begin failed"))
			},
		},
		{
			name: "authoritative job lookup failure",
			configure: func(mock sqlmock.Sqlmock) {
				mock.ExpectBegin()
				expectBuildCompletionLock(mock)
				mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnError(errors.New("job lookup failed"))
				mock.ExpectRollback()
			},
		},
	}

	for _, testCase := range tests {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			db, mock, setupErr := sqlmock.New()
			if setupErr != nil {
				t.Fatalf("failed to create sql mock: %v", setupErr)
			}
			testCase.configure(mock)

			_, _, _, completeErr := NewExecutionJobRepository(db).CompleteSuccessfulStepAndJob(context.Background(), atomicCompletionRequest("claim-1", time.Now().UTC(), 0))
			if completeErr == nil {
				t.Fatal("expected transaction error")
			}
			if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
				t.Fatalf("unmet sql expectations: %v", expectationsErr)
			}
		})
	}
}

func TestExecutionJobRepository_CompleteSuccessfulStepAndJob_StepConflictDoesNotFinalizeJob(t *testing.T) {
	db, mock, setupErr := sqlmock.New()
	if setupErr != nil {
		t.Fatalf("failed to create sql mock: %v", setupErr)
	}
	now := time.Now().UTC()
	claimExpiresAt := now.Add(time.Minute)
	mock.ExpectBegin()
	expectBuildCompletionLock(mock)
	mock.ExpectQuery(`SELECT .* FROM build_jobs WHERE id = \$1 FOR UPDATE`).WithArgs("job-1").WillReturnRows(atomicCompletionJobRows(now, claimExpiresAt, "running", "claim-1"))
	mock.ExpectQuery("UPDATE build_steps").WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery("SELECT id, build_id, step_index").WithArgs("build-1", 0).WillReturnRows(atomicCompletionStepRows(now, "running", nil))
	mock.ExpectCommit()

	result, job, outcome, completeErr := NewExecutionJobRepository(db).CompleteSuccessfulStepAndJob(context.Background(), atomicCompletionRequest("claim-1", now.Add(time.Minute), 0))
	if completeErr != nil || outcome != repository.StepCompletionStaleClaim || result.Step.Status != domain.BuildStepStatusRunning || job.Status != domain.ExecutionJobStatusRunning {
		t.Fatalf("expected stale step conflict without job finalization, result=%#v job=%#v outcome=%q err=%v", result, job, outcome, completeErr)
	}
	if expectationsErr := mock.ExpectationsWereMet(); expectationsErr != nil {
		t.Fatalf("unmet sql expectations: %v", expectationsErr)
	}
}

func expectBuildCompletionLock(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`SELECT id FROM builds WHERE id = \$1 FOR NO KEY UPDATE`).
		WithArgs("build-1").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("build-1"))
}

func atomicCompletionRequest(claimToken string, finishedAt time.Time, exitCode int) repository.CompleteSuccessfulStepAndJobRequest {
	return repository.CompleteSuccessfulStepAndJobRequest{
		JobID: "job-1", ClaimToken: claimToken, FinishedAt: finishedAt, ExitCode: exitCode,
		StepRequest: repository.CompleteStepRequest{BuildID: "build-1", StepIndex: 0, ClaimToken: claimToken, RequireClaim: true, Update: repository.StepUpdate{Status: domain.BuildStepStatusSuccess, StartedAt: &finishedAt, FinishedAt: &finishedAt, ExitCode: &exitCode}},
	}
}

func atomicCompletionJobRows(now time.Time, claimExpiresAt time.Time, status string, claimToken string) *sqlmock.Rows {
	var claimTokenValue any
	var claimedBy any
	var leaseExpiresAt any
	if claimToken != "" {
		claimTokenValue = claimToken
		claimedBy = "worker-1"
		leaseExpiresAt = claimExpiresAt
	}
	return sqlmock.NewRows(executionJobMockColumns).AddRow("job-1", "build-1", "step-1", nil, nil, "[]", "test", 0, 1, nil, nil, status, nil, "golang:1.24", ".", `["sh","-c","go test ./..."]`, `{"A":"1"}`, nil, nil, nil, "https://github.com/acme/repo.git", "abc123", nil, nil, nil, 1, nil, `{}`, claimTokenValue, claimedBy, leaseExpiresAt, now, now, nil, nil, nil, nil, `[]`)
}

func atomicCompletionStepRows(now time.Time, status string, exitCode *int) *sqlmock.Rows {
	return sqlmock.NewRows(stepMockColumns).AddRow("step-1", "build-1", 0, nil, nil, "[]", "test", "shell", nil, "", "", `["-c","go test ./..."]`, `{}`, ".", 0, status, nil, nil, nil, nil, now, now, exitCode, nil, nil, nil, "[]", nil, nil, nil, "external", nil, nil)
}

func stringPtr(value string) *string {
	return &value
}
